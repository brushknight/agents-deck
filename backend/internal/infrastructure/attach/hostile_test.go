package attach

import (
	"context"
	"io"
	"sync"
	"time"

	rule "github.com/brushknight/agents-deck/backend/internal/domain/attach"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/panes"
)

// A hostile owner's screen line must not reach the viewer's terminal with
// any escape other than SGR / OSC 8.
func TestSanitizeSmuggling(t *testing.T) {
	cases := map[string]string{
		// OSC 8 prefix, then the OSC is "ended" by ESC ] which EscLen takes as
		// the 2-byte terminator: the whole "\x1b]8;;\x1b]" is kept, and the rest
		// of the line becomes a fresh OSC 52 (clipboard write) for the terminal.
		"osc52 via osc8":    "\x1b]8;;\x1b]52;c;aGFja2Vk\a",
		"title via osc8":    "\x1b]8;;\x1b]0;pwned\a",
		"osc8 unterminated": "\x1b]8;;x\x1b]2;pwned",
		// C1 controls encoded in UTF-8 (U+009B CSI, U+009D OSC, U+009C ST)
		"utf8 C1 CSI": "a\xc2\x9b2Jb",
		"utf8 C1 OSC": "\xc2\x9d52;c;aGk=\xc2\x9c",
		// raw 8-bit C1
		"8bit CSI": "\x9b2J",
	}
	for name, line := range cases {
		out := string(Render(panes.Screen{Lines: []string{line}, Cols: 80, Rows: 1}))
		bad := strings.Contains(out, "\x1b]52") || strings.Contains(out, "\x1b]0;") || strings.Contains(out, "\x1b]2;") ||
			strings.Contains(out, "\xc2\x9b") || strings.Contains(out, "\xc2\x9d") || strings.Contains(out, "\x9b2J")
		if bad {
			t.Errorf("%s: smuggled through: %q", name, out)
		}
		if got := sanitize(line); !safeLine(got) {
			t.Errorf("%s: %q kept as %q", name, line, got)
		}
	}
}

// TestSanitizeKeepsColoursAndLinks: what is allowed passes whole.
func TestSanitizeKeepsColoursAndLinks(t *testing.T) {
	for _, l := range []string{
		"\x1b[1;38;2;10;20;30mbold\x1b[0m",
		"\x1b]8;;https://example.com/a?b=c;d\x1b\\link\x1b]8;;\x1b\\",
		"\x1b]8;id=x;https://example.com\alink\x1b]8;;\a",
		"tab\there, ünïcode and 日本",
	} {
		if got := sanitize(l); got != l {
			t.Errorf("%q became %q", l, got)
		}
	}
	for l, want := range map[string]string{
		"a\x1b[2Jb":               "ab",         // erase screen
		"a\x1b[?1049hb":           "ab",         // other screen
		"a\x1b]8;;x\x1b[31mb":     "a\x1b[31mb", // link cut short: dropped, the colour after it read on its own
		"a\x1b]8;;caf\xc3\xa9\ab": "ab",         // a link that isn't printable ASCII
		"a\x1b]8;x\ab":            "ab",         // no URI part
		"a\x1bPq#0\x1b\\b":        "aq#0b",      // DCS: ESC P dropped, then ESC \ dropped
		"a\xffb\xc3":              "ab",         // invalid UTF-8
		"a\x1b":                   "a",
	} {
		if got := sanitize(l); got != want {
			t.Errorf("%q became %q, want %q", l, got, want)
		}
	}
}

// allowed are the only escape sequences a sanitized line may hold.
var allowed = regexp.MustCompile(`^(\x1b\[[0-9;:]*m|\x1b\]8;[^;\x00-\x1f\x7f]*;[\x20-\x7e]*(\x07|\x1b\\))`)

// safeLine: valid UTF-8, no control characters but tab, and every ESC the
// start of a colour or a link.
func safeLine(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			m := allowed.FindString(s[i:])
			if m == "" {
				return false
			}
			i += len(m)
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		if r < 0x20 && r != '\t' || r == 0x7f || r >= 0x80 && r <= 0x9f {
			return false
		}
		i += n
	}
	return true
}

