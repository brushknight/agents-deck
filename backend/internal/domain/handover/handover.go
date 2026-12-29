// Package handover holds the rules for moving an agent's conversation from
// one machine of a workspace to another (multi-node): what may travel,
// how much, and how the receiving machine checks what it gets.
//
// Only a Claude conversation travels: its transcript (<session>.jsonl)
// and the folder of the same name beside it (subagents' transcripts,
// tool results), each a regular file under the account's projects
// folder. Never the account's own files (credentials, settings), never a
// symbolic link, never a path out of that folder. It travels packed in
// one tar.gz archive, with its file list (ListName) last. The agent's
// work travels through git: the machine it leaves says which branch and
// commit it was on, and refuses while there is work that isn't pushed.
package handover

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Caps on what one move carries. They guard the receiving machine: a
// conversation over them is refused before anything is written there,
// and an archive that holds more than it said stops unpacking.
const (
	MaxFiles = 20000   // files in one conversation
	MaxBytes = 4 << 30 // all of them together, unpacked
	// Spare is the free disk the receiving machine keeps beyond the
	// conversation's size: with less, the move is refused before anything
	// is written.
	Spare = 1 << 30
	// Chunk is one part of the archive on the link when the machine asking
	// names no size (a machine from before sizes), and MaxChunk the most
	// one part may be: one live call between machines carries it, base64
	// in JSON, under the link's answer limit for a part (node.MaxActAnswer).
	Chunk    = 512 << 10
	MaxChunk = 4 << 20
	// MaxList is the most the file list in the archive may take.
	MaxList = 16 << 20
	maxRel  = 255
)

// ArchiveCap is the most the archive of files files and bytes bytes may
// take: gzip grows what doesn't pack by a few bytes per 64 KB, and tar
// adds a header and padding per file, and the list.
func ArchiveCap(files int, bytes int64) int64 {
	return bytes + bytes/1000 + int64(files)*4096 + MaxList + 1<<20
}

// ListName is the archive's last entry: the conversation's file list (a
// JSON array of File), each file's size and hash as the machine it left
// read them. The receiving machine checks every file it unpacked against
// it. The list travels in the archive, not in the manifest: a call's
// answer on the link stays small.
const ListName = ".files.json"

// TranscriptName is the transcript's name in the archive (the File with
// Path "").
func TranscriptName(session string) string { return session + ".jsonl" }

// sessionRe is a Claude session id: a UUID as Claude writes them, or the
// deck's own ids for tests (letters, digits, dashes).
var sessionRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{7,63}$`)

// ValidSession says whether id can name a Claude session's files.
func ValidSession(id string) bool { return sessionRe.MatchString(id) }

// File is one file of a conversation: its path under the session (""
// for the transcript itself, else "<session>/<rel>" beside it, written
// with "/"), its size and its SHA-256 (hex).
type File struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Work is where the agent's work stood in git on the machine it left:
// its branch and commit, and the upstream that has them.
type Work struct {
	Branch   string `json:"branch,omitempty"`
	Commit   string `json:"commit,omitempty"`
	Upstream string `json:"upstream,omitempty"`
	// Unpushed says why the work isn't all where another machine can get
	// it (changes not committed, commits not pushed); "" when it is.
	Unpushed string `json:"unpushed,omitempty"`
}

// Archive is the conversation packed in one tar.gz: its size and SHA-256.
type Archive struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Manifest is what the machine an agent leaves gives for it: the
// conversation's file count and size unpacked, and the archive it is
// packed in. Packing is set while the archive is still being made: the
// machine asking asks again.
type Manifest struct {
	SessionID  string  `json:"sessionId"`
	Title      string  `json:"title,omitempty"`
	AITitle    string  `json:"aiTitle,omitempty"`
	LastPrompt string  `json:"lastPrompt,omitempty"`
	Project    string  `json:"project,omitempty"` // its project's name, "" for none
	Folder     string  `json:"folder,omitempty"`  // the folder's last part there, for a project-less agent
	Work       Work    `json:"work"`
	Files      int     `json:"files"`
	Bytes      int64   `json:"bytes"`
	Archive    Archive `json:"archive"`
	Packing    bool    `json:"packing,omitempty"`
}

// Packed is a conversation as it was packed: its file count, its size
// unpacked, and the archive.
type Packed struct {
	Files   int
	Bytes   int64
	Archive Archive
}

// Plan is what the machine an agent leaves says of it before a move,
// changing nothing there: its conversation's file count and size, about
// how big its archive will be, and where its work stands in git.
type Plan struct {
	SessionID string `json:"sessionId"`
	Project   string `json:"project,omitempty"`
	Work      Work   `json:"work"`
	Files     int    `json:"files"`
	Bytes     int64  `json:"bytes"`
	Estimate  int64  `json:"estimate,omitempty"`
	// Refused is why the machine the agent leaves would refuse the move
	// once it is asked (not enough free disk there to pack it).
	Refused []string `json:"refused,omitempty"`
}

var (
	shaRe    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	commitRe = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	// branchRe is a branch name the receiving machine will hand to git:
	// no leading "-", no "..", no spaces or control characters.
	branchRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/-]{0,199}$`)
)

// Fits refuses a conversation of files files and bytes bytes over the
// caps, with its size and the caps.
func Fits(files int, bytes int64) error {
	if files <= MaxFiles && bytes <= MaxBytes {
		return nil
	}
	return fmt.Errorf("the conversation is %s in %d files, and a handover carries at most %s and %d files",
		Size(bytes), files, Size(MaxBytes), MaxFiles)
}

