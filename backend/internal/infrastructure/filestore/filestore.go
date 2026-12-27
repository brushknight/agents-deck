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

// Write replaces path with data, owner-only (Mode). The file is complete on
// disk before it takes the name, so a reader or a crash sees the old bytes
// or the new ones.
func Write(path string, data []byte) error { return WriteMode(path, data, Mode) }

// WriteMode is Write for a file others may read too (a public certificate,
// a launchd plist), or one that isn't the deck's own and keeps its mode
// (Claude's settings): mode instead of Mode.
func WriteMode(path string, data []byte, mode fs.FileMode) error {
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
	if err := tmp.Chmod(mode); err != nil {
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
	// The new file is in place: a folder that can't be flushed is logged, not
	// returned, so no caller undoes in memory what the disk already has.
	if err := syncDir(dir); err != nil {
		log.Printf("%s: saved, but its folder was not flushed to disk: %v", filepath.Base(path), err)
	}
	return nil
}

// Create writes data to a new file at path with mode, and flushes it and its
// folder; it returns an error that is os.ErrExist when path is there
// already, which it never replaces. The file appears whole or not at all.
// It is for a file made once that must never be written over (a CA
// certificate).
func Create(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), mode)
	}
	if err == nil {
		err = os.Link(tmp.Name(), path) // fails when path exists: never replaced
	}
	if err != nil {
		return err
	}
	if err := syncDir(dir); err != nil {
		log.Printf("%s: saved, but its folder was not flushed to disk: %v", filepath.Base(path), err)
	}
	return nil
}

// Rename moves a file or a folder to a new name in the same file system,
// replacing a file there, and flushes the folder it went to, so the move
// survives a power cut. It is for plain moves: a finished download into
// place, a copy made beside its target, a folder to its new home. To write
// a file, use Write.
func Rename(from, to string) error {
	if err := renameOver(from, to); err != nil {
		return err
	}
	if err := syncDir(filepath.Dir(to)); err != nil {
		log.Printf("%s: moved, but its folder was not flushed to disk: %v", filepath.Base(to), err)
	}
	return nil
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
// Windows can't open a folder for that; its rename is flushed by NTFS. Some
// file systems answer "not supported" or "invalid argument": nothing to do.
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	if err := d.Sync(); err != nil && !errors.Is(err, errors.ErrUnsupported) && !errors.Is(err, syscall.EINVAL) {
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
//   - A file that can't be read (no permission, a folder in its place) or
//     doesn't parse (cut short, empty, not JSON, the wrong shape): the file
//     is set aside (SetAside), the fact is logged, v is untouched and the
//     error is a *BadError. So the next save never replaces a file the deck
//     couldn't read. On Windows a file that is busy is read again for up to
//     a second first.
func ReadJSON(path string, v any) error {
	return readJSON(path, v, true)
}

// ReadJSONKeep is ReadJSON for a file the caller can do without for a
// moment, and never saves over after a failed read: only a file that was
// read and doesn't parse is set aside (*BadError). A file that can't be
// read now (too many open files, no permission) stays where it is, and the
// read error comes back as it came, v untouched. No file: as ReadJSON.
func ReadJSONKeep(path string, v any) error {
	return readJSON(path, v, false)
}

// Outcome is what Load made of a state file.
type Outcome int

const (
	// Read: the file was read into v, or there is none yet (v untouched).
	Read Outcome = iota
	// SetAsideNow: the file didn't parse and was set aside (*BadError, logged):
	// start without it; the next save writes a new one.
	SetAsideNow
	// NotNow: the file can't be read now (too many open files, no
	// permission). v is untouched, the file stays where it is, and the
	// caller must not save over it: read it again later.
	NotNow
)

// Load reads a state file by the careful rule (ReadJSONKeep) and says
// which of the three outcomes it was, with the error behind it (nil for
// Read, also when there is no file).
func Load(path string, v any) (Outcome, error) {
	err := ReadJSONKeep(path, v)
	var bad *BadError
	switch {
	case err == nil || errors.Is(err, fs.ErrNotExist):
		return Read, nil
	case errors.As(err, &bad):
		return SetAsideNow, err
	}
	return NotNow, err
}

func readJSON(path string, v any, asideUnread bool) error {
	b, err := readFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err != nil && !asideUnread {
		return err
	}
	if err != nil {
		bad := SetAside(path, err)
		log.Print(bad)
		return bad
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

// readFile is os.ReadFile, read again for up to a second while Windows says
// the file is busy.
func readFile(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	for i := 0; err != nil && runtime.GOOS == "windows" && busy(err) && i < 50; i++ {
		time.Sleep(20 * time.Millisecond)
		b, err = os.ReadFile(path)
	}
	return b, err
}

// SetAside moves the file at path to <path>.bad-<unix time> (another number
// after it when that name is taken), owner-only, because of why. It returns
// the *BadError that says so. It doesn't log: the caller reports it.
func SetAside(path string, why error) *BadError {
	base := fmt.Sprintf("%s.bad-%d", path, now().Unix())
	aside := ""
	for n := 1; n <= 100; n++ {
		name := base
		if n > 1 {
			name = fmt.Sprintf("%s-%d", base, n)
		}
		_, err := os.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			aside = name
			break
		}
		if err != nil {
			return &BadError{Path: path, Err: fmt.Errorf("%w; looking for a name to keep it under: %v", why, err)}
		}
	}
	if aside == "" {
		return &BadError{Path: path, Err: fmt.Errorf("%w; 100 files of that name are kept already", why)}
	}
	if err := rename(path, aside); err != nil {
		return &BadError{Path: path, Err: fmt.Errorf("%w; moving it: %v", why, err)}
	}
	_ = os.Chmod(aside, Mode)
	return &BadError{Path: path, Aside: aside, Err: why}
}
