package memory

import (
	"encoding/json"
	"strings"
	"sync"
)

// Transcripts keeps the demo deck's stand-in transcripts in memory: a line
// of JSON per entry, by name. A demo agent's conversation carries over a
// restart here, and never reaches a file. Safe for concurrent use; the zero
// value is ready.
type Transcripts struct {
	mu    sync.Mutex
	lines map[string][]string
}

// Has says whether the transcript called name has any line.
func (t *Transcripts) Has(name string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.lines[name]) > 0
}

// Append adds v, as one line of JSON, to the transcript called name.
func (t *Transcripts) Append(name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.lines == nil {
		t.lines = map[string][]string{}
	}
	t.lines[name] = append(t.lines[name], string(b))
	return nil
}

// Read is the transcript called name, a line each, as a file would hold it
// ("" when there is none).
func (t *Transcripts) Read(name string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.lines[name]) == 0 {
		return ""
	}
	return strings.Join(t.lines[name], "\n") + "\n"
}
