package terminal

import "testing"

func TestBracketed(t *testing.T) {
	for in, want := range map[string]string{
		"fix the tests":              "fix the tests",
		"":                           "",
		"fix the tests\nthen commit": "\x1b[200~fix the tests\nthen commit\x1b[201~",
	} {
		if got := Bracketed(in); got != want {
			t.Errorf("Bracketed(%q) = %q, want %q", in, got, want)
		}
	}
}
