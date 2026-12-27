// Package sessionfiles reads a Claude conversation's files for another
// machine of the workspace, and writes one another machine sent
// (domain/handover). Every read and write goes through an os.Root on the
// account's projects folder, so no path, and no symbolic link, reaches
// out of it; a symbolic link in the conversation refuses the move.
package sessionfiles

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// Source is a conversation on this machine: the account's projects
// folder, and the transcript's path under it ("<project dir>/<session>.jsonl").
type Source struct {
	Dir string // the projects folder
	Rel string // the transcript under it, with the OS's separators
}

// Locate is the transcript at transcript, under the projects folder dir,
// for session; an error when it isn't directly in a project folder there.
func Locate(dir, transcript, session string) (Source, error) {
	if !handover.ValidSession(session) {
		return Source{}, errors.New("not a session id")
	}
	rel, err := filepath.Rel(dir, transcript)
	if err != nil || !filepath.IsLocal(rel) {
		return Source{}, errors.New("the transcript isn't in the account's projects folder")
	}
	proj, name := filepath.Split(rel)
	proj = filepath.Clean(proj)
	if name != session+".jsonl" || proj == "." || strings.ContainsRune(proj, filepath.Separator) {
		return Source{}, errors.New("the transcript isn't a session file of a project folder")
	}
	return Source{Dir: dir, Rel: rel}, nil
}

func (s Source) project() string { return filepath.Dir(s.Rel) }

// disk is where a manifest path is under the projects folder.
func (s Source) disk(p string) string {
	if p == "" {
		return s.Rel
	}
	return filepath.Join(s.project(), filepath.FromSlash(p))
}

// Files lists the conversation for session: the transcript, then the
// regular files of the folder beside it, each with its size and hash.
// A symbolic link anywhere, or more than the caps, refuses it.
func (s Source) Files(session string) ([]handover.File, error) {
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var out []handover.File
	var total int64
	add := func(p string) error {
		f, err := file(root, s.disk(p), p)
		if err != nil {
			return err
		}
		total += f.Size
		if len(out) >= handover.MaxFiles || total > handover.MaxBytes {
			return fmt.Errorf("the conversation is over %d files or %d MB, more than one move carries", handover.MaxFiles, handover.MaxBytes>>20)
		}
		out = append(out, f)
		return nil
	}
	if err := add(""); err != nil {
		return nil, err
	}
	side := filepath.Join(s.project(), session)
	fi, err := root.Lstat(side)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return out, nil
	case err != nil:
		return nil, err
	case fi.Mode()&fs.ModeSymlink != 0:
		return nil, errSymlink
	case !fi.IsDir():
		return out, nil
	}
	err = walk(root, side, session, add)
	return out, err
}

var errSymlink = errors.New("the conversation has a symbolic link in it, so it doesn't move")

// walk calls add for each regular file under dir (on disk, under root),
// as "<session>/<rel>".
func walk(root *os.Root, dir, rel string, add func(string) error) error {
	d, err := root.Open(dir)
	if err != nil {
		return err
	}
	ents, err := d.ReadDir(-1)
	d.Close()
	if err != nil {
		return err
	}
	for _, e := range ents {
		p := path.Join(rel, e.Name())
		switch {
		case e.Type()&fs.ModeSymlink != 0:
			return errSymlink
		case e.IsDir():
			if err := walk(root, filepath.Join(dir, e.Name()), p, add); err != nil {
				return err
			}
		case e.Type().IsRegular():
			if err := add(p); err != nil {
				return err
			}
		}
	}
	return nil
}

