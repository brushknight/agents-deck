package diagnostics

import "github.com/brushknight/agents-deck/backend/internal/domain/redact"

// Secrets is text with its keys and tokens left out, as the store and the
// watchers leave them out (redact.String): known key shapes, Bearer and
// Basic values, passwords and tokens after their names, URL passwords,
// private key blocks (PEM and PGP) and long random runs.
//
// text may start part way into a file (the end of the log): a private key
// block whose first line was cut off still ends with its END line, so
// everything up to that line is left out too. A block with no END line
// takes the rest of the text with it.
func Secrets(text string) string {
	text = redact.String(text)
	if end := redact.KeyEnd(text); end >= 0 { // its BEGIN is not in text
		text = redact.Mark("private-key") + text[end:]
	}
	return text
}
