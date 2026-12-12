// Package filestore is the one place the deck replaces a state file on disk.
//
// Write puts the new bytes in a temporary file with a name of its own beside
// the target, readable by the owner only, flushes it to the disk, renames it
// over the target and flushes the folder. A crash at any point leaves either
// the old file or the new one, never half of one, and two writers never share
// a temporary file.
//
// ReadJSON never takes a file it can't parse for an empty one: it moves the
// file aside as <name>.bad-<unix time>, logs where it went and returns a
// *BadError, so the next save can't overwrite what was in it.
//
// The archtest allows os.Rename here and nowhere else that isn't on its list.
package filestore

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"syscall"
	"time"
)

// Mode is what every state file gets: the owner reads and writes it, no one
// else sees it.
const Mode fs.FileMode = 0o600

// Hooks the tests replace to stop a write half way.
var (
	rename = os.Rename
	now    = time.Now
)

// Write replaces path with data. The file is complete on disk before it takes
// the name, so a reader or a crash sees the old bytes or the new ones.
func Write(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	done := false
	defer func() {
		if !done {
			_ = os.Remove(name)
		}
	}()
	if err := tmp.Chmod(Mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := renameOver(name, path); err != nil {
		return err
	}
	done = true
	return syncDir(dir)
}

// renameOver renames from over to. On Windows a file someone has open, or
// that another rename is replacing at that moment, can't be replaced: it
// tries again for up to a second.
func renameOver(from, to string) error {
	err := rename(from, to)
	for i := 0; err != nil && runtime.GOOS == "windows" && busy(err) && i < 50; i++ {
		time.Sleep(20 * time.Millisecond)
		err = rename(from, to)
	}
	return err
}

// busy says whether err is Windows refusing a rename for now: access denied
// (fs.ErrPermission) or a sharing violation (error 32).
func busy(err error) bool {
	var errno syscall.Errno
	return errors.Is(err, fs.ErrPermission) || errors.As(err, &errno) && errno == 32
}

// WriteJSON writes v as indented JSON (two spaces) with a newline at the end.
func WriteJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return Write(path, append(b, '\n'))
}

// syncDir flushes the folder, so the rename itself survives a power cut.
// Windows can't open a folder for that; its rename is flushed by NTFS.
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	if err := d.Sync(); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		return err
	}
	return nil
}

// BadError says a state file could not be read and where it was set aside.
type BadError struct {
	Path  string // the file it was
	Aside string // where it is now ("" when moving it failed too)
	Err   error  // why it was set aside
}

func (e *BadError) Error() string {
	if e.Aside == "" {
		return fmt.Sprintf("%s: %v (and it could not be set aside)", filepath.Base(e.Path), e.Err)
	}
	return fmt.Sprintf("%s: %v: kept as %s, starting without it", filepath.Base(e.Path), e.Err, filepath.Base(e.Aside))
}

func (e *BadError) Unwrap() error { return e.Err }

// ReadJSON reads the JSON file at path into v, which must be a pointer. As
// with json.Unmarshal, fields the file leaves out keep what v held.
//
//   - No file: an error that matches fs.ErrNotExist, and v is untouched.
//   - A file that doesn't parse (cut short, empty, not JSON, the wrong shape):
//     the file is set aside (SetAside), the fact is logged, v is untouched and
//     the error is a *BadError.
//   - Any other read error comes back as it is; the file stays.
func ReadJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// Decode into a copy of v, so what v holds already (defaults) stays under
	// the file's fields, and a file of the wrong shape leaves v as it was. (A
	// map v already holds is shared by the copy.)
	err = errors.New("not JSON")
	cp := reflect.New(reflect.TypeOf(v).Elem())
	if json.Valid(b) {
		cp.Elem().Set(reflect.ValueOf(v).Elem())
		err = json.Unmarshal(b, cp.Interface())
	}
	if err != nil {
		bad := SetAside(path, err)
		log.Print(bad)
		return bad
	}
	reflect.ValueOf(v).Elem().Set(cp.Elem())
	return nil
}

// SetAside moves the file at path to <path>.bad-<unix time> (another number
// after it when that name is taken), owner-only, because of why. It returns
// the *BadError that says so. It doesn't log: the caller reports it.
func SetAside(path string, why error) *BadError {
	base := fmt.Sprintf("%s.bad-%d", path, now().Unix())
	aside := base
	for n := 2; ; n++ {
		if _, err := os.Lstat(aside); errors.Is(err, fs.ErrNotExist) {
			break
		}
		aside = fmt.Sprintf("%s-%d", base, n)
	}
	if err := rename(path, aside); err != nil {
		return &BadError{Path: path, Err: fmt.Errorf("%w; moving it: %v", why, err)}
	}
	_ = os.Chmod(aside, Mode)
	return &BadError{Path: path, Aside: aside, Err: why}
}
