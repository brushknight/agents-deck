// Package diagnostics holds the rule for what a diagnostics report may say:
// versions, the platform, counts and board models stay; names, folders,
// addresses and the like are left out.
package diagnostics

import (
	"regexp"
	"sort"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/redact"
)

// Redactor takes names out of a line of text: the words it was given, and
// anything shaped like a path, an e-mail, an address or a host.
type Redactor struct {
	words []string // replaced wherever they appear, longest first
}

// NewRedactor knows the names to leave out. Each is trimmed; names under
// three characters are left alone, so a short word can't eat the report.
// A name that holds a key (an agent titled "deploy password: …") is known
// as it reads after Secrets too, since the log has its keys out before the
// names go; a name that is nothing but a key adds nothing.
func NewRedactor(names []string) Redactor {
	set := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if len([]rune(s)) >= 3 {
			set[s] = true
		}
	}
	for _, s := range names {
		add(s)
		if r := redact.String(s); r != s && strings.TrimSpace(markRe.ReplaceAllString(r, "")) != "" {
			add(r)
		}
	}
	r := Redactor{}
	for w := range set {
		r.words = append(r.words, w)
	}
	sort.Slice(r.words, func(i, j int) bool { return len(r.words[i]) > len(r.words[j]) })
	return r
}

var (
	quotedRe = regexp.MustCompile(`"[^"\n]*"|“[^”\n]*”|«[^»\n]*»`)
	pathRe   = regexp.MustCompile(`(?:~|[A-Za-z]:)?(?:[/\\][^/\\\s:"',;()\[\]]+){2,}[/\\]?`)
	ipv4Re   = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}(?::\d+)?\b`)
	ipv6Re   = regexp.MustCompile(`\b(?:[0-9a-fA-F]{1,4}:){3,7}[0-9a-fA-F]{1,4}\b|\bfe80::[0-9a-fA-F:]+`)
	macRe    = regexp.MustCompile(`\b(?:[0-9a-fA-F]{2}[:-]){5}[0-9a-fA-F]{2}\b`)
	emailRe  = regexp.MustCompile(`[\w.+-]+@[\w-]+\.[\w.-]+`)
	localRe  = regexp.MustCompile(`\b[\w-]+\.local\b`)
	markRe   = regexp.MustCompile(`\[redacted:[a-z-]+\]`) // what redact.String leaves
)

// keptPaths are API paths and device files, not anyone's folders.
var keptPaths = []string{"/v1/", "/admin/v1/", "/local/", "/dev/", "/login", "/hook", "/settings"}

// Clean is s with its names left out.
func (r Redactor) Clean(s string) string {
	s = quotedRe.ReplaceAllString(s, `"…"`)
	s = emailRe.ReplaceAllString(s, "<email>")
	s = pathRe.ReplaceAllStringFunc(s, func(p string) string {
		if strings.Trim(p, "0123456789/") == "" {
			return p // a date in the log's prefix
		}
		for _, k := range keptPaths {
			if strings.HasPrefix(p, k) || p+"/" == k {
				return p
			}
		}
		return "<path>"
	})
	for _, w := range r.words {
		s = replaceFold(s, w, "<name>")
	}
	s = macRe.ReplaceAllString(s, "<mac>")
	s = ipv6Re.ReplaceAllString(s, "<address>")
	s = ipv4Re.ReplaceAllString(s, "<address>")
	s = localRe.ReplaceAllString(s, "<host>")
	return s
}

// replaceFold replaces every case-insensitive occurrence of old.
func replaceFold(s, old, repl string) string {
	if old == "" {
		return s
	}
	lo, lold := strings.ToLower(s), strings.ToLower(old)
	if len(lo) != len(s) || len(lold) != len(old) {
		return strings.ReplaceAll(s, old, repl) // case folding changed the length: plain match
	}
	var b strings.Builder
	for {
		i := strings.Index(lo, lold)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		b.WriteString(repl)
		s, lo = s[i+len(old):], lo[i+len(old):]
	}
}