// file is the manifest entry for the regular file at name under root.
func file(root *os.Root, name, p string) (handover.File, error) {
	fi, err := root.Lstat(name)
	if err != nil {
		return handover.File{}, err
	}
	if !fi.Mode().IsRegular() {
		return handover.File{}, errSymlink
	}
	f, err := root.Open(name)
	if err != nil {
		return handover.File{}, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, handover.MaxBytes+1))
	if err != nil {
		return handover.File{}, err
	}
	return handover.File{Path: p, Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

// Read is up to handover.Chunk bytes of the file f of the conversation,
// from off. The file is listed again first, so only a file of this
// conversation, as it is now, is read.
func (s Source) Read(f handover.File, off int64) ([]byte, error) {
	if off < 0 || off > f.Size {
		return nil, errors.New("no such part of the file")
	}
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	name := s.disk(f.Path)
	if fi, err := root.Lstat(name); err != nil || !fi.Mode().IsRegular() {
		return nil, errSymlink
	}
	r, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	buf := make([]byte, handover.Chunk)
	n, err := r.ReadAt(buf, off)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return buf[:n], nil
}

// Staged files and backups live beside the session, in its project
// folder, so every rename stays on one file system.
const (
	stagePrefix  = ".handover-tmp-" // + session + "-" + random: files still arriving
	backupPrefix = ".handover-bak-" // + session: this machine's old copy, during a move back
)

// ErrExists: the session is on this machine already.
var ErrExists = errors.New("a conversation with this session id is already on this machine, so it wasn't overwritten")

// Write puts the conversation m another machine sent into the projects
// folder dir, for the working folder cwd: under dir/<ProjectDir(cwd)>. It
// refuses a session that is here already (ErrExists; names compared
// without case). See WriteBack.
func Write(dir, cwd string, m handover.Manifest, fetch func(i int, off int64) ([]byte, error)) (string, error) {
	return write(dir, cwd, m, false, fetch)
}

// WriteBack is Write for an agent moving back to a machine it left: a
// copy of the session already here is moved aside first (Undo puts it
// back, Keep drops it).
func WriteBack(dir, cwd string, m handover.Manifest, fetch func(i int, off int64) ([]byte, error)) (string, error) {
	return write(dir, cwd, m, true, fetch)
}

// write fetches every file into a staging folder beside the session, each
// checked against its size and hash, and only when all arrived renames
// them into place; nothing that was here is touched before that. It gives
// the transcript's path.
func write(dir, cwd string, m handover.Manifest, back bool, fetch func(i int, off int64) ([]byte, error)) (string, error) {
	if err := handover.Check(m); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	proj := handover.ProjectDir(cwd)
	if err := mkdir(root, proj); err != nil {
		return "", err
	}
	here, err := present(root, proj, m.SessionID)
	if err != nil {
		return "", err
	}
	if len(here) > 0 && !back {
		return "", ErrExists
	}
	stage := filepath.Join(proj, stagePrefix+m.SessionID+"-"+random())
	if err := root.Mkdir(stage, 0o700); err != nil {
		return "", err
	}
	defer removeAll(root, stage)
	in := Source{Dir: dir, Rel: filepath.Join(stage, m.SessionID+".jsonl")}
	for i, f := range m.Files {
		if err := arrive(root, in.disk(f.Path), stage, f, func(off int64) ([]byte, error) { return fetch(i, off) }); err != nil {
			return "", err
		}
	}
	// Every file is here and whole: the old copy aside (a move back),
	// then the new one into place.
	bak := filepath.Join(proj, backupPrefix+m.SessionID)
	if len(here) > 0 {
		if _, err := root.Lstat(bak); err == nil {
			return "", errors.New("an earlier move of this session wasn't finished here: restart the deck to tidy it up")
		}
		if err := root.Mkdir(bak, 0o700); err != nil {
			return "", err
		}
		for _, name := range here {
			if err := rename(root, dir, filepath.Join(proj, name), filepath.Join(bak, name)); err != nil {
				_ = restore(root, dir, proj, m.SessionID) // nothing new is placed yet
				return "", err
			}
		}
	}
	for _, name := range []string{m.SessionID + ".jsonl", m.SessionID} {
		from := filepath.Join(stage, name)
		if _, err := root.Lstat(from); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err := rename(root, dir, from, filepath.Join(proj, name)); err != nil {
			_ = Undo(dir, cwd, m.SessionID)
			return "", err
		}
	}
	return filepath.Join(dir, proj, m.SessionID+".jsonl"), nil
}

// arrive fetches the file f into name (under stage), checking it.
func arrive(root *os.Root, name, stage string, f handover.File, fetch func(off int64) ([]byte, error)) error {
	if err := mkdirs(root, filepath.Dir(name), stage); err != nil {
		return err
	}
	out, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	var got int64
	for got < f.Size {
		b, err := fetch(got)
		if err == nil && len(b) == 0 {
			err = errors.New("the other machine sent less than it listed")
		}
		if err == nil && got+int64(len(b)) > f.Size {
			err = errors.New("the other machine sent more than it listed")
		}
		if err == nil {
			_, err = out.Write(b)
		}
		if err != nil {
			out.Close()
			return err
		}
		h.Write(b)
		got += int64(len(b))
	}
	if err := out.Close(); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
		return errors.New("a file of the conversation didn't arrive whole (its hash differs)")
	}
	return nil
}

