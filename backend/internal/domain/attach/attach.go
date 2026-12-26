// Package attach holds the rules for showing an agent that runs on another
// machine in this machine's terminal (agentctl attach <id>@<tag>): what a
// viewer may do with which scope, how big the screen and the stream may
// get, and how much a viewer may type. The machine that runs the agent and
// the one that shows it read the stream with the same limits, so neither
// can flood the other.
package attach

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// Mode is what a viewer asked for.
type Mode string

const (
	// View shows the screen and follows the viewer's size. Nothing reaches
	// the agent.
	View Mode = "view"
	// Type also sends what the viewer types to the agent's terminal, and the
	// viewer's size resizes the agent's window, as a tmux client does.
	Type Mode = "type"
)

// ParseMode reads a mode's name; "" is View.
func ParseMode(s string) (Mode, bool) {
	switch Mode(s) {
	case "", View:
		return View, true
	case Type:
		return Type, true
	}
	return "", false
}

// Need is the scope a mode needs. Viewing is reading the agent's screen,
// as GET on its screen is: view. Typing drives the agent the way a prompt,
// an answer or an interrupt does: act. The pane runs the agent itself, not
// a shell, so keys reach nothing an act caller can't already reach; when
// the agent exits, its terminal is gone and so is the stream.
func Need(m Mode) access.Scope {
	if m == Type {
		return access.Act
	}
	return access.View
}

// Limits on a stream. Each side checks what it receives against them and
// ends the stream when the other side goes past one.
const (
	MaxCols = 500 // a screen is at most this wide,
	MaxRows = 200 // and this tall; bigger sizes are cut to these

	// MaxScreenFrame is the most bytes one frame from the agent's machine
	// may carry (a screen with its colours).
	MaxScreenFrame = 512 << 10
	// MaxInputFrame is the most bytes one frame from the viewer may carry
	// (keys, a size, a ping).
	MaxInputFrame = 4 << 10

	// InputRate is how many bytes a second a viewer may type, InputBurst
	// how many at once (a paste).
	InputRate  = 32 << 10
	InputBurst = 64 << 10

	// FrameRate is how many frames a second either side may send,
	// FrameBurst how many at once.
	FrameRate  = 200
	FrameBurst = 400

	// MaxStreamsPerMachine is how many streams one machine may hold open on
	// another at once; MaxStreams how many a machine serves in all.
	MaxStreamsPerMachine = 4
	MaxStreams           = 16
)

// Timing, tunable (tests shorten them).
var (
	// ScreenEvery is how often the agent's machine looks at the screen; a
	// screen goes out only when it changed, so at most this often.
	ScreenEvery = 100 * time.Millisecond
	// PingEvery is how often the agent's machine says it is still there
	// when the screen doesn't change.
	PingEvery = 5 * time.Second
	// DeadAfter: this long without a frame from the agent's machine, the
	// link dropped and the stream ends.
	DeadAfter = 15 * time.Second
)

// ClampSize keeps a size within 1..MaxCols and 1..MaxRows; 0 or less is the
// default 80 by 24.
func ClampSize(cols, rows int) (int, int) {
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	return min(cols, MaxCols), min(rows, MaxRows)
}

// Bucket is a token bucket: Rate tokens a second, at most Burst saved. The
// caller passes the time, so it is the same in a test.
type Bucket struct {
	Rate, Burst float64
	tokens      float64
	last        time.Time
}

// NewBucket is a full bucket.
func NewBucket(rate, burst float64) *Bucket {
	return &Bucket{Rate: rate, Burst: burst, tokens: burst}
}

// Take takes n tokens at now: false when there aren't that many (nothing is
// taken then).
func (b *Bucket) Take(n float64, now time.Time) bool {
	if !b.last.IsZero() {
		b.tokens = min(b.Burst, b.tokens+now.Sub(b.last).Seconds()*b.Rate)
	}
	b.last = now
	if n > b.tokens {
		return false
	}
	b.tokens -= n
	return true
}

// Meter is what one side of a stream allows the other: frames a second,
// and for a viewer, bytes typed a second.
type Meter struct {
	frames, bytes *Bucket
}

// ViewerMeter meters what a viewer sends.
func ViewerMeter() *Meter {
	return &Meter{frames: NewBucket(FrameRate, FrameBurst), bytes: NewBucket(InputRate, InputBurst)}
}

// OwnerMeter meters what the agent's machine sends (screens are bounded by
// MaxScreenFrame each).
func OwnerMeter() *Meter { return &Meter{frames: NewBucket(FrameRate, FrameBurst)} }

// Frame counts one frame at now; typed is how many bytes of keys it carries.
// It says why the stream must end ("" when it may go on).
func (m *Meter) Frame(typed int, now time.Time) string {
	if !m.frames.Take(1, now) {
		return "too many frames"
	}
	if typed > 0 && m.bytes != nil && !m.bytes.Take(float64(typed), now) {
		return "typed too fast"
	}
	return ""
}

// Fit cuts a screen to a viewer's size: at most cols visible characters a
// line, and the bottom rows lines (an agent's input and its latest output
// are at the bottom). Escape sequences (colours, links) don't count as
// visible and are kept, so colours stay right; a line cut short ends its
// colours (SGR reset). Each character counts as one column.
func Fit(lines []string, cols, rows int) []string {
	if len(lines) > rows {
		lines = lines[len(lines)-rows:]
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = cutLine(l, cols)
	}
	return out
}

// cutLine keeps the first cols visible characters of l.
func cutLine(l string, cols int) string {
	n := 0
	for i := 0; i < len(l); {
		if l[i] == 0x1b {
			i += EscLen(l[i:])
			continue
		}
		if n == cols {
			return l[:i] + "\x1b[0m"
		}
		_, size := utf8.DecodeRuneInString(l[i:])
		i += size
		n++
	}
	return l
}

// EscLen is the length of the escape sequence at the start of s (s[0] is
// ESC): CSI (ESC [ … final byte), OSC (ESC ] … BEL or ESC \), or ESC and
// one byte. An unfinished one runs to the end.
func EscLen(s string) int {
	if len(s) < 2 {
		return len(s)
	}
	switch s[1] {
	case '[':
		for i := 2; i < len(s); i++ {
			if s[i] >= 0x40 && s[i] <= 0x7e {
				return i + 1
			}
		}
		return len(s)
	case ']':
		if i := strings.IndexAny(s[2:], "\a\x1b"); i >= 0 {
			end := 2 + i
			if s[end] == 0x1b && end+1 < len(s) {
				return end + 2
			}
			return end + 1
		}
		return len(s)
	}
	return 2
}

// Plain is l without its escape sequences.
func Plain(l string) string {
	var b strings.Builder
	for i := 0; i < len(l); {
		if l[i] == 0x1b {
			i += EscLen(l[i:])
			continue
		}
		b.WriteByte(l[i])
		i++
	}
	return b.String()
}

// MaxWords is the most bytes of words from another machine (why a stream
// ended, a refusal) that are passed on or shown.
const MaxWords = 256

// Clean is words from another machine made safe to print on a terminal:
// no control characters (C0, DEL, C1 U+0080 to U+009F), so no escape
// sequence, and no invalid UTF-8; at most max bytes (0: no limit), cut at a
// whole character.
func Clean(s string, max int) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r == utf8.RuneError && size <= 1 || r < 0x20 || r == 0x7f || r >= 0x80 && r <= 0x9f {
			continue
		}
		if max > 0 && b.Len()+utf8.RuneLen(r) > max {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}