func FuzzSanitize(f *testing.F) {
	for _, s := range []string{
		"\x1b]8;;\x1b]52;c;aGFja2Vk\a", "\x1b]8;;\x1b]0;pwned\a", "\x1b]8;;x\x1b]2;pwned",
		"a\xc2\x9b2Jb", "\xc2\x9d52;c;aGk=\xc2\x9c", "\x9b2J", "\x1b[31mred\x1b[0m",
		"\x1b]8;;https://example.com\x1b\\x\x1b]8;;\x1b\\", "\x1b[\x1b]8;;\x1b\\", "\x1b]8;\x1b\\",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, l string) {
		if got := sanitize(l); !safeLine(got) {
			t.Errorf("%q kept as %q", l, got)
		}
	})
}

type revPane struct {
	mu      sync.Mutex
	sizes   [][2]int
	slow    time.Duration
	started chan struct{}
}

func (p *revPane) Screen(string) (panes.Screen, error) {
	return panes.Screen{Lines: []string{"x"}, Cols: 80, Rows: 1}, nil
}
func (p *revPane) Type(string, []byte) error { return nil }
func (p *revPane) GiveBack() error           { return nil }
func (p *revPane) Resize(_ string, c, r int) error {
	if c > 0 && p.started != nil {
		close(p.started)
		p.started = nil
		time.Sleep(p.slow) // tmux exec under way
	}
	p.mu.Lock()
	p.sizes = append(p.sizes, [2]int{c, r})
	p.mu.Unlock()
	return nil
}

// The owner never notices a viewer that went silent: no frame from the
// viewer for many DeadAfter and Serve still runs (polling tmux, holding a
// stream slot, the window resized).
func TestServeEndsWithASilentViewer(t *testing.T) {
	old := rule.DeadAfter
	rule.DeadAfter = 20 * time.Millisecond
	defer func() { rule.DeadAfter = old }()
	pr, pw := io.Pipe()
	defer pw.Close()
	done := make(chan Result, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		done <- Serve(ctx, Stream{Panes: &revPane{}, Agent: "k3f9a2", Typing: true}, pr, io.Discard, func() {})
	}()
	select {
	case r := <-done:
		if r.Why != WhyDropped {
			t.Errorf("ended: %+v", r)
		}
	case <-time.After(500 * time.Millisecond):
		t.Errorf("Serve still running after 25x DeadAfter with a silent viewer")
	}
}

// A Size frame whose resize-window is under way when the stream ends: the
// give-back runs first (or not at all), the resize lands after, and the
// window stays at the viewer's size.
func TestServeGivesBackAfterAResizeUnderWay(t *testing.T) {
	p := &revPane{slow: 100 * time.Millisecond, started: make(chan struct{})}
	started := p.started
	pr, pw := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan Result, 1)
	go func() { done <- Serve(ctx, Stream{Panes: p, Agent: "k3f9a2", Typing: true}, pr, io.Discard, func() {}) }()
	go func() { _ = WriteFrame(pw, SizeFrame(40, 10)) }()
	<-started
	cancel() // the link dropped / the machine was narrowed
	<-done
	time.Sleep(200 * time.Millisecond)
	p.mu.Lock()
	defer p.mu.Unlock()
	if n := len(p.sizes); n == 0 || p.sizes[n-1] != [2]int{0, 0} {
		t.Errorf("window not given back: resizes %v", p.sizes)
	}
}

// countPane counts the screens read.
type countPane struct {
	revPane
	mu      sync.Mutex
	screens int
}

func (p *countPane) Screen(a string) (panes.Screen, error) {
	p.mu.Lock()
	p.screens++
	p.mu.Unlock()
	return p.revPane.Screen(a)
}

// A viewer sending sizes as fast as it may doesn't make the owner read
// tmux more than once per ScreenEvery.
func TestServeSizesDontForceScreens(t *testing.T) {
	old := rule.ScreenEvery
	rule.ScreenEvery = 50 * time.Millisecond
	defer func() { rule.ScreenEvery = old }()
	p := &countPane{}
	pr, pw := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan Result, 1)
	go func() { done <- Serve(ctx, Stream{Panes: p, Agent: "k3f9a2", Typing: true}, pr, io.Discard, func() {}) }()
	start := time.Now()
	for i := 0; time.Since(start) < 500*time.Millisecond; i++ {
		if WriteFrame(pw, SizeFrame(40+i%40, 10)) != nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	pw.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	if most := int(time.Since(start)/rule.ScreenEvery) + 2; p.screens > most {
		t.Errorf("%d screens read in %s (at most %d)", p.screens, time.Since(start).Round(time.Millisecond), most)
	}
}
