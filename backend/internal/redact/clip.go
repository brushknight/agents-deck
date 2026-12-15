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
// for String to know it. The head ends at whitespace that no key runs
// across (window), and it grows until its redacted text is longer than the
// cut.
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
		// With more text after the window, a cut is certain only when the
		// redacted window is longer than n: a private key block with no end
		// takes the rest of the text into its mark, so it may end at n.
		if !more || len(out) > n {
			return string(out[:n-1]) + "…"
		}
	}
}

// window is s up to the first whitespace at or after rune w that no key
// shape runs across, and whether any of s is left after it.
//
// Most key shapes String knows are runs without whitespace. The others:
//   - a private key block's header has spaces ("-----BEGIN RSA PRIVATE KEY",
//     "-----begin pgp private key block"), so the window never ends inside
//     one; the block itself is redacted to the end of the text when its end
//     is past the window;
//   - "Bearer <value>", "Authorization: Basic <value>", "Basic <value>",
//     "Basic: <value>",
//     "<name>: <value>" and "<name> => <value>" have whitespace before the
//     value, but what comes before it is kept as it is, and the value is past
//     the window.
//
// So the redacted window is the start of String(s), and Clip cuts the same
// text.
func window(s string, w int) (string, bool) {
	i := 0
	for at := range s {
		if i == w {
			hdr := inPEMHeader(s, at)
			for k := at; k < len(s); k++ {
				c := s[k]
				switch c {
				case ' ', '\t', '\n', '\f', '\r':
					if !(c == ' ' && (hdr || afterBegin(s[:k]))) {
						return s[:k], true
					}
				}
				hdr = hdr && headerByte(c) || c == ' ' && afterBegin(s[:k])
			}
			return s, false
		}
		i++
	}
	return s, false
}

// afterBegin reports whether s ends in "-----BEGIN", in any case.
func afterBegin(s string) bool {
	const b = "-----BEGIN"
	return len(s) >= len(b) && strings.EqualFold(s[len(s)-len(b):], b)
}

// inPEMHeader reports whether s[:k] ends inside a private key block's
// header: "-----BEGIN " and then only letters, digits and spaces.
func inPEMHeader(s string, k int) bool {
	i := k
	for i > 0 && headerByte(s[i-1]) {
		i--
	}
	return strings.HasSuffix(s[:i], "-----") && len(s[i:k]) >= 6 && strings.EqualFold(s[i:i+6], "BEGIN ")
}

// headerByte is a byte a private key header's name can hold.
func headerByte(c byte) bool {
	return c == ' ' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
}
