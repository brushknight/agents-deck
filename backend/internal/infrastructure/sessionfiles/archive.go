package sessionfiles

// A conversation travels as one tar.gz archive: the machine it leaves
// packs it into a file in the deck's data folder, a part at a time, and
// the receiving machine fetches it into its staging folder, checks its
// hash, and unpacks it there file by file. Nothing holds a whole file, or
// the whole conversation, in memory.

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

// archivePrefix is the name of an archive being made or read, in the
// folder Pack is given.
const archivePrefix = "handover-"

// entry is a file of a conversation on disk, not read yet.
type entry struct {
	path string // as the manifest writes it
	size int64
}

// entries lists the conversation for session: the transcript, then the
// regular files of the folder beside it, with their sizes, reading none.
// A symbolic link anywhere refuses it. No cap: Size says how big it is.
func (s Source) entries(root *os.Root, session string) ([]entry, error) {
	var out []entry
	add := func(p string) error {
		fi, err := root.Lstat(s.disk(p))
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			return errSymlink
		}
		out = append(out, entry{path: p, size: fi.Size()})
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
	return out, walk(root, side, session, add)
}

// sample is how much of the transcript Size packs to guess how well the
// conversation packs.
const sample = 2 << 20

// Size is the conversation's file count and size, and about how big its
// archive will be (from packing the transcript's first part). Nothing is
// written; a symbolic link refuses it.
func (s Source) Size(session string) (files int, bytes, estimate int64, err error) {
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		return 0, 0, 0, err
	}
	defer root.Close()
	es, err := s.entries(root, session)
	if err != nil {
		return 0, 0, 0, err
	}
	for _, e := range es {
		bytes += e.size
	}
	f, err := root.Open(s.disk(""))
	if err != nil {
		return 0, 0, 0, err
	}
	defer f.Close()
	var c counter
	z, _ := gzip.NewWriterLevel(&c, gzip.DefaultCompression)
	n, err := io.Copy(z, io.LimitReader(f, sample))
	_ = z.Close()
	if err != nil {
		return 0, 0, 0, err
	}
	if n > 0 {
		estimate = int64(float64(bytes)*float64(c)/float64(n)) + int64(len(es))*512
	}
	return len(es), bytes, estimate, nil
}

type counter int64

func (c *counter) Write(b []byte) (int, error) { *c += counter(len(b)); return len(b), nil }

// ctxReader stops a read when ctx is done.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (r ctxReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(b)
}

// Pack packs the conversation for session into a new archive in the
// folder into: every file, then its list (handover.ListName). Each file
// is hashed as it is packed. The caps refuse it; so does a symbolic
// link, or a file that changes size while it is packed. It gives the
// archive's path; on an error nothing is left.
func (s Source) Pack(ctx context.Context, session, into string) (string, handover.Packed, error) {
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		return "", handover.Packed{}, err
	}
	defer root.Close()
	es, err := s.entries(root, session)
	if err != nil {
		return "", handover.Packed{}, err
	}
	var total int64
	for _, e := range es {
		total += e.size
	}
	if err := handover.Fits(len(es), total); err != nil {
		return "", handover.Packed{}, err
	}
	if into == "" {
		into = os.TempDir()
	}
	if err := os.MkdirAll(into, 0o700); err != nil {
		return "", handover.Packed{}, err
	}
	out, err := os.CreateTemp(into, archivePrefix+"*.tar.gz")
	if err != nil {
		return "", handover.Packed{}, err
	}
	keep := false
	defer func() {
		if !keep {
			out.Close()
			os.Remove(out.Name())
		}
	}()
	h := sha256.New()
	var size counter
	z, _ := gzip.NewWriterLevel(io.MultiWriter(out, h, &size), gzip.DefaultCompression)
	tw := tar.NewWriter(z)
	list := make([]handover.File, 0, len(es))
	for _, e := range es {
		f, err := s.packOne(ctx, root, tw, session, e)
		if err != nil {
			return "", handover.Packed{}, err
		}
		list = append(list, f)
	}
	lb, _ := json.Marshal(list)
	if len(lb) > handover.MaxList {
		return "", handover.Packed{}, errors.New("the conversation's file list is too long to move")
	}
	if err := tw.WriteHeader(&tar.Header{Name: handover.ListName, Size: int64(len(lb)), Mode: 0o600, Typeflag: tar.TypeReg}); err != nil {
		return "", handover.Packed{}, err
	}
	if _, err := tw.Write(lb); err != nil {
		return "", handover.Packed{}, err
	}
	if err := tw.Close(); err != nil {
		return "", handover.Packed{}, err
	}
	if err := z.Close(); err != nil {
		return "", handover.Packed{}, err
	}
	if err := out.Close(); err != nil {
		return "", handover.Packed{}, err
	}
	keep = true
	return out.Name(), handover.Packed{Files: len(list), Bytes: total,
		Archive: handover.Archive{Size: int64(size), SHA256: hex.EncodeToString(h.Sum(nil))}}, nil
}

