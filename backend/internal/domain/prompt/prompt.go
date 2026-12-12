// Package prompt is the text a caller sends an agent, and how it goes in.
package prompt

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// MaxBytes is the longest prompt the deck takes.
const MaxBytes = 4000

// Text is a prompt that is safe to type into a terminal. NewText makes one.
type Text string

// NewText checks a prompt's text before it is typed into a terminal: not
// empty, at most MaxBytes of UTF-8, and no control characters but newlines
// and tabs (an escape sequence could press keys of its own). CRLF becomes LF,
// and trailing spaces and newlines go.
func NewText(text string) (Text, error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if strings.TrimSpace(text) == "" {
		return "", errors.New("the prompt is empty")
	}
	if len(text) > MaxBytes {
		return "", errors.New("the prompt is longer than 4000 bytes")
	}
	if !utf8.ValidString(text) {
		return "", errors.New("the prompt is not valid UTF-8")
	}
	for _, c := range text {
		if c == '\n' || c == '\t' {
			continue
		}
		if c < 0x20 || c == 0x7f || (c >= 0x80 && c < 0xa0) {
			return "", errors.New("the prompt has control characters: only text, newlines and tabs can be typed")
		}
	}
	return Text(strings.TrimRight(text, " \t\n")), nil
}

// SendMode is how a prompt goes in.
type SendMode string

const (
	// Now: only into an agent that is idle.
	Now SendMode = "now"
	// Interrupt: a working agent is stopped first, an open question dismissed.
	Interrupt SendMode = "interrupt"
	// Queue: the deck holds it until the agent's turn ends.
	Queue SendMode = "queue"
	// Type: typed in while the agent works, so the tool's own queue takes it.
	// An open question still refuses it: the text would answer the question.
	Type SendMode = "type"
)

// Valid says whether m is one of the four modes.
func (m SendMode) Valid() bool {
	switch m {
	case Now, Interrupt, Queue, Type:
		return true
	}
	return false
}
