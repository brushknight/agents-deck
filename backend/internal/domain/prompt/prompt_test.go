package prompt

import (
	"strings"
	"testing"
)

func TestNewText(t *testing.T) {
	for _, c := range []struct{ in, want, err string }{
		{"fix the test", "fix the test", ""},
		{"line one\r\nline two\n\n", "line one\nline two", ""},
		{"tabs\tstay  \t", "tabs\tstay", ""},
		{"  ", "", "the prompt is empty"},
		{"", "", "the prompt is empty"},
		{strings.Repeat("a", MaxBytes), strings.Repeat("a", MaxBytes), ""},
		{strings.Repeat("a", MaxBytes+1), "", "the prompt is longer than 4000 bytes"},
		{"bad \xff", "", "the prompt is not valid UTF-8"},
		{"press \x1b[A", "", "the prompt has control characters: only text, newlines and tabs can be typed"},
		{"bell \x07", "", "the prompt has control characters: only text, newlines and tabs can be typed"},
		{"del \x7f", "", "the prompt has control characters: only text, newlines and tabs can be typed"},
		{"c1 \u0085", "", "the prompt has control characters: only text, newlines and tabs can be typed"},
		{"lone cr\r", "", "the prompt has control characters: only text, newlines and tabs can be typed"},
		{"ünïcode ✓", "ünïcode ✓", ""},
		{"  indented", "  indented", ""},                                               // only trailing space goes
		{strings.Repeat("a", 3999) + "  ", "", "the prompt is longer than 4000 bytes"}, // counted before trimming
		{strings.Repeat("a", 4000), strings.Repeat("a", 4000), ""},
	} {
		got, err := NewText(c.in)
		if string(got) != c.want || (err == nil) != (c.err == "") || (err != nil && err.Error() != c.err) {
			t.Errorf("NewText(%q) = %q, %v; want %q, %q", c.in, got, err, c.want, c.err)
		}
	}
}

func TestMaxBytes(t *testing.T) {
	if MaxBytes != 4000 {
		t.Errorf("MaxBytes %d", MaxBytes)
	}
}

func TestSendMode(t *testing.T) {
	for _, m := range []SendMode{Now, Interrupt, Queue, Type} {
		if !m.Valid() {
			t.Errorf("%q not valid", m)
		}
	}
	for _, m := range []SendMode{"", "later", "NOW"} {
		if m.Valid() {
			t.Errorf("%q valid", m)
		}
	}
}
