// Package redact takes secrets out of text the deck keeps about an agent:
// its last prompt, its last answer, what it is doing, the question it asks.
// That text goes out to the browser, the boards, MCP clients and logs, so a
// key pasted into a prompt must not travel with it.
//
// String replaces each secret it recognises with "[redacted:<kind>]":
//
//   - keys with a known shape: Anthropic, OpenAI, GitHub, Slack, AWS, Google,
//     Stripe, Paddle, agents deck tokens (adk_), JSON Web Tokens and private
//     key blocks (PEM and PGP, in any case, with or without their END line);
//   - the value after "Bearer", the user and password after "Basic", the
//     value after a password, token, secret or API key name ("token=…",
//     "API_KEY: …", "password => …"), and a password in a URL;
//   - any other long run of letters and digits that looks random (mixed case
//     and digits, high entropy), the shape most keys have.
//
// It keeps what names the secret ("Bearer ", "token=", the URL's user) so the
// text still reads. Ordinary prompts, paths, commit hashes and UUIDs come
// back unchanged.
package redact

import (
	"encoding/base64"
	"math"
	"regexp"
	"strings"
)

// Mark is what a secret of the given kind turns into.
func Mark(kind string) string { return "[redacted:" + kind + "]" }

type rule struct {
	kind string
	re   *regexp.Regexp
	// keep is how many leading submatches to keep in front of the mark (the
	// name of the secret: "Bearer ", "token=", "https://user:").
	keep int
	// ok, when set, says whether the secret itself (the last submatch, or the
	// whole match) is one: a value with no digit after "Bearer" is a word.
	ok func(string) bool
}

