package devices

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"
)

// Audit appends one JSON line per action a device took (answer, interrupt,
// dismiss…) to Path, so you can see who did what.
//
// The file has a cap: once a line takes it to MaxBytes or past, it is moved
// to Path+".1" (replacing the one there) by Rotate, and the next line starts
// a new file. So the audit log takes at most about twice MaxBytes on disk,
// however much is logged. Without Rotate (some tests) nothing is moved.
type Audit struct {
	Path string
	// MaxBytes is the cap; 0 means DefaultAuditMax.
	MaxBytes int64
	// Rotate moves a file over another (filestore.Rename in the deck).
	Rotate func(from, to string) error
	mu     sync.Mutex
	failed bool // the last line couldn't be written: said once, until one is
	// stuck: the last move aside failed: said once, until one works
	stuck bool
}

// DefaultAuditMax is the audit log's cap when Audit.MaxBytes is 0: about
// 15,000 lines of a few hundred bytes, weeks of a busy deck.
const DefaultAuditMax = 8 << 20

type AuditEntry struct {
	Time   time.Time `json:"time"`
	Device string    `json:"device"` // device name, "web" or "local"
	Action string    `json:"action"` // e.g. "POST /v1/agents/k3f9a2/answer"
	Status int       `json:"status"` // HTTP-style result code
	Detail string    `json:"detail,omitempty"`
}

// MaxAuditField is the most bytes an audit line keeps of its device, action
// or detail. A field can carry what a caller sent (a path, a name, a key),
// and a request line can be about 1 MB, so without it one request could add
// a line that size. A longer field is cut and says so (cutField).
const MaxAuditField = 512

// cutField is s, or its first MaxAuditField bytes (on a whole character)
// followed by " [cut: N bytes]", N the length it had.
func cutField(s string) string {
	if len(s) <= MaxAuditField {
		return s
	}
	n := MaxAuditField
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + " [cut: " + strconv.Itoa(len(s)) + " bytes]"
}

func (a *Audit) Log(e AuditEntry) {
	if a == nil || a.Path == "" {
		return
	}
	e.Device, e.Action, e.Detail = cutField(e.Device), cutField(e.Action), cutField(e.Detail)
	if e.Time.IsZero() {
		e.Time = time.Now().UTC()
	}
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	full := false
	f, err := os.OpenFile(a.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, err = f.Write(append(b, '\n'))
		if fi, serr := f.Stat(); err == nil && serr == nil {
			full = fi.Size() >= a.max()
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if full && a.Rotate != nil {
		switch rerr := a.Rotate(a.Path, a.Path+".1"); {
		case rerr != nil && !a.stuck:
			a.stuck = true
			log.Printf("audit log: full, and not moved aside (tried again at each line, said once): %v", briefErr(rerr))
		case rerr == nil && a.stuck:
			a.stuck = false
			log.Printf("audit log: moved aside again")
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

func (a *Audit) max() int64 {
	if a.MaxBytes > 0 {
		return a.MaxBytes
	}
	return DefaultAuditMax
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
