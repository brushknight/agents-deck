package server

import "github.com/brushknight/agents-deck/backend/internal/domain/prompt"

// MaxPromptBytes is the longest prompt POST /v1/agents/{id}/prompt takes.
const MaxPromptBytes = prompt.MaxBytes

// CleanPrompt checks a prompt's text before it is typed into a terminal
// (prompt.NewText).
func CleanPrompt(text string) (string, error) {
	t, err := prompt.NewText(text)
	return string(t), err
}
