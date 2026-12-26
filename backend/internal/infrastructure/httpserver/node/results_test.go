package node

import (
	"slices"
	"strings"
	"testing"
)

// Another machine's agents' result links: only links a screen may open,
// at most four.
func TestKeptLinks(t *testing.T) {
	in := []string{"javascript:alert(1)", "https://example.com/a", "http://example.com/b", "https://user:pw@example.com/c",
		"https://example.com/\x1b[31m", "https://" + strings.Repeat("x", 600) + ".com", "https://example.com/d", "https://example.com/e",
		"https://example.com/f", "https://example.com/g"}
	want := []string{"https://example.com/a", "https://example.com/d", "https://example.com/e", "https://example.com/f"}
	if got := keptLinks(in); !slices.Equal(got, want) {
		t.Errorf("keptLinks: %q, want %q", got, want)
	}
}
