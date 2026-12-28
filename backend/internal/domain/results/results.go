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
	"slices"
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

// What may hold a secret (Secret, SecretGlobs), all lower case: a path
// is compared in lower case, since a folder may not tell case apart (macOS).
var (
	secretDirs     = []string{".git", ".ssh", ".gnupg", ".aws"}
	secretNames    = []string{".netrc", ".npmrc", ".pypirc"}
	secretPrefixes = []string{".env", "id_rsa", "id_ed25519", "id_ecdsa", "id_dsa"}
	secretExts     = []string{".pem", ".key", ".p12", ".pfx", ".keystore", ".jks"}
)

// Secret says whether a path inside a folder names a file that may hold a
// secret: anything in a .git, .ssh, .gnupg or .aws folder, .env files
// (.env, .envrc, .env.local, ...), private keys and key stores. Case
// doesn't count.
func Secret(p string) bool {
	parts := strings.Split(strings.ToLower(p), "/")
	for _, part := range parts {
		if slices.Contains(secretDirs, part) {
			return true
		}
	}
	name := parts[len(parts)-1]
	if slices.Contains(secretNames, name) {
		return true
	}
	for _, pre := range secretPrefixes {
		if strings.HasPrefix(name, pre) {
			return true
		}
	}
	for _, ext := range secretExts {
		if strings.HasSuffix(name, ext) {
			return true
		}
	}
	return false
}

// SecretGlobs are git pathspecs that leave out what Secret names, for a
// diff: ":(exclude,icase,glob)..." each.
func SecretGlobs() []string {
	var out []string
	add := func(g string) { out = append(out, ":(exclude,icase,glob)"+g) }
	for _, d := range secretDirs {
		add("**/" + d + "/**")
		add("**/" + d)
	}
	for _, n := range secretNames {
		add("**/" + n)
	}
	for _, p := range secretPrefixes {
		add("**/" + p + "*")
	}
	for _, e := range secretExts {
		add("**/*" + e)
	}
	return out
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

// Shown is text from another machine as a terminal or a screen may show
// it, the one cleaner for all of them: Clean (no control characters, no
// invalid UTF-8; keepLines keeps newlines and tabs), and none of the
// characters that change the reading direction or hide in a text, which
// can make a name read as another one (Unseen). At most max bytes (0: no
// limit), cut at a whole character.
func Shown(s string, max int, keepLines bool) string {
	s = Clean(s, 0, keepLines)
	if strings.ContainsFunc(s, Unseen) {
		s = strings.Map(func(r rune) rune {
			if Unseen(r) {
				return -1
			}
			return r
		}, s)
	}
	return Clean(s, max, keepLines)
}

// Unseen: a character that draws nothing and changes how the text around
// it reads: the direction marks, embeddings, overrides and isolates, the
// line and paragraph separators, the zero-width space, the byte order
// mark, the soft hyphen, the fillers and the tag characters. The
// zero-width joiner and non-joiner and the variation selectors stay: emoji
// and some scripts are written with them.
func Unseen(r rune) bool {
	switch {
	case r == 0x061c, r == 0x180e, r == 0xfeff:
		return true
	case r == 0x200b, r == 0x200e, r == 0x200f, r >= 0x2028 && r <= 0x202e, r >= 0x2060 && r <= 0x2069:
		return true
	case r == 0x00ad, r == 0x034f, r == 0x115f, r == 0x1160, r == 0x3164, r == 0xffa0:
		return true // soft hyphen, grapheme joiner, the fillers
	case r >= 0xe0000 && r <= 0xe007f:
		return true // tag characters: text a program reads and a person doesn't see
	}
	return false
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
