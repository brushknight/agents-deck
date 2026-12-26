// Package attach is the stream that shows an agent of another machine in
// this machine's terminal (agentctl attach <id>@<tag>): its frames, the
// loop on the agent's machine that sends the screen and takes keys
// (Serve), and how a terminal draws a screen (Render).
//
// The stream is the same on both legs: between the two machines it is the
// body of POST /node/v1/attach and its answer, one HTTP/2 stream on the
// node link (TLS 1.3, node certificates, the CA pinned); between agentctl
// and its own service it is the unix socket, upgraded (POST /local/attach).
// The service in the middle reads every frame and checks it against the
// limits (domain/attach) before passing it on.
//
// A frame is one type byte, the payload's length (4 bytes, big-endian) and
// the payload.
package attach

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/panes"
	rule "github.com/brushknight/agents-deck/backend/internal/domain/attach"
)

// Kind is a frame's type.
type Kind byte

const (
	// From the agent's machine.
	Hello  Kind = 'H' // JSON HelloBody, first
	Screen Kind = 'S' // a whole screen (ScreenBody)
	End    Kind = 'E' // the stream ends; the payload says why
	// From the viewer.
	Keys   Kind = 'K' // bytes typed
	Size   Kind = 'R' // the viewer's size: cols, rows (2 bytes each)
	Detach Kind = 'Q' // the viewer leaves
	// Either way.
	Ping Kind = 'P' // still here
)

// Frame is one frame.
type Frame struct {
	Kind    Kind
	Payload []byte
}

// ErrTooBig: a frame longer than the reader allows. Its payload isn't read.
var ErrTooBig = errors.New("frame too big")

// HelloBody is the first frame from the agent's machine.
type HelloBody struct {
	Machine string `json:"machine"`
	Agent   string `json:"agent"`
	Title   string `json:"title,omitempty"`
	Typing  bool   `json:"typing"` // keys reach the agent
}

// WriteFrame writes one frame.
func WriteFrame(w io.Writer, f Frame) error {
	b := make([]byte, 5+len(f.Payload))
	b[0] = byte(f.Kind)
	binary.BigEndian.PutUint32(b[1:5], uint32(len(f.Payload)))
	copy(b[5:], f.Payload)
	_, err := w.Write(b)
	return err
}

// ReadFrame reads one frame of at most max bytes of payload.
func ReadFrame(r io.Reader, max int) (Frame, error) {
	var h [5]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return Frame{}, err
	}
	n := binary.BigEndian.Uint32(h[1:5])
	if int64(n) > int64(max) {
		return Frame{Kind: Kind(h[0])}, ErrTooBig
	}
	p := make([]byte, n)
	if _, err := io.ReadFull(r, p); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return Frame{}, err
	}
	return Frame{Kind: Kind(h[0]), Payload: p}, nil
}

// EndFrame is an End frame saying why.
func EndFrame(why string) Frame { return Frame{Kind: End, Payload: []byte(why)} }

// HelloFrame is a Hello frame.
func HelloFrame(h HelloBody) Frame {
	b, _ := json.Marshal(h)
	return Frame{Kind: Hello, Payload: b}
}

// ReadHello reads a Hello frame's body.
func ReadHello(f Frame) (HelloBody, error) {
	var h HelloBody
	if f.Kind != Hello {
		return h, fmt.Errorf("expected hello, got %q", f.Kind)
	}
	return h, json.Unmarshal(f.Payload, &h)
}

// SizeFrame is a Size frame.
func SizeFrame(cols, rows int) Frame {
	cols, rows = rule.ClampSize(cols, rows)
	p := make([]byte, 4)
	binary.BigEndian.PutUint16(p[0:2], uint16(cols))
	binary.BigEndian.PutUint16(p[2:4], uint16(rows))
	return Frame{Kind: Size, Payload: p}
}

// ReadSize reads a Size frame's cols and rows, kept within the limits.
func ReadSize(f Frame) (cols, rows int, err error) {
	if f.Kind != Size || len(f.Payload) != 4 {
		return 0, 0, errors.New("bad size frame")
	}
	cols, rows = rule.ClampSize(int(binary.BigEndian.Uint16(f.Payload[0:2])), int(binary.BigEndian.Uint16(f.Payload[2:4])))
	return cols, rows, nil
}

// ScreenFrame is a Screen frame: cols, rows, cursor x and y (2 bytes each),
// then the lines, joined by "\n".
func ScreenFrame(s panes.Screen) Frame {
	text := strings.Join(s.Lines, "\n")
	p := make([]byte, 8+len(text))
	for i, v := range []int{s.Cols, s.Rows, s.CursorX, s.CursorY} {
		binary.BigEndian.PutUint16(p[2*i:], uint16(max(0, min(v, 0xffff))))
	}
	copy(p[8:], text)
	return Frame{Kind: Screen, Payload: p}
}

// ReadScreen reads a Screen frame.
func ReadScreen(f Frame) (panes.Screen, error) {
	if f.Kind != Screen || len(f.Payload) < 8 {
		return panes.Screen{}, errors.New("bad screen frame")
	}
	u := func(i int) int { return int(binary.BigEndian.Uint16(f.Payload[2*i:])) }
	s := panes.Screen{Cols: u(0), Rows: u(1), CursorX: u(2), CursorY: u(3)}
	if len(f.Payload) > 8 {
		s.Lines = strings.Split(string(f.Payload[8:]), "\n")
	}
	return s, nil
}
