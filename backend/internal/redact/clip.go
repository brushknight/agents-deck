package redact

import "strings"

// margin is how far past the cut Clip redacts at first: more than any known
// key shape is long, so the window seldom has to grow.
const margin = 512

// Clip is s redacted, then cut to n runes ("…" last). It gives the same text
// as cutting String(s), but redacts only the head of s that the cut keeps,
// so a long text (a pasted file, a big heredoc) is not scanned whole while
// the store waits on it.
//
// Redacting first matters: a cut through a key leaves its start too short
// for String to know it. The head ends at whitespace, so no key runs across
// its end, and it grows until its redacted text is longer than the cut.
func Clip(s string, n int) string {
	if n < 1 {
		return ""
	}
	for w := n + margin; ; w *= 2 {
		head, more := window(s, w)
		out := []rune(String(head))
		if !more && len(out) <= n {
			return string(out)
		}
		if len(out) >= n {
			return string(out[:n-1]) + "…"
		}
	}
}

// window is s up to the first whitespace at or after rune w, and whether
// any of s is left after it. Every key shape String knows is a run without
// whitespace, or (a private key block) is redacted to the end of the text,
// so none is cut by the window's end.
func window(s string, w int) (string, bool) {
	i := 0
	for at := range s {
		if i == w {
			if j := strings.IndexAny(s[at:], " \t\n\f\r"); j >= 0 {
				return s[:at+j], true
			}
			return s, false
		}
		i++
	}
	return s, false
}
