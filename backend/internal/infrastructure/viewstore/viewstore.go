// Package viewstore keeps a machine's view password verifier and the wrong
// passwords other machines sent, in two owner-only files in the data
// folder. The password itself is in neither.
package viewstore

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	port "github.com/brushknight/agents-deck/backend/internal/application/ports/out/viewstore"
	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// Files is the store: Password is view-password.json, Tries
// view-attempts.json.
type Files struct {
	Password string
	Tries    string
}

var _ port.Store = Files{}

// read reads the JSON file at path into v, and never touches the file.
// The other state files are read with filestore.ReadJSON, which sets a
// file it can't read aside so the next save starts afresh. These two must
// not start afresh: afresh is "no lock" and "no password". So a file that
// can't be read, or doesn't parse, or has a field this version doesn't
// know, is an error and stays where it is. No file matches fs.ErrNotExist.
func read(path string, v any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return err
	}
	name := filepath.Base(path)
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err // without the folder's path
		}
		return fmt.Errorf("%s can't be read (%v)", name, err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s isn't what this version wrote (%v)", name, err)
	}
	if dec.More() {
		return fmt.Errorf("%s isn't what this version wrote (more than one value)", name)
	}
	return nil
}

// Verifier reads the verifier. A file that can't be read, doesn't parse or
// isn't a verifier this version can check with counts as none, with the
// error that says why, and is left as it is.
func (f Files) Verifier() (viewpass.Verifier, bool, error) {
	var v viewpass.Verifier
	err := read(f.Password, &v)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return viewpass.Verifier{}, false, nil
	case err != nil:
		return viewpass.Verifier{}, false, err
	case !v.Valid():
		return viewpass.Verifier{}, false, errors.New(filepath.Base(f.Password) + " isn't a verifier this version can use")
	}
	return v, true, nil
}

func (f Files) SaveVerifier(v viewpass.Verifier) error { return filestore.WriteJSON(f.Password, v) }

func (f Files) ClearVerifier() error {
	if err := os.Remove(f.Password); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Attempts reads the wrong passwords. No file yet is none. A file that can't
// be read or isn't one is an error, and is left as it is: the locks in it
// are not lost, and the caller locks every machine out until it reads.
func (f Files) Attempts() (viewpass.Tries, error) {
	var t viewpass.Tries
	if err := read(f.Tries, &t); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return viewpass.Tries{}, err
	}
	if t.Machines == nil {
		t.Machines = map[string]viewpass.Attempts{}
	}
	return t, nil
}

func (f Files) SaveAttempts(t viewpass.Tries) error {
	if t.Machines == nil {
		t.Machines = map[string]viewpass.Attempts{}
	}
	return filestore.WriteJSON(f.Tries, t)
}
