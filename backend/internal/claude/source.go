package claude

import "github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"

// Source reports Claude sessions through the sessions port: what each
// agent's transcript gained (ReadTail), folded in under the store's lock
// (ApplyTail).
type Source struct{}

var _ sessions.Source = Source{}

// Read is ReadTail from tail's offset.
func (Source) Read(transcript string, tail sessions.TranscriptTail) sessions.Report {
	return ReadTail(transcript, tail.Offset)
}

// Apply is ApplyTail.
func (r TailRead) Apply(e *sessions.Entry) bool { return ApplyTail(e, r) }
