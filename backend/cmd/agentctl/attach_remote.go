package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"sync"
	"time"

	rule "github.com/brushknight/agents-deck/backend/internal/domain/attach"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	wire "github.com/brushknight/agents-deck/backend/internal/infrastructure/attach"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
)

// detachKey leaves a stream (ctrl-q), as it leaves a local attach.
const detachKey = 0x11

// attachRemote shows an agent of another machine in this terminal: this
// machine's service opens a stream to the agent's machine over the node
// link (POST /local/attach), and this terminal draws its screens. With view
// nothing typed reaches the agent; without it, keys do, when who asks may
// act there; when it may only view, it is shown read only.
func attachRemote(a model.Agent, view bool) error {
	if !stdinIsTerminal() {
		return fmt.Errorf("%s runs on %s: attach from a terminal", listName(a.Title), a.Machine)
	}
	mode := rule.Type
	if view {
		mode = rule.View
	}
	cols, rows := termSize()
	conn, stream, err := openAttach(a.ID, mode, cols, rows)
	var refused *attachRefused
	if errors.As(err, &refused) && refused.code == http.StatusForbidden && mode == rule.Type {
		fmt.Fprintf(os.Stderr, "%s; showing it read only\n", refused.msg)
		mode = rule.View
		conn, stream, err = openAttach(a.ID, mode, cols, rows)
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	restore, err := rawTerminal()
	if err != nil {
		return err
	}
	fmt.Print("\x1b[?1049h") // the terminal's other screen: the user's own comes back after
	sizes, stopSizes := watchSize()
	why, hello := viewStream(stream, conn, os.Stdin, os.Stdout, mode, sizes)
	stopSizes()
	fmt.Print("\x1b[?1049l")
	restore()
	name := listName(a.Title)
	if hello.Title != "" {
		name = listName(hello.Title)
	}
	machine := rule.Clean(a.Machine, rule.MaxWords)
	if why == wire.WhyDetached {
		fmt.Printf("detached from %s on %s\n", name, machine)
		return nil
	}
	fmt.Printf("%s on %s: %s\n", name, machine, why)
	return nil
}

// attachRefused is a stream that didn't open, with the service's status and
// words.
type attachRefused struct {
	code int
	msg  string
}

func (e *attachRefused) Error() string { return e.msg }

// openAttach asks this machine's service for a stream: the unix socket's
// connection, upgraded, and a reader of its frames.
func openAttach(agent string, mode rule.Mode, cols, rows int) (net.Conn, *bufio.Reader, error) {
	conn, err := net.DialTimeout("unix", paths.FindSocket(), 2*time.Second)
	if err != nil {
		return nil, nil, fmt.Errorf("is the service running? %w", err)
	}
	br, err := upgradeAttach(conn, agent, mode, cols, rows)
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	return conn, br, nil
}

// upgradeAttach sends POST /local/attach on conn and reads the answer: 101
// and the stream, or the error.
func upgradeAttach(conn net.Conn, agent string, mode rule.Mode, cols, rows int) (*bufio.Reader, error) {
	v := url.Values{"agent": {agent}, "mode": {string(mode)}, "cols": {strconv.Itoa(cols)}, "rows": {strconv.Itoa(rows)}}
	fmt.Fprintf(conn, "POST /local/attach?%s HTTP/1.1\r\nHost: agentctl\r\nConnection: Upgrade\r\nUpgrade: deck-attach\r\nContent-Length: 0\r\n\r\n", v.Encode())
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusSwitchingProtocols {
		return br, nil
	}
	defer resp.Body.Close()
	var e struct{ Error string }
	_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&e)
	if e.Error == "" {
		e.Error = resp.Status
	}
	return nil, &attachRefused{resp.StatusCode, rule.Clean(e.Error, 0)}
}

// viewStream draws a stream's screens on out and sends what is typed on in
// (with mode Type) and each size from sizes, until the stream ends or the
// detach key is pressed. It gives why it ended and the stream's Hello.
// Typing is sent no faster than the agent's machine takes it: a long paste
// slows down rather than ending the stream.
func viewStream(stream io.Reader, conn io.Writer, in io.Reader, out io.Writer, mode rule.Mode, sizes <-chan [2]int) (string, wire.HelloBody) {
	var hello wire.HelloBody
	f, err := wire.ReadFrame(stream, rule.MaxScreenFrame)
	if err == nil {
		hello, err = wire.ReadHello(f)
	}
	if err != nil {
		return "the stream didn't start", hello
	}
	// Words from the other machine end up on this terminal's main screen
	// too, after the stream: no control characters, so no escape sequence.
	hello.Machine = rule.Clean(hello.Machine, rule.MaxWords)
	hello.Agent = rule.Clean(hello.Agent, rule.MaxWords)
	hello.Title = rule.Clean(hello.Title, 0)
	typing := mode == rule.Type && hello.Typing
	var wmu sync.Mutex
	send := func(f wire.Frame) error {
		wmu.Lock()
		defer wmu.Unlock()
		return wire.WriteFrame(conn, f)
	}
	stop := make(chan struct{})
	defer close(stop)
	go func() { // sizes
		for {
			select {
			case <-stop:
				return
			case sz, ok := <-sizes:
				if !ok {
					return
				}
				if send(wire.SizeFrame(sz[0], sz[1])) != nil {
					return
				}
			}
		}
	}()
	go func() { // keys
		frames := rule.NewBucket(rule.FrameRate/2, rule.FrameBurst/2)
		bytes := rule.NewBucket(rule.InputRate/2, rule.InputBurst/2)
		buf := make([]byte, 1024)
		for {
			n, err := in.Read(buf)
			if err != nil {
				_ = send(wire.Frame{Kind: wire.Detach})
				return
			}
			b := buf[:n]
			for i, c := range b {
				if c == detachKey || (!typing && c == 0x03) {
					if typing && i > 0 {
						_ = send(wire.Frame{Kind: wire.Keys, Payload: append([]byte(nil), b[:i]...)})
					}
					_ = send(wire.Frame{Kind: wire.Detach})
					return
				}
			}
			if !typing {
				continue
			}
			for !frames.Take(1, time.Now()) || !bytes.Take(float64(n), time.Now()) {
				time.Sleep(20 * time.Millisecond)
			}
			if send(wire.Frame{Kind: wire.Keys, Payload: append([]byte(nil), b...)}) != nil {
				return
			}
		}
	}()
	for {
		f, err := wire.ReadFrame(stream, rule.MaxScreenFrame)
		if err != nil {
			return "the link to " + hello.Machine + " dropped", hello
		}
		switch f.Kind {
		case wire.Screen:
			s, err := wire.ReadScreen(f)
			if err == nil {
				_, _ = out.Write(wire.Render(s))
			}
		case wire.End:
			return rule.Clean(string(f.Payload), rule.MaxWords), hello
		}
	}
}
