package attach

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/panes"
	rule "github.com/brushknight/agents-deck/backend/internal/domain/attach"
)

func TestFramesRoundTrip(t *testing.T) {
	var b bytes.Buffer
	scr := panes.Screen{Lines: []string{"\x1b[1mone\x1b[0m", "two"}, Cols: 80, Rows: 2, CursorX: 3, CursorY: 1}
	for _, f := range []Frame{HelloFrame(HelloBody{Machine: "attic", Agent: "k3f9a2", Typing: true}), ScreenFrame(scr), SizeFrame(100, 30), EndFrame("detached"), {Kind: Ping}} {
		if err := WriteFrame(&b, f); err != nil {
			t.Fatal(err)
		}
	}
	h, err := ReadHello(must(t, &b))
	if err != nil || h.Machine != "attic" || !h.Typing {
		t.Fatalf("hello %+v %v", h, err)
	}
	if s, err := ReadScreen(must(t, &b)); err != nil || !s.Equal(scr) {
		t.Fatalf("screen %+v %v", s, err)
	}
	if c, r, err := ReadSize(must(t, &b)); err != nil || c != 100 || r != 30 {
		t.Fatalf("size %d %d %v", c, r, err)
	}
	if f := must(t, &b); f.Kind != End || string(f.Payload) != "detached" {
		t.Fatalf("end %+v", f)
	}
	if f := must(t, &b); f.Kind != Ping {
		t.Fatalf("ping %+v", f)
	}
	// Too big: refused before the payload is read.
	b.Reset()
	_ = WriteFrame(&b, Frame{Kind: Keys, Payload: make([]byte, 10)})
	if _, err := ReadFrame(&b, 9); !errors.Is(err, ErrTooBig) {
		t.Fatalf("too big: %v", err)
	}
	// A size past the limits is cut to them.
	if c, r, _ := ReadSize(Frame{Kind: Size, Payload: []byte{0xff, 0xff, 0xff, 0xff}}); c != rule.MaxCols || r != rule.MaxRows {
		t.Fatalf("huge size: %d %d", c, r)
	}
}