// packOne packs the file e into tw, as its size was listed, hashing it.
func (s Source) packOne(ctx context.Context, root *os.Root, tw *tar.Writer, session string, e entry) (handover.File, error) {
	name := s.disk(e.path)
	if fi, err := root.Lstat(name); err != nil || !fi.Mode().IsRegular() {
		return handover.File{}, errSymlink
	}
	f, err := root.Open(name)
	if err != nil {
		return handover.File{}, err
	}
	defer f.Close()
	tn := e.path
	if tn == "" {
		tn = handover.TranscriptName(session)
	}
	if err := tw.WriteHeader(&tar.Header{Name: tn, Size: e.size, Mode: 0o600, Typeflag: tar.TypeReg}); err != nil {
		return handover.File{}, err
	}
	h := sha256.New()
	n, err := io.CopyN(io.MultiWriter(tw, h), ctxReader{ctx, f}, e.size)
	if err != nil {
		if n < e.size && errors.Is(err, io.EOF) {
			return handover.File{}, errors.New("a file of the conversation changed while it was packed")
		}
		return handover.File{}, err
	}
	return handover.File{Path: e.path, Size: e.size, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

// ReadArchive is up to max bytes of the archive at path (handover.ChunkOf),
// from off.
func ReadArchive(path string, off int64, max int) ([]byte, error) {
	if off < 0 {
		return nil, errors.New("no such part of the archive")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, handover.ChunkOf(max))
	n, err := f.ReadAt(buf, off)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return buf[:n], nil
}

// SweepArchives removes archives left in the folder dir (by a deck that
// stopped while it handed an agent over). Run before any handover starts.
func SweepArchives(dir string) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		if e.Type().IsRegular() && strings.HasPrefix(e.Name(), archivePrefix) && strings.HasSuffix(e.Name(), ".tar.gz") {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// Free is the disk space free at dir, or at the nearest folder above it
// that exists (dir may not be made yet); "" is the system's temporary
// folder, where Pack packs then.
func Free(dir string) (int64, error) {
	if dir == "" {
		dir = os.TempDir()
	}
	d := filepath.Clean(dir)
	for {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			return freeAt(d)
		}
		up := filepath.Dir(d)
		if up == d {
			return 0, errors.New("no folder to measure")
		}
		d = up
	}
}

// archiveName is the archive's name in a staging folder: never a name a
// file of the conversation has there (those are <session>.jsonl and
// <session>/...).
const archiveName = ".archive.tar.gz"

// fetchArchive fetches m's archive into name under root, part by part,
// and checks its size and hash.
func fetchArchive(root *os.Root, name string, m handover.Manifest, fetch func(off int64) ([]byte, error)) error {
	out, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	var got int64
	for got < m.Archive.Size {
		b, err := fetch(got)
		if err == nil && len(b) == 0 {
			err = errors.New("the other machine sent less than it said")
		}
		if err == nil && got+int64(len(b)) > m.Archive.Size {
			err = errors.New("the other machine sent more than it said")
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
	if hex.EncodeToString(h.Sum(nil)) != m.Archive.SHA256 {
		return errors.New("the conversation didn't arrive whole (its hash differs)")
	}
	return nil
}

// unpack unpacks the archive at name (under root) into the staging folder
// stage, as m says: only regular files, each named as the transcript or a
// file of the session's folder, once; no more files or bytes than m says
// (so no more than the caps), whatever the archive's headers claim; then
// the list last, which every file must match, size and hash.
func unpack(root *os.Root, name, stage string, m handover.Manifest) error {
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return errors.New("the conversation's archive isn't a tar.gz")
	}
	defer z.Close()
	tr := tar.NewReader(z)
	in := Source{Rel: filepath.Join(stage, handover.TranscriptName(m.SessionID))}
	got := map[string]handover.File{}
	var total int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return errors.New("the conversation's archive has no file list")
		}
		if err != nil {
			return fmt.Errorf("the conversation's archive can't be read: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			return errors.New("the conversation's archive holds something that isn't a regular file")
		}
		if hdr.Name == handover.ListName {
			return checkUnpacked(tr, hdr, m, got)
		}
		p := hdr.Name
		if p == handover.TranscriptName(m.SessionID) {
			p = ""
		} else if p == "" || !handover.ValidRel(m.SessionID, p) {
			return errors.New("the conversation's archive has a file outside the session's folder")
		}
		if _, dup := got[p]; dup {
			return errors.New("the conversation's archive has a file twice")
		}
		total += hdr.Size
		if hdr.Size < 0 || len(got)+1 > m.Files || total > m.Bytes {
			return errors.New("the conversation's archive holds more than it said")
		}
		sum, err := unpackOne(root, in.disk(p), stage, tr, hdr.Size)
		if err != nil {
			return err
		}
		got[p] = handover.File{Path: p, Size: hdr.Size, SHA256: sum}
	}
}

// unpackOne writes the size bytes from r into name under stage, a new
// file, and gives their hash.
func unpackOne(root *os.Root, name, stage string, r io.Reader, size int64) (string, error) {
	if err := mkdirs(root, filepath.Dir(name), stage); err != nil {
		return "", err
	}
	out, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, err = io.CopyN(io.MultiWriter(out, h), r, size)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", fmt.Errorf("a file of the conversation didn't unpack: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// checkUnpacked reads the list from r (its header hdr) and checks what
// was unpacked against it: the same files, sizes and hashes, and the
// list itself as m says.
func checkUnpacked(r io.Reader, hdr *tar.Header, m handover.Manifest, got map[string]handover.File) error {
	if hdr.Size < 0 || hdr.Size > handover.MaxList {
		return errors.New("the conversation's file list is too long")
	}
	var list []handover.File
	if err := json.NewDecoder(io.LimitReader(r, hdr.Size)).Decode(&list); err != nil {
		return errors.New("the conversation's file list can't be read")
	}
	if err := handover.CheckList(m, list); err != nil {
		return errors.New("the conversation's file list is refused: " + err.Error())
	}
	if len(got) != len(list) {
		return errors.New("the conversation's archive is missing files its list names")
	}
	for _, want := range list {
		if g, ok := got[want.Path]; !ok || g != want {
			return errors.New("a file of the conversation didn't arrive whole (its hash differs)")
		}
	}
	return nil
}