// present names what the project folder proj holds of session: its
// transcript and its folder, compared without case (a file system may
// not tell them apart).
func present(root *os.Root, proj, session string) ([]string, error) {
	d, err := root.Open(proj)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	ents, err := d.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		if strings.EqualFold(e.Name(), session+".jsonl") || strings.EqualFold(e.Name(), session) {
			if e.Type()&fs.ModeSymlink != 0 {
				return nil, errSymlink
			}
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// Undo takes out the session a move wrote into dir for cwd, and puts back
// the copy it moved aside, if any (a move back). For a move that failed
// after its files were placed.
func Undo(dir, cwd, session string) error {
	if !handover.ValidSession(session) {
		return errors.New("not a session id")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	proj := handover.ProjectDir(cwd)
	for _, name := range []string{session + ".jsonl", session} {
		removeAll(root, filepath.Join(proj, name))
	}
	return restore(root, dir, proj, session)
}

// restore moves the backup of session in proj back into place, and
// removes the backup folder.
func restore(root *os.Root, dir, proj, session string) error {
	bak := filepath.Join(proj, backupPrefix+session)
	d, err := root.Open(bak)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	ents, err := d.ReadDir(-1)
	d.Close()
	if err != nil {
		return err
	}
	for _, e := range ents {
		if err := rename(root, dir, filepath.Join(bak, e.Name()), filepath.Join(proj, e.Name())); err != nil {
			return err
		}
	}
	return root.Remove(bak)
}

// Keep drops the copy a move back set aside: the move is done.
func Keep(dir, cwd, session string) error {
	if !handover.ValidSession(session) {
		return errors.New("not a session id")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	removeAll(root, filepath.Join(handover.ProjectDir(cwd), backupPrefix+session))
	return nil
}

// Sweep tidies the projects folder dir after a crash: files still
// arriving go, and a copy set aside by a move back goes back into place
// when nothing took its place (else it goes too: the move was done).
func Sweep(dir string) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return
	}
	defer root.Close()
	d, err := root.Open(".")
	if err != nil {
		return
	}
	projs, _ := d.ReadDir(-1)
	d.Close()
	for _, p := range projs {
		if !p.IsDir() {
			continue
		}
		pd, err := root.Open(p.Name())
		if err != nil {
			continue
		}
		ents, _ := pd.ReadDir(-1)
		pd.Close()
		for _, e := range ents {
			name := filepath.Join(p.Name(), e.Name())
			switch {
			case strings.HasPrefix(e.Name(), stagePrefix):
				removeAll(root, name)
			case strings.HasPrefix(e.Name(), backupPrefix):
				session := strings.TrimPrefix(e.Name(), backupPrefix)
				if _, err := root.Lstat(filepath.Join(p.Name(), session+".jsonl")); errors.Is(err, fs.ErrNotExist) {
					_ = restore(root, dir, p.Name(), session)
				} else {
					removeAll(root, name)
				}
			}
		}
	}
}

// rename moves from to to, both under root (whose folder is dir). os.Root
// has no rename before Go 1.25: the parents are checked to be folders, not
// links, through root first.
func rename(root *os.Root, dir, from, to string) error {
	for _, p := range []string{filepath.Dir(from), filepath.Dir(to)} {
		if fi, err := root.Lstat(p); err != nil || !fi.IsDir() {
			return errSymlink
		}
	}
	if _, err := root.Lstat(to); err == nil {
		return ErrExists
	}
	return filestore.Rename(filepath.Join(dir, from), filepath.Join(dir, to))
}

// removeAll removes name under root and everything in it, following no
// link.
func removeAll(root *os.Root, name string) {
	fi, err := root.Lstat(name)
	if err != nil {
		return
	}
	if fi.IsDir() {
		if d, err := root.Open(name); err == nil {
			ents, _ := d.ReadDir(-1)
			d.Close()
			for _, e := range ents {
				removeAll(root, filepath.Join(name, e.Name()))
			}
		}
	}
	_ = root.Remove(name)
}

func random() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// mkdir makes the folder name under root, unless it is one already; a
// symbolic link there refuses.
func mkdir(root *os.Root, name string) error {
	fi, err := root.Lstat(name)
	switch {
	case err == nil && fi.IsDir():
		return nil
	case err == nil:
		return errSymlink
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	return root.Mkdir(name, 0o700)
}

// mkdirs makes every folder from base down to name (base included).
func mkdirs(root *os.Root, name, base string) error {
	rel, err := filepath.Rel(base, name)
	if err != nil || !filepath.IsLocal(rel) && rel != "." {
		return errors.New("a file outside the session's folder")
	}
	cur := base
	if err := mkdir(root, cur); err != nil {
		return err
	}
	if rel == "." {
		return nil
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		if err := mkdir(root, cur); err != nil {
			return err
		}
	}
	return nil
}

// Files is this package as the agent service asks for it (agent.SessionFiles).
type Files struct{}

// List lists the conversation of session whose transcript is transcript,
// under the projects folder dir.
func (Files) List(dir, transcript, session string) ([]handover.File, error) {
	s, err := Locate(dir, transcript, session)
	if err != nil {
		return nil, err
	}
	return s.Files(session)
}

// Read reads a part of the file f of the conversation at transcript.
func (Files) Read(dir, transcript string, f handover.File, off int64) ([]byte, error) {
	rel, err := filepath.Rel(dir, transcript)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, errors.New("the transcript isn't in the account's projects folder")
	}
	return Source{Dir: dir, Rel: rel}.Read(f, off)
}

// Write writes a conversation another machine sent (Write).
func (Files) Write(dir, cwd string, m handover.Manifest, fetch func(i int, off int64) ([]byte, error)) (string, error) {
	return Write(dir, cwd, m, fetch)
}

// WriteBack writes a conversation coming back to this machine (WriteBack).
func (Files) WriteBack(dir, cwd string, m handover.Manifest, fetch func(i int, off int64) ([]byte, error)) (string, error) {
	return WriteBack(dir, cwd, m, fetch)
}

// Undo takes a written conversation out again (Undo).
func (Files) Undo(dir, cwd, session string) error { return Undo(dir, cwd, session) }

// Keep finishes a move back (Keep).
func (Files) Keep(dir, cwd, session string) error { return Keep(dir, cwd, session) }
