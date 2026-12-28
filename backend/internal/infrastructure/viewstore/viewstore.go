// Package viewstore keeps a machine's view password verifier and the wrong
// passwords other machines sent, in two owner-only files in the data
// folder. The password itself is in neither.
package viewstore

import (
	"errors"
	"io/fs"
	"os"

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

// Verifier reads the verifier. A file that doesn't parse is set aside
// (filestore.ReadJSON) and counts as none; so does one that isn't a
// verifier this version can check with.
func (f Files) Verifier() (viewpass.Verifier, bool, error) {
	var v viewpass.Verifier
	err := filestore.ReadJSON(f.Password, &v)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return viewpass.Verifier{}, false, nil
	case err != nil:
		return viewpass.Verifier{}, false, err
	case !v.Valid():
		return viewpass.Verifier{}, false, errors.New("view-password.json isn't a verifier this version can use: set the view password again")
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

// Attempts reads the wrong passwords. A file that doesn't parse is set
// aside and the count starts again; the error says so.
func (f Files) Attempts() (map[string]viewpass.Attempts, error) {
	m := map[string]viewpass.Attempts{}
	if err := filestore.ReadJSON(f.Tries, &m); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return map[string]viewpass.Attempts{}, err
	}
	return m, nil
}

func (f Files) SaveAttempts(m map[string]viewpass.Attempts) error {
	return filestore.WriteJSON(f.Tries, m)
}
