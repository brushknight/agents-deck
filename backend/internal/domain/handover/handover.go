// Package handover holds the rules for moving an agent's conversation from
// one machine of a workspace to another (multi-node): what may travel,
// how much, and how the receiving machine checks what it gets.
//
// Only a Claude conversation travels: its transcript (<session>.jsonl)
// and the folder of the same name beside it (subagents' transcripts,
// tool results), each a regular file under the account's projects
// folder. Never the account's own files (credentials, settings), never a
// symbolic link, never a path out of that folder. The agent's work
// travels through git: the machine it leaves says which branch and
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

// Caps on what one move carries.
const (
	MaxFiles = 500      // files in one conversation
	MaxBytes = 64 << 20 // all of them together
	Chunk    = 512 << 10
	maxRel   = 255
)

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

// Manifest is what the machine an agent leaves gives for it.
type Manifest struct {
	SessionID  string `json:"sessionId"`
	Title      string `json:"title,omitempty"`
	AITitle    string `json:"aiTitle,omitempty"`
	LastPrompt string `json:"lastPrompt,omitempty"`
	Project    string `json:"project,omitempty"` // its project's name, "" for none
	Folder     string `json:"folder,omitempty"`  // the folder's last part there, for a project-less agent
	Work       Work   `json:"work"`
	Files      []File `json:"files"`
}

var (
	shaRe    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	commitRe = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	// branchRe is a branch name the receiving machine will hand to git:
	// no leading "-", no "..", no spaces or control characters.
	branchRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/-]{0,199}$`)
)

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
// a session id, the transcript first and once, every other file under the
// session's folder, sizes and the count within the caps, hashes shaped
// as SHA-256, and a branch and commit git takes as names only.
func Check(m Manifest) error {
	if !ValidSession(m.SessionID) {
		return errors.New("not a session id")
	}
	if len(m.Files) == 0 || m.Files[0].Path != "" {
		return errors.New("no transcript")
	}
	if len(m.Files) > MaxFiles {
		return fmt.Errorf("more than %d files", MaxFiles)
	}
	var total int64
	seen := map[string]bool{}
	for i, f := range m.Files {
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
		if total > MaxBytes {
			return fmt.Errorf("more than %d MB", MaxBytes>>20)
		}
	}
	if w := m.Work; w.Branch != "" && !branchRe.MatchString(w.Branch) || strings.Contains(w.Branch, "..") ||
		w.Commit != "" && !commitRe.MatchString(w.Commit) || w.Upstream != "" && !branchRe.MatchString(w.Upstream) {
		return errors.New("a branch or commit git wouldn't take as a name")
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
