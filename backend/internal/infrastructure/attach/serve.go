package attach

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/panes"
	rule "github.com/brushknight/agents-deck/backend/internal/domain/attach"
)

// Why a stream ended, as the viewer is told (End) and the audit log says.
const (
	WhyEnded    = "the agent ended"
	WhyDetached = "detached"
	WhyDropped  = "the link dropped"
	WhyClosed   = "the stream was closed"
)

// Stream is one viewer of one agent, on the agent's machine.
type Stream struct {
	Panes  panes.Panes
	Agent  string // this machine's id for it
	Typing bool   // keys and sizes reach the agent
	// Cols and Rows are the viewer's size (Fit); a Size frame changes them.
	Cols, Rows int
	Now        func() time.Time // nil: time.Now
	// Leave is told the stream ended, and whether it resized the window;
	// it says whether to give the window back now (false while another
	// typing viewer still holds it). nil: give it back when resized.
	Leave func(resized bool) bool
}

// Result is how a stream went.
type Result struct {
	Why   string // why it ended, as the viewer was told
	Typed int64  // bytes typed into the agent
	Keys  int64  // frames of keys typed into the agent
}

// Serve runs a stream until it ends: the screen, whenever it changed (at
// most every ScreenEvery), and a ping every PingEvery, go to w, each frame
// flushed; the viewer's frames come from r. A viewer that goes past a limit
// (rule.Meter, MaxInputFrame) ends the stream. It ends too when the agent's
// terminal is gone, when the viewer detaches or its side closes, when
// nothing came from the viewer for DeadAfter (its side pings), and when
// ctx ends (with ctx's cause as the reason, when it has one). The viewer is
// told why, in an End frame, when it can still be told. Keys and sizes
// reach the agent only with Typing. A window this stream resized is given
// back before Serve returns, after any resize under way (see Leave).
func Serve(ctx context.Context, s Stream, r io.Reader, w io.Writer, flush func()) Result {
	now := s.Now
	if now == nil {
		now = time.Now
	}
	cols, rows := rule.ClampSize(s.Cols, s.Rows)
	var typed, keys atomic.Int64
	var heard atomic.Int64 // when the viewer last sent a frame (UnixNano)
	heard.Store(now().UnixNano())
	// pmu: a resize from the viewer and the give-back at the end never run
	// at once, and none runs after the give-back.
	var pmu sync.Mutex
	resized, over := false, false
	defer func() {
		pmu.Lock()
		defer pmu.Unlock()
		over = true
		back := resized
		if s.Leave != nil {
			back = s.Leave(resized)
		}
		if back { // give the window back to tmux's own sizing
			_ = s.Panes.Resize(s.Agent, 0, 0)
		}
	}()
	sizes := make(chan [2]int, 1)
	ended := make(chan string, 1)
	done := make(chan struct{})
	defer close(done)

	go func() { // the viewer's frames
		end := func(why string) {
			select {
			case ended <- why:
			default:
			}
		}
		meter := rule.ViewerMeter()
		for {
			f, err := ReadFrame(r, rule.MaxInputFrame)
			switch {
			case errors.Is(err, io.EOF):
				end(WhyDetached)
				return
			case errors.Is(err, ErrTooBig):
				end("a frame was too big")
				return
			case err != nil:
				end(WhyDropped)
				return
			}
			heard.Store(now().UnixNano())
			n := 0
			if f.Kind == Keys {
				n = len(f.Payload)
			}
			if why := meter.Frame(n, now()); why != "" {
				end(why)
				return
			}
			switch f.Kind {
			case Keys:
				if s.Typing && n > 0 {
					if err := s.Panes.Type(s.Agent, f.Payload); err == nil {
						typed.Add(int64(n))
						keys.Add(1)
					}
				}
			case Size:
				c, rw, err := ReadSize(f)
				if err != nil {
					end("a size was wrong")
					return
				}
				if s.Typing {
					pmu.Lock()
					if !over {
						resized = true // before the call: a resize half done is given back too
						_ = s.Panes.Resize(s.Agent, c, rw)
					}
					pmu.Unlock()
				}
				select {
				case <-sizes: // only the latest counts
				default:
				}
				sizes <- [2]int{c, rw}
			case Detach:
				end(WhyDetached)
				return
			case Ping:
			default:
				end("a frame was of no known kind")
				return
			}
			select {
			case <-done:
				return
			default:
			}
		}
	}()

	result := func(why string) Result {
		_ = WriteFrame(w, EndFrame(why))
		flush()
		return Result{Why: why, Typed: typed.Load(), Keys: keys.Load()}
	}
	tick := time.NewTicker(rule.ScreenEvery)
	defer tick.Stop()
	ping := time.NewTimer(rule.PingEvery)
	defer ping.Stop()
	var last panes.Screen
	force, poll := true, true
	for {
		if poll { // at most once per ScreenEvery, whatever the viewer sends
			poll = false
			if now().Sub(time.Unix(0, heard.Load())) > rule.DeadAfter {
				return result(WhyDropped)
			}
			scr, err := s.Panes.Screen(s.Agent)
			if errors.Is(err, panes.ErrGone) {
				return result(WhyEnded)
			}
			if err == nil && (force || !scr.Equal(last)) {
				last, force = scr, false
				if err := WriteFrame(w, screenFrame(fit(scr, cols, rows))); err != nil {
					return Result{Why: WhyDropped, Typed: typed.Load(), Keys: keys.Load()}
				}
				flush()
				ping.Reset(rule.PingEvery)
			}
		}
		select {
		case <-ctx.Done():
			why := WhyClosed
			if c := context.Cause(ctx); c != nil && !errors.Is(c, context.Canceled) && !errors.Is(c, context.DeadlineExceeded) {
				why = c.Error()
			}
			return result(why)
		case why := <-ended:
			return result(why)
		case sz := <-sizes:
			cols, rows, force = sz[0], sz[1], true // drawn at the next tick
		case <-ping.C:
			if err := WriteFrame(w, Frame{Kind: Ping}); err != nil {
				return Result{Why: WhyDropped, Typed: typed.Load(), Keys: keys.Load()}
			}
			flush()
			ping.Reset(rule.PingEvery)
		case <-tick.C:
			poll = true
		}
	}
}

// fit cuts a screen to the viewer's size, keeping the cursor on the lines
// that are left.
func fit(s panes.Screen, cols, rows int) panes.Screen {
	cut := max(0, len(s.Lines)-rows)
	out := panes.Screen{Lines: rule.Fit(s.Lines, cols, rows), CursorX: min(s.CursorX, cols-1), CursorY: s.CursorY - cut}
	out.Rows, out.Cols = len(out.Lines), min(s.Cols, cols)
	if out.CursorY < 0 {
		out.CursorY = 0
	}
	if out.CursorY >= out.Rows && out.Rows > 0 {
		out.CursorY = out.Rows - 1
	}
	return out
}

// screenFrame is the Screen frame for s; one past MaxScreenFrame goes
// without its colours (a screen of plain text always fits).
func screenFrame(s panes.Screen) Frame {
	f := ScreenFrame(s)
	if len(f.Payload) <= rule.MaxScreenFrame {
		return f
	}
	plain := s
	plain.Lines = make([]string, len(s.Lines))
	for i, l := range s.Lines {
		plain.Lines[i] = rule.Plain(l)
	}
	return ScreenFrame(plain)
}
