package devices

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Audit appends one JSON line per action a device took (answer, interrupt,
// dismiss…) to Path, so you can see who did what.
type Audit struct {
	Path   string
	mu     sync.Mutex
	failed bool // the last line couldn't be written: said once, until one is
}

type AuditEntry struct {
	Time   time.Time `json:"time"`
	Device string    `json:"device"` // device name, "web" or "local"
	Action string    `json:"action"` // e.g. "POST /v1/agents/k3f9a2/answer"
	Status int       `json:"status"` // HTTP-style result code
	Detail string    `json:"detail,omitempty"`
}

func (a *Audit) Log(e AuditEntry) {
	if a == nil || a.Path == "" {
		return
	}
	if e.Time.IsZero() {
		e.Time = time.Now().UTC()
	}
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	f, err := os.OpenFile(a.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, err = f.Write(append(b, '\n'))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	switch {
	case err != nil && !a.failed:
		a.failed = true
		log.Printf("audit log: not written: %v (%s %s)", briefErr(err), e.Device, e.Action)
	case err == nil && a.failed:
		a.failed = false
		log.Printf("audit log: written again")
	}
}

// briefErr is err with a file's base name for its full path: the service
// log names no folders.
func briefErr(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return &fs.PathError{Op: pe.Op, Path: filepath.Base(pe.Path), Err: pe.Err}
	}
	return err
}
