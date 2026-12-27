package safegit

import "testing"

// A backslash divides a path on Windows only: elsewhere it is part of a
// name, as git takes it. "..", absolute paths, drive letters, NUL and
// .git parts are refused on every system.
func TestSafePathBackslash(t *testing.T) {
	for _, c := range []struct {
		p             string
		unix, windows bool
	}{
		{"a\\b", true, false},
		{"web/a\\b.txt", true, false},
		{"..\\x", true, false},
		{"\\etc\\passwd", true, false},
		{"web/a.txt", true, true},
		{"web/../x", false, false},
		{"..", false, false},
		{"/etc/passwd", false, false},
		{"C:x", false, false},
		{"a\x00b", false, false},
		{".git/config", false, false},
		{"x/.GIT/config", false, false},
		{"", false, false},
	} {
		if got := safePathOn(c.p, false); got != c.unix {
			t.Errorf("unix: safePath(%q) = %v, want %v", c.p, got, c.unix)
		}
		if got := safePathOn(c.p, true); got != c.windows {
			t.Errorf("windows: safePath(%q) = %v, want %v", c.p, got, c.windows)
		}
	}
}