// rules run in order: specific shapes first, so a GitHub token says
// "github" and not "token".
var rules = []rule{
	{"private-key", regexp.MustCompile(keyLine("BEGIN") + `[\s\S]*?(?:` + keyLine("END") + `|$)`), 0, nil},
	{"anthropic", regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{16,}`), 0, nil},
	{"openai", regexp.MustCompile(`\bsk-(?:proj-|svcacct-|admin-)?[A-Za-z0-9_-]{20,}`), 0, hasDigit},
	{"github", regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,})`), 0, nil},
	{"slack", regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9-]{10,}`), 0, nil},
	{"aws", regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), 0, nil},
	{"google", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}`), 0, nil},
	{"stripe", regexp.MustCompile(`\b(?:sk|rk|pk)_(?:live|test)_[A-Za-z0-9]{16,}`), 0, nil},
	{"paddle", regexp.MustCompile(`\bpdl_(?:live|sdbx|test)_[A-Za-z0-9_]{10,}`), 0, nil},
	{"agents-deck", regexp.MustCompile(`\badk_[A-Za-z0-9_-]{16,}`), 0, nil},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`), 0, nil},
	{"bearer", regexp.MustCompile(`(?i)(\bbearer\s+)([A-Za-z0-9._~+/=-]{12,})`), 1, hasDigit},
	// "Authorization: Basic <value>": anything but a plain word after it.
	{"basic-auth", regexp.MustCompile(`(\b` + fold("authorization") + `["']?\s*[:=]\s*["']?` + fold("basic") + `\s+)([^\s"',;\[][^\s"',;]{3,})`), 1, notWord},
	{"password", regexp.MustCompile(`([a-z][a-z0-9+.-]*://[^\s:/@]+:)([^\s@/\[][^\s@/]{2,})(@)`), 2, nil},
	{"secret", regexp.MustCompile(`(?i)(\b[a-z0-9_.-]*(?:password|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|auth[_-]?key|private[_-]?key)["']?\s*(?:=>|[:=])\s*["']?)([^\s"',;\[][^\s"',;]{5,})`), 1, secretValue},
}

// fold is a pattern for the ASCII word w in any case ("[Bb][Ee]…"). The
// regexp flag (?i) would also take the Kelvin sign for K and the long s for
// S, which Clip's window does not know as header letters.
func fold(w string) string {
	var b strings.Builder
	for _, c := range w {
		lo, up := strings.ToLower(string(c)), strings.ToUpper(string(c))
		if lo == up {
			b.WriteString(regexp.QuoteMeta(string(c)))
			continue
		}
		b.WriteString("[" + up + lo + "]")
	}
	return b.String()
}

// keyLine is a private key block's BEGIN or END line, in any case:
// "-----BEGIN RSA PRIVATE KEY-----", "-----END PGP PRIVATE KEY BLOCK-----".
func keyLine(word string) string {
	return `-----` + fold(word) + ` [A-Za-z0-9 ]*` + fold("PRIVATE KEY") + `(?:` + fold(" BLOCK") + `)?-----`
}

var keyEnd = regexp.MustCompile(keyLine("END"))

// KeyEnd is where the first END line of a private key block in s ends, or
// -1. A text that starts part way into a block (the end of a log) has its
// END line and not its BEGIN line, so String leaves it as it is.
func KeyEnd(s string) int {
	if loc := keyEnd.FindStringIndex(s); loc != nil {
		return loc[1]
	}
	return -1
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func hasDigit(s string) bool { return strings.ContainsAny(s, "0123456789") }

// notNumber: "tokens: 120000" is a count, not a secret.
func notNumber(s string) bool { return strings.Trim(s, "0123456789.,_kKmM") != "" }

// secretValue: not a count, and not the ">" of "=>" with a mark after it:
// a second pass reads "password=>[redacted:secret]" as "password=" and the
// value ">[redacted:secret]", and the store's pass over a clipped text sees
// ">[redacted:priva…".
func secretValue(s string) bool { return notNumber(s) && !arrowMark(s) }

func arrowMark(s string) bool {
	t, ok := strings.CutPrefix(s, ">")
	if !ok {
		return false
	}
	t = strings.TrimSuffix(t, "…")
	if strings.HasPrefix("[redacted:", t) {
		return true
	}
	kind, ok := strings.CutPrefix(t, "[redacted:")
	return ok && strings.Trim(strings.TrimSuffix(kind, "]"), "abcdefghijklmnopqrstuvwxyz-") == ""
}

// notWord: "Authorization: Basic auth" names a scheme; "Basic Zm9v…" is a
// value. A plain word is letters only, upper case at most first, and a
// clipped one ("Basic Rea…") is still one.
func notWord(s string) bool {
	s = strings.TrimSuffix(s, "…")
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || i == 0 && c >= 'A' && c <= 'Z') {
			return true
		}
	}
	return false
}

// basicWord is "Basic" and the whitespace or colon after it, in any case.
var basicWord = regexp.MustCompile(`\b` + fold("basic") + `(?:\s+|:\s*)`)

// basicValues marks the value after "Basic" anywhere, header name or not,
// when it is base64 of "user:password". Each "Basic" is judged on its own,
// even one inside a value marked before it (a regexp match would swallow
// "Basic Basic <value>" whole and skip the second), so a second pass finds
// nothing the first one left.
func basicValues(s string) string {
	locs := basicWord.FindAllStringIndex(s, -1)
	if locs == nil {
		return s
	}
	var b strings.Builder
	last := 0
	for _, l := range locs {
		end := l[1]
		for end < len(s) && base64Byte(s[end]) {
			end++
		}
		if end-l[1] < 4 {
			continue
		}
		for pad := 0; pad < 2 && end < len(s) && s[end] == '='; pad++ {
			end++
		}
		if !userPassword(s[l[1]:end]) {
			continue
		}
		b.WriteString(s[last:l[1]])
		b.WriteString(Mark("basic-auth"))
		last = end
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func base64Byte(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/'
}

// userPassword: the value after "Basic" is base64 of "user:password", so
// it decodes to printable text, then a colon: after a user of two
// characters or more, or, with no user at all (":token", as curl -u :token
// and Azure DevOps tokens send), before a password of eight or more.
// "Basic setup" and other prose decode to bytes that are not text. Only
// the start counts (the padding, and the rest of the password, do not), so
// a value cut short is judged as the whole one: a cut never makes a value
// that redacts when the whole one did not.
func userPassword(s string) bool {
	r := strings.TrimRight(s, "=")
	r = r[:len(r)-boolInt(len(r)%4 == 1)]
	b, err := base64.RawStdEncoding.DecodeString(r)
	if err != nil {
		return false
	}
	colon := -1
	for i, c := range b {
		switch {
		case c < ' ' || c > '~':
			return false
		case colon < 0 && c == ':':
			if i >= 2 {
				return true
			}
			if i == 1 {
				return false
			}
			colon = i
		case colon == 0 && i >= 8:
			return true
		}
	}
	return false
}

// long is a candidate for the entropy check: a run of key characters.
var long = regexp.MustCompile(`[A-Za-z0-9_+=-]{32,}`)

// String returns s with every secret it finds replaced by its Mark.
func String(s string) string {
	if s == "" {
		return s
	}
	for _, r := range rules {
		if !r.re.MatchString(s) {
			continue
		}
		s = r.re.ReplaceAllStringFunc(s, func(m string) string {
			sub := r.re.FindStringSubmatch(m)
			if r.ok != nil && !r.ok(sub[len(sub)-1-boolInt(r.keep == 2)]) {
				return m
			}
			switch r.keep {
			case 1:
				return sub[1] + Mark(r.kind)
			case 2:
				return sub[1] + Mark(r.kind) + sub[3]
			}
			return Mark(r.kind)
		})
	}
	s = basicValues(s)
	return long.ReplaceAllStringFunc(s, func(m string) string {
		if looksRandom(m) {
			return Mark("token")
		}
		return m
	})
}

// looksRandom reports whether a long run of key characters reads like a
// generated key: upper and lower case letters and digits, and close to the
// entropy of random base62. Words joined by underscores or dashes, hex
// (commit hashes, digests) and UUIDs fall short of it.
func looksRandom(s string) bool {
	if strings.Contains(s, "redacted") {
		return false
	}
	var lower, upper, digit bool
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z':
			lower = true
		case c >= 'A' && c <= 'Z':
			upper = true
		case c >= '0' && c <= '9':
			digit = true
		}
	}
	if !lower || !upper || !digit {
		return false
	}
	return entropy(s) >= 4.0
}

// entropy is the Shannon entropy of s in bits per character.
func entropy(s string) float64 {
	n := float64(len(s))
	counts := map[rune]int{}
	for _, c := range s {
		counts[c]++
	}
	var h float64
	for _, k := range counts {
		p := float64(k) / n
		h -= p * math.Log2(p)
	}
	return h
}