func must(t *testing.T, r io.Reader) Frame {
	t.Helper()
	f, err := ReadFrame(r, rule.MaxScreenFrame)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestRenderKeepsOnlyColoursAndLinks(t *testing.T) {
	out := string(Render(panes.Screen{Lines: []string{
		"\x1b[31mred\x1b[0m \x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\",
		"\x1b]0;new title\a\x1b[2J\x1b[10;10Hmoved\rback\x07",
	}, CursorX: 4, CursorY: 1}))
	for _, bad := range []string{"new title", "\x1b[2J", "\x1b[10;10H", "\r", "\x07"} {
		// "\r" is only ever between lines, as "\r\n".
		if bad == "\r" {
			if strings.Count(out, "\r") != 1 {
				t.Errorf("a carriage return from the screen got through: %q", out)
			}
			continue
		}
		if strings.Contains(out, bad) {
			t.Errorf("%q got through: %q", bad, out)
		}
	}
	for _, good := range []string{"\x1b[31mred\x1b[0m", "\x1b]8;;https://example.com\x1b\\link", "movedback", "\x1b[2;5H"} {
		if !strings.Contains(out, good) {
			t.Errorf("%q is missing: %q", good, out)
		}
	}
}

// pane is a fake terminal for Serve.
type pane struct {
	mu      sync.Mutex
	lines   []string
	gone    bool
	typed   []byte
	resizes [][2]int
}

func (p *pane) Screen(string) (panes.Screen, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.gone {
		return panes.Screen{}, panes.ErrGone
	}
	return panes.Screen{Lines: append([]string(nil), p.lines...), Cols: 80, Rows: len(p.lines)}, nil
}

func (p *pane) Type(_ string, b []byte) error {
	p.mu.Lock()
	p.typed = append(p.typed, b...)
	p.mu.Unlock()
	return nil
}

func (p *pane) GiveBack() error { return nil }

func (p *pane) Resize(_ string, c, r int) error {
	p.mu.Lock()
	p.resizes = append(p.resizes, [2]int{c, r})
	p.mu.Unlock()
	return nil
}

// serve runs Serve on a pipe pair: the viewer writes to in and reads out.
func serve(t *testing.T, p *pane, typing bool) (in *io.PipeWriter, out *io.PipeReader, done chan Result) {
	t.Helper()
	old := rule.ScreenEvery
	rule.ScreenEvery = 5 * time.Millisecond
	t.Cleanup(func() { rule.ScreenEvery = old })
	ir, iw := io.Pipe()
	or, ow := io.Pipe()
	done = make(chan Result, 1)
	go func() {
		done <- Serve(context.Background(), Stream{Panes: p, Agent: "k3f9a2", Typing: typing}, ir, ow, func() {})
		ow.Close()
	}()
	t.Cleanup(func() { iw.Close(); or.Close() })
	return iw, or, done
}

func untilEnd(t *testing.T, r io.Reader) string {
	t.Helper()
	for {
		f, err := ReadFrame(r, rule.MaxScreenFrame)
		if err != nil {
			t.Fatal(err)
		}
		if f.Kind == End {
			return string(f.Payload)
		}
	}
}

func TestServeViewTypesNothing(t *testing.T) {
	p := &pane{lines: []string{"hi"}}
	in, out, done := serve(t, p, false)
	go func() {
		_ = WriteFrame(in, Frame{Kind: Keys, Payload: []byte("x")})
		_ = WriteFrame(in, SizeFrame(40, 10))
		_ = WriteFrame(in, Frame{Kind: Detach})
	}()
	if why := untilEnd(t, out); why != WhyDetached {
		t.Fatalf("why %q", why)
	}
	if r := <-done; r.Typed != 0 || len(p.typed) != 0 || len(p.resizes) != 0 {
		t.Fatalf("view reached the agent: %+v %q %v", r, p.typed, p.resizes)
	}
}

func TestServeEnds(t *testing.T) {
	p := &pane{lines: []string{"hi"}}
	_, out, _ := serve(t, p, true)
	if f := must(t, out); f.Kind != Screen {
		t.Fatalf("first frame %q", f.Kind)
	}
	p.mu.Lock()
	p.gone = true
	p.mu.Unlock()
	if why := untilEnd(t, out); why != WhyEnded {
		t.Fatalf("gone: %q", why)
	}
	// A frame of no known kind ends it.
	in, out2, _ := serve(t, &pane{lines: []string{"x"}}, true)
	go func() { _ = WriteFrame(in, Frame{Kind: 'Z'}) }()
	if why := untilEnd(t, out2); !strings.Contains(why, "no known kind") {
		t.Fatalf("unknown kind: %q", why)
	}
	// The viewer's side closing is a detach.
	in3, out3, _ := serve(t, &pane{lines: []string{"x"}}, true)
	in3.Close()
	if why := untilEnd(t, out3); why != WhyDetached {
		t.Fatalf("closed: %q", why)
	}
}

func TestServeTypesAndGivesTheWindowBack(t *testing.T) {
	p := &pane{lines: []string{"hi"}}
	in, out, done := serve(t, p, true)
	go func() {
		_ = WriteFrame(in, Frame{Kind: Keys, Payload: []byte("ls\r")})
		_ = WriteFrame(in, SizeFrame(90, 20))
		_ = WriteFrame(in, Frame{Kind: Detach})
	}()
	untilEnd(t, out)
	r := <-done
	if r.Typed != 3 || r.Keys != 1 || string(p.typed) != "ls\r" {
		t.Fatalf("typed %+v %q", r, p.typed)
	}
	if len(p.resizes) != 2 || p.resizes[0] != [2]int{90, 20} || p.resizes[1] != [2]int{0, 0} {
		t.Fatalf("resizes %v", p.resizes)
	}
}

func TestScreenTooBigGoesPlain(t *testing.T) {
	line := strings.Repeat("\x1b[38;5;123mx", rule.MaxCols)
	var lines []string
	for range rule.MaxRows {
		lines = append(lines, line)
	}
	f := screenFrame(panes.Screen{Lines: lines, Cols: rule.MaxCols, Rows: rule.MaxRows})
	if len(f.Payload) > rule.MaxScreenFrame {
		t.Fatalf("%d bytes", len(f.Payload))
	}
	s, _ := ReadScreen(f)
	if s.Lines[0] != strings.Repeat("x", rule.MaxCols) {
		t.Fatalf("not plain: %q", s.Lines[0][:20])
	}
}
