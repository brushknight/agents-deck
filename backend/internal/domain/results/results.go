// Package results holds the rules for an agent's results: what it changed
// in its folder (the git state there), the diff, and a file from that
// folder, read on the machine that runs the agent and shown or copied on
// the machine you are on. These rules are the same on both: the owner
// refuses what they refuse before it reads anything, and the asking machine
// cleans what comes back before it reaches a terminal.
package results

import (
	"errors"
	"path"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits. A summary lists at most MaxChanged files; a diff is cut at
// MaxDiff bytes; a file over MaxFile bytes isn't read; a path is at most
// MaxPath bytes.
const (
	MaxChanged = 200
	MaxDiff    = 1 << 20
	MaxFile    = 8 << 20
	MaxPath    = 1024
	// MaxAnswer is the most of the agent's last answer a summary carries
	// (model.LastAnswerMax keeps no more).
	MaxAnswer = 1000
)

// Change is a file the agent's folder has changed against its last commit,
// as git status says it: "modified", "added", "deleted", "renamed" or
// "untracked".
type Change struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

// Summary is what an agent left: its folder's git state and its last
// answer, with the links it gave.
type Summary struct {
	Agent   string    `json:"agent"`
	Machine string    `json:"machine,omitempty"` // the machine that runs it; "" for this one
	Folder  string    `json:"folder"`
	Git     bool      `json:"git"`              // the folder is in a git repository
	Branch  string    `json:"branch,omitempty"` // "" when detached or not in git
	Head    string    `json:"head,omitempty"`   // the last commit, short
	Changed []Change  `json:"changed"`
	More    int       `json:"more,omitempty"` // changed files past MaxChanged, not listed
	Answer  string    `json:"answer,omitempty"`
	At      time.Time `json:"answerAt,omitzero"`
	Links   []string  `json:"links,omitempty"`
}

// Diff is the folder's changes against its last commit (git diff HEAD),
// cut at MaxDiff bytes (Cut).
type Diff struct {
	Text string `json:"diff"`
	Cut  bool   `json:"cut,omitempty"`
}

// File is a file from the agent's folder: its path there, size and bytes.
type File struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Data []byte `json:"data"` // base64 in JSON
}

var (
	// ErrBadPath: a path that isn't a plain relative path inside the
	// folder.
	ErrBadPath = errors.New("a file is named by its path inside the agent's folder: no leading /, no .., at most 1024 bytes")
	// ErrSecret: a file that may hold a secret (the .git folder, .env
	// files, keys) is never read.
	ErrSecret = errors.New("that file may hold a secret, so it isn't read: copy it on its machine if you need it")
)

// CleanPath is rel as a path inside an agent's folder, slash separated and
// cleaned, or an error: no absolute path, no "..", no empty, control or
// invalid characters, nothing past MaxPath, and nothing that may hold a
// secret (Secret). It doesn't look at the disk: the owner still refuses a
// link out of the folder when it opens the file.
func CleanPath(rel string) (string, error) {
	if rel == "" || len(rel) > MaxPath || !utf8.ValidString(rel) || strings.ContainsAny(rel, "\\") {
		return "", ErrBadPath
	}
	for _, r := range rel {
		if r < 0x20 || r == 0x7f || r >= 0x80 && r <= 0x9f {
			return "", ErrBadPath
		}
	}
	if strings.HasPrefix(rel, "/") {
		return "", ErrBadPath
	}
	for _, part := range strings.Split(rel, "/") {
		if part == ".." {
			return "", ErrBadPath
		}
	}
	p := path.Clean(rel)
	if p == "." || strings.HasPrefix(p, "../") {
		return "", ErrBadPath
	}
	if Secret(p) {
		return "", ErrSecret
	}
	return p, nil
}

// Secret says whether a path inside a folder names a file that may hold a
// secret: anything in a .git folder, .env files, private keys and key
// stores.
func Secret(p string) bool {
	parts := strings.Split(p, "/")
	for _, part := range parts[:len(parts)-1] {
		if part == ".git" || part == ".ssh" || part == ".gnupg" || part == ".aws" {
			return true
		}
	}
	name := strings.ToLower(parts[len(parts)-1])
	switch {
	case name == ".git", name == ".env", strings.HasPrefix(name, ".env."), name == ".netrc", name == ".npmrc", name == ".pypirc":
		return true
	case strings.HasPrefix(name, "id_rsa"), strings.HasPrefix(name, "id_ed25519"), strings.HasPrefix(name, "id_ecdsa"), strings.HasPrefix(name, "id_dsa"):
		return true
	}
	for _, ext := range []string{".pem", ".key", ".p12", ".pfx", ".keystore", ".jks"} {
		if strings.HasSuffix(name, ext) {
			return true
		}
	}
	return false
}

// Clean is text from another machine (a file's path, a branch, an answer)
// made safe to print on a terminal: no control characters (C0, DEL, C1),
// so no escape sequence, and no invalid UTF-8; at most max bytes (0: no
// limit), cut at a whole character. keepLines keeps newlines and tabs (a
// diff, an answer read as text).
func Clean(s string, max int, keepLines bool) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r == utf8.RuneError && size <= 1 {
			continue
		}
		if r < 0x20 && !(keepLines && (r == '\n' || r == '\t')) || r == 0x7f || r >= 0x80 && r <= 0x9f {
			continue
		}
		if max > 0 && b.Len()+utf8.RuneLen(r) > max {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

// CleanSummary is s from another machine made safe to print: every text
// in it cleaned, the lists cut to their limits, and every link still a
// link (Link).
func CleanSummary(s Summary) Summary {
	s.Agent = Clean(s.Agent, 64, false)
	s.Machine = Clean(s.Machine, 64, false)
	s.Folder = Clean(s.Folder, MaxPath, false)
	s.Branch = Clean(s.Branch, 256, false)
	s.Head = Clean(s.Head, 64, false)
	if len(s.Changed) > MaxChanged {
		s.More += len(s.Changed) - MaxChanged
		s.Changed = s.Changed[:MaxChanged]
	}
	for i, c := range s.Changed {
		s.Changed[i] = Change{Path: Clean(c.Path, MaxPath, false), Status: Clean(c.Status, 16, false)}
	}
	if s.Changed == nil {
		s.Changed = []Change{}
	}
	s.Answer = Clean(s.Answer, MaxAnswer*4, false)
	var links []string
	for _, l := range s.Links {
		if Link(l) && len(links) < MaxLinks {
			links = append(links, l)
		}
	}
	s.Links = links
	return s
}
