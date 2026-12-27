package main

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/panes"
	rule "github.com/brushknight/agents-deck/backend/internal/domain/attach"
	wire "github.com/brushknight/agents-deck/backend/internal/infrastructure/attach"
)

// owner plays the service's side of a stream: it sends a Hello, a screen,
// then reads the viewer's frames until a detach, and ends.
func owner(t *testing.T, typing bool) (stream io.Reader, conn io.Writer, got chan []wire.Frame) {
	t.Helper()
	sr, sw := io.Pipe()
	cr, cw := io.Pipe()
	got = make(chan []wire.Frame, 1)
	go func() {
		_ = wire.WriteFrame(sw, wire.HelloFrame(wire.HelloBody{Machine: "attic", Agent: "k3f9a2", Title: "shop api", Typing: typing}))
		_ = wire.WriteFrame(sw, wire.ScreenFrame(panes.Screen{Lines: []string{"hello"}, Cols: 80, Rows: 1}))
		var fs []wire.Frame
		for {
			f, err := wire.ReadFrame(cr, rule.MaxInputFrame)
			if err != nil {
				break
			}
			fs = append(fs, f)
			if f.Kind == wire.Detach {
				_ = wire.WriteFrame(sw, wire.EndFrame(wire.WhyDetached))
				break
			}
		}
		got <- fs
	}()
	return sr, cw, got
}

func TestViewStreamTypesUntilCtrlQ(t *testing.T) {
	stream, conn, got := owner(t, true)
	var out bytes.Buffer
	sizes := make(chan [2]int, 1)
	sizes <- [2]int{100, 30}
	in := newSlowReader(t, "ls", "\r\x11ignored")
	why, hello := viewStream(stream, conn, in, &out, rule.Type, sizes)
	if why != wire.WhyDetached || hello.Title != "shop api" {
		t.Fatalf("why %q hello %+v", why, hello)
	}
	if !strings.Contains(out.String(), "hello") {
		t.Fatalf("screen not drawn: %q", out.String())
	}
	var keys string
	sawSize := false
	for _, f := range <-got {
		switch f.Kind {
		case wire.Keys:
			keys += string(f.Payload)
		case wire.Size:
			sawSize = true
		}
	}
	if keys != "ls\r" || !sawSize {
		t.Fatalf("keys %q size %v", keys, sawSize)
	}
}

func TestViewStreamWatchingSendsNoKeys(t *testing.T) {
	stream, conn, got := owner(t, false)
	in := newSlowReader(t, "rm -rf /\r", "\x03")
	why, _ := viewStream(stream, conn, in, io.Discard, rule.Type, nil) // typing asked, the owner said no
	if why != wire.WhyDetached {
		t.Fatalf("why %q", why)
	}
	for _, f := range <-got {
		if f.Kind == wire.Keys {
			t.Fatalf("keys sent while watching: %q", f.Payload)
		}
	}
}

// slowReader gives its parts one read at a time, a little apart. With
// none left it waits as a terminal with nothing more typed does, until the
// test ends (stop), so no reader outlives its test.
type slowReader struct {
	parts []string
	stop  chan struct{}
}

func newSlowReader(t *testing.T, parts ...string) *slowReader {
	r := &slowReader{parts: parts, stop: make(chan struct{})}
	t.Cleanup(func() { close(r.stop) })
	return r
}

func (r *slowReader) Read(p []byte) (int, error) {
	if len(r.parts) == 0 {
		<-r.stop
		return 0, io.EOF
	}
	time.Sleep(10 * time.Millisecond)
	n := copy(p, r.parts[0])
	r.parts = r.parts[1:]
	return n, nil
}

func TestUpgradeAttachRefused(t *testing.T) {
	c, s := net.Pipe()
	go func() {
		buf := make([]byte, 4096)
		_, _ = s.Read(buf)
		body := `{"error":"local@studio may view on attic, and typing needs act"}`
		_, _ = io.WriteString(s, "HTTP/1.1 403 Forbidden\r\nContent-Type: application/json\r\nContent-Length: "+strconv.Itoa(len(body))+"\r\n\r\n"+body)
	}()
	_, err := upgradeAttach(c, "k3f9a2@a", rule.Type, 80, 24)
	r, ok := err.(*attachRefused)
	if !ok || r.code != http.StatusForbidden || !strings.Contains(r.msg, "typing needs act") {
		t.Fatalf("%v", err)
	}
}