// Room refuses a move on the receiving machine when its disk, with free
// bytes free, can't take need bytes (the conversation unpacked and its
// archive beside it) and Spare more. The words name both numbers.
func Room(need, free int64) error {
	if free >= need+Spare {
		return nil
	}
	return fmt.Errorf("not enough free disk here: the move needs %s (%s for the conversation and its archive, and %s to spare), and %s is free",
		Size(need+Spare), Size(need), Size(Spare), Size(max(free, 0)))
}

// PackRoom refuses packing an archive of about archive bytes on the
// machine an agent leaves, with free bytes free: it needs that and Spare
// more.
func PackRoom(archive, free int64) error {
	if free >= archive+Spare {
		return nil
	}
	return fmt.Errorf("not enough free disk to pack the conversation there: it needs %s (about %s packed, and %s to spare), and %s is free",
		Size(archive+Spare), Size(archive), Size(Spare), Size(max(free, 0)))
}

// Needs is what a move of a conversation of bytes bytes, with an archive
// of about estimate bytes, takes on the receiving machine's disk: both
// (twice its size when there is no estimate).
func Needs(bytes, estimate int64) int64 {
	if estimate <= 0 {
		return 2 * bytes
	}
	return bytes + estimate
}

// ChunkOf is the size of one part of the archive for a read that asks for
// at most max bytes: Chunk when it names none, never more than MaxChunk
// nor less than 64 KB.
func ChunkOf(max int) int {
	switch {
	case max <= 0:
		return Chunk
	case max > MaxChunk:
		return MaxChunk
	case max < 64<<10:
		return 64 << 10
	}
	return max
}

// Size is n bytes as people read it: "512 KB", "749 MB", "1.2 GB".
func Size(n int64) string {
	switch {
	case n >= 1<<30:
		return trim(float64(n)/(1<<30)) + " GB"
	case n >= 1<<20:
		return trim(float64(n)/(1<<20)) + " MB"
	case n >= 1<<10:
		return trim(float64(n)/(1<<10)) + " KB"
	}
	return fmt.Sprintf("%d bytes", n)
}

func trim(f float64) string {
	if f >= 100 {
		return fmt.Sprintf("%.0f", f)
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", f), ".0")
}

// ValidRel says whether rel is a file of the session's folder as a
// manifest writes it: "<session>/<a>/<b>", clean, relative, no "..", no
// hidden first part trickery, at most 255 bytes.
func ValidRel(session, rel string) bool {
	if rel == "" {
		return true // the transcript
	}
	if len(rel) > maxRel || !utf8.ValidString(rel) || strings.ContainsAny(rel, "\\\x00") {
		return false
	}
	if path.Clean(rel) != rel || path.IsAbs(rel) {
		return false
	}
	head, rest, ok := strings.Cut(rel, "/")
	if !ok || head != session || rest == "" {
		return false
	}
	for _, part := range strings.Split(rest, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
		for _, r := range part {
			if r < 0x20 || r == 0x7f {
				return false
			}
		}
	}
	return true
}

// Check is m as another machine sent it, refused when it breaks a rule:
// a session id, a file count and size within the caps, an archive no
// bigger than such a conversation packs into, with a hash shaped as
// SHA-256, and a branch and commit git takes as names only.
func Check(m Manifest) error {
	if !ValidSession(m.SessionID) {
		return errors.New("not a session id")
	}
	if m.Files < 1 || m.Bytes < 0 {
		return errors.New("no transcript")
	}
	if err := Fits(m.Files, m.Bytes); err != nil {
		return err
	}
	if m.Archive.Size <= 0 || m.Archive.Size > ArchiveCap(m.Files, m.Bytes) || !shaRe.MatchString(m.Archive.SHA256) {
		return errors.New("no archive, or one bigger than its files")
	}
	if w := m.Work; w.Branch != "" && !branchRe.MatchString(w.Branch) || strings.Contains(w.Branch, "..") ||
		w.Commit != "" && !commitRe.MatchString(w.Commit) || w.Upstream != "" && !branchRe.MatchString(w.Upstream) {
		return errors.New("a branch or commit git wouldn't take as a name")
	}
	return nil
}

// CheckList is the file list from m's archive, refused when it breaks a
// rule: the transcript first and once, every other file under the
// session's folder, sizes and hashes shaped as such, and as many files
// and bytes as m says.
func CheckList(m Manifest, files []File) error {
	if len(files) == 0 || files[0].Path != "" {
		return errors.New("no transcript")
	}
	if len(files) != m.Files {
		return fmt.Errorf("%d files listed, %d said", len(files), m.Files)
	}
	var total int64
	seen := map[string]bool{}
	for i, f := range files {
		if i > 0 && f.Path == "" || seen[f.Path] {
			return errors.New("a file twice")
		}
		seen[f.Path] = true
		if !ValidRel(m.SessionID, f.Path) {
			return errors.New("a file outside the session's folder")
		}
		if f.Size < 0 || !shaRe.MatchString(f.SHA256) {
			return errors.New("a file with no size or hash")
		}
		total += f.Size
		if total > m.Bytes {
			return errors.New("more bytes listed than said")
		}
	}
	if total != m.Bytes {
		return errors.New("fewer bytes listed than said")
	}
	return nil
}

// ProjectDir is the folder name Claude keeps a working folder's sessions
// under, in an account's projects folder: the full path with every
// character but letters and digits made "-".
func ProjectDir(cwd string) string {
	var b strings.Builder
	for _, r := range cwd {
		if r < 0x80 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

type busyKey struct{}

// WithBusy gives ctx a check git work runs before each step: true stops
// it (an agent of this deck got into the folder's repository).
func WithBusy(ctx context.Context, busy func() bool) context.Context {
	return context.WithValue(ctx, busyKey{}, busy)
}

// Busy is ctx's check (WithBusy); false when it has none.
func Busy(ctx context.Context) bool {
	f, _ := ctx.Value(busyKey{}).(func() bool)
	return f != nil && f()
}
