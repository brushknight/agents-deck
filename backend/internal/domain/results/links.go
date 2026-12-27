package results

import (
	"regexp"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/redact"
)

// MaxLinks is the most links an agent's answer gives (Links), each at most
// MaxLink bytes.
const (
	MaxLinks = 4
	MaxLink  = 512
)

var linkRe = regexp.MustCompile(`https://[^\s<>()\[\]"'` + "`" + `]+`)

// Links is the https links in text (an agent's answer as it wrote it, in
// Markdown), in order, each once: at most MaxLinks, each a whole link
// (Link). Punctuation that ends a sentence isn't part of a link.
func Links(text string) []string {
	var out []string
	for _, m := range linkRe.FindAllString(text, -1) {
		m = strings.TrimRight(m, ".,;:!?*_~")
		if !Link(m) || contains(out, m) {
			continue
		}
		out = append(out, m)
		if len(out) == MaxLinks {
			break
		}
	}
	return out
}

// Kept is Links(text) without a link a redaction would change (a token
// in its query, say): what the deck keeps and shows as an agent's results.
func Kept(text string) []string {
	var out []string
	for _, l := range Links(text) {
		if redact.String(l) == l {
			out = append(out, l)
		}
	}
	return out
}

// Link says whether s is a link a screen may show and open: https, a host,
// at most MaxLink bytes, no user or password in it, nothing but printable
// ASCII.
func Link(s string) bool {
	if len(s) > MaxLink || !strings.HasPrefix(s, "https://") {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x20 || s[i] >= 0x7f {
			return false
		}
	}
	rest, ok := strings.CutPrefix(s, "https://")
	if !ok {
		return false
	}
	host := rest
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		host = rest[:i]
	}
	// A host, and no user or password before it.
	return host != "" && !strings.Contains(host, "@") && host[0] != ':'
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
