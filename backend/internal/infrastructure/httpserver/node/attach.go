package node

// Attach: agentctl attach <id>@<tag> shows an agent of another machine in
// this machine's terminal. The machine that runs the agent streams its
// tmux pane over the node link, as one HTTP/2 stream on the connection the
// link already keeps (TLS 1.3, node certificates both ways, the CA
// pinned): no other port, no SSH. POST /node/v1/attach opens it; the
// request's body carries the viewer's frames (keys, sizes, detach) and the
// answer's body the screens (internal/infrastructure/attach).
//
// The owner checks the stream as it checks a forwarded call: the scope of
// who asked, never more than the machine itself holds here; view to watch,
// act to type (domain/attach.Need). Every stream is in its audit log, when
// it opens and when it ends (with how much was typed), and so is a refusal.
// It serves only its own agents: a stream request never goes on to a third
// machine.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/panes"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	rule "github.com/brushknight/agents-deck/backend/internal/domain/attach"
	machinerule "github.com/brushknight/agents-deck/backend/internal/domain/machine"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/attach"
)

// attachState is the Manager's part for streams.
type attachState struct {
	// Panes are this machine's agents' terminals (tmux.Panes); nil: this
	// machine streams none.
	Panes panes.Panes

	amu     sync.Mutex
	streams map[string]int // open streams by the machine that holds them
	nOpen   int
}

// takeStream counts a new stream for machine, within the limits.
func (m *Manager) takeStream(machine string) bool {
	m.amu.Lock()
	defer m.amu.Unlock()
	if m.streams == nil {
		m.streams = map[string]int{}
	}
	if m.nOpen >= rule.MaxStreams || m.streams[machine] >= rule.MaxStreamsPerMachine {
		return false
	}
	m.streams[machine]++
	m.nOpen++
	return true
}

func (m *Manager) dropStream(machine string) {
	m.amu.Lock()
	defer m.amu.Unlock()
	m.streams[machine]--
	m.nOpen--
	if m.streams[machine] <= 0 {
		delete(m.streams, machine)
	}
}

// Streams is how many streams this machine serves now.
func (m *Manager) Streams() int {
	m.amu.Lock()
	defer m.amu.Unlock()
	return m.nOpen
}

// ServeAttach: POST /node/v1/attach from a node, on HTTP/2:
// ?agent=<its id here>&mode=view|type&cols=&rows=&by=<who asked>&scope=<their scope>.
// 200 and the stream; else an error before it starts: 400 (not one of this
// machine's own agents, or a bad mode or scope), 403 (the scope doesn't
// cover the mode), 404 (no such agent), 409 (not running here, or in
// another app), 429 (too many streams), 501 (no terminals here), 505 (not
// HTTP/2).
func (m *Manager) ServeAttach(w http.ResponseWriter, r *http.Request, from devices.Device) {
	q := r.URL.Query()
	agent, by, asked := q.Get("agent"), q.Get("by"), q.Get("scope")
	action := "attach " + agent
	refuse := func(code int, detail, msg string) {
		m.audit(from.Name, action, code, "from "+from.Name+", asked by "+by+": "+detail)
		writeErr(w, code, msg)
	}
	if m.Devices != nil { // as for a call: looked up again by its certificate
		d, ok := m.Devices.ByCertSerial(from.CertSerial)
		if !ok || d.Kind != devices.Node || d.Name != from.Name {
			refuse(http.StatusForbidden, "refused: not a machine of this workspace", m.Name+" no longer has "+from.Name+" in its workspace")
			return
		}
		from = d
	}
	if strings.Contains(agent, "@") {
		refuse(http.StatusBadRequest, "refused: never goes on to a third machine", "a stream from another machine shows only this machine's own agents: it never goes on to a third machine")
		return
	}
	if !model.ValidID(agent) {
		refuse(http.StatusBadRequest, "not run: no such agent id", "agent must be one of "+m.Name+"'s agent ids")
		return
	}
	mode, ok := rule.ParseMode(q.Get("mode"))
	if !ok {
		refuse(http.StatusBadRequest, "not run: no such mode", "mode must be view or type")
		return
	}
	scope, ok := machinerule.Scope(asked, from.Scope)
	if !ok {
		refuse(http.StatusBadRequest, "not run: no such scope", "bad scope")
		return
	}
	if need := rule.Need(mode); !scope.Allows(need) {
		msg := fmt.Sprintf("%s may %s on %s, and %s needs %s", by, scopeWord(scope), m.Name, verb(mode), need)
		if mode == rule.Type && scope.Allows(rule.Need(rule.View)) {
			msg += ": watch it with agentctl attach --view"
		}
		refuse(http.StatusForbidden, "refused: "+string(scope)+", needs "+string(need), msg)
		return
	}
	if r.ProtoMajor != 2 {
		refuse(http.StatusHTTPVersionNotSupported, "not run: not HTTP/2", "attach needs HTTP/2")
		return
	}
	if m.Panes == nil {
		refuse(http.StatusNotImplemented, "not run: no terminals here", m.Name+" streams no terminals")
		return
	}
	a, ok := m.localAgent(agent)
	switch {
	case !ok:
		refuse(http.StatusNotFound, "not run: no such agent", "no agent "+agent+" on "+m.Name)
		return
	case a.External || a.App != "":
		refuse(http.StatusConflict, "not run: another app runs it", "an app runs "+agent+" on "+m.Name+": open it there")
		return
	case a.Lost || a.Status == model.Exited:
		refuse(http.StatusConflict, "not run: not running", agent+" isn't running on "+m.Name+": resume it first")
		return
	}
	if _, err := m.Panes.Screen(agent); errors.Is(err, panes.ErrGone) {
		// Watched, not started by the deck (a session added by hand): no
		// terminal of the deck's own to show.
		refuse(http.StatusConflict, "not run: no terminal of the deck's", agent+" runs in a terminal of its own on "+m.Name+", not the deck's: open it there")
		return
	}
	if !m.takeStream(from.Name) {
		refuse(http.StatusTooManyRequests, "refused: too many streams", m.Name+" already streams as many terminals as it serves at once: close one first")
		return
	}
	defer m.dropStream(from.Name)

	typing := mode == rule.Type
	cols, _ := strconv.Atoi(q.Get("cols"))
	rows, _ := strconv.Atoi(q.Get("rows"))
	m.audit(from.Name, action, http.StatusOK, "from "+from.Name+", asked by "+by+": "+verb(mode)+" started")
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.WriteHeader(http.StatusOK)
	flush := func() { _ = rc.Flush() }
	if err := attach.WriteFrame(w, attach.HelloFrame(attach.HelloBody{Machine: m.Name, Agent: agent, Title: a.Title, Typing: typing})); err != nil {
		return
	}
	flush()
	start := m.clock()
	res := attach.Serve(r.Context(), attach.Stream{Panes: m.Panes, Agent: agent, Typing: typing, Cols: cols, Rows: rows}, r.Body, w, flush)
	detail := fmt.Sprintf("from %s, asked by %s: %s ended after %s: %s", from.Name, by, verb(mode), m.clock().Sub(start).Round(time.Second), res.Why)
	if typing {
		detail += fmt.Sprintf("; typed %d bytes in %d frames", res.Typed, res.Keys)
	}
	m.audit(from.Name, action, http.StatusOK, detail)
}

func verb(m rule.Mode) string {
	if m == rule.Type {
		return "typing"
	}
	return "viewing"
}

func scopeWord(s access.Scope) string {
	if s == "" {
		return "do nothing"
	}
	return string(s)
}

// localAgent is one of this machine's own agents.
func (m *Manager) localAgent(id string) (model.Agent, bool) {
	if m.LocalAgents == nil {
		return model.Agent{}, false
	}
	for _, a := range m.LocalAgents() {
		if a.ID == id {
			return a, true
		}
	}
	return model.Agent{}, false
}

// ---- the viewer's machine --------------------------------------------------------------------

// AttachTo is a stream this machine asks for: an agent of another machine
// (its <id>@<tag> here), the mode, the viewer's size and who asks.
type AttachTo struct {
	Agent      string
	Mode       rule.Mode
	Cols, Rows int
	By         access.Caller
}

// AttachError is a stream that didn't open: the status to answer with and
// what to say.
type AttachError struct {
	Code int
	Msg  string
}

func (e *AttachError) Error() string { return e.Msg }

// AttachOpenWait is how long the other machine has to answer a stream
// request (headers and its Hello).
var AttachOpenWait = 15 * time.Second

// AttachStream is an open stream to another machine's agent.
type AttachStream struct {
	Machine string
	Hello   attach.HelloBody

	body   io.ReadCloser
	br     *bufio.Reader
	pw     *io.PipeWriter
	cancel context.CancelFunc
	once   sync.Once
}

// Attach opens a stream to another machine's agent, on the connection the
// link keeps to that machine (HTTP/2). The other machine checks it with
// to.By's scope. A machine out of reach is refused at once (503): a stream
// never waits.
func (m *Manager) Attach(ctx context.Context, to AttachTo) (*AttachStream, error) {
	machine, localID, ok := m.RemoteOwner(to.Agent)
	if !ok {
		return nil, &AttachError{http.StatusNotFound, "no machine of this workspace has the tag in " + to.Agent}
	}
	if !m.reachable(machine) {
		return nil, &AttachError{http.StatusServiceUnavailable, machine + " is " + AwayWord + ": try again when it is back"}
	}
	c, x, err := m.linkClient(machine)
	if err != nil {
		return nil, &AttachError{http.StatusServiceUnavailable, err.Error()}
	}
	cols, rows := rule.ClampSize(to.Cols, to.Rows)
	v := url.Values{"agent": {localID}, "mode": {string(to.Mode)}, "cols": {strconv.Itoa(cols)}, "rows": {strconv.Itoa(rows)},
		"by": {to.By.String() + "@" + m.Name}, "scope": {string(to.By.Scope)}}
	sctx, cancel := context.WithCancel(ctx)
	pr, pw := io.Pipe()
	req, _ := http.NewRequestWithContext(sctx, http.MethodPost, "https://"+x.Address+"/node/v1/attach?"+v.Encode(), pr)
	req.Header.Set("Content-Type", "application/octet-stream")
	opened := time.AfterFunc(AttachOpenWait, func() { // the body's end resets the stream, wherever it waits
		pw.CloseWithError(errors.New(machine + " didn't start the stream in time"))
		cancel()
	})
	fail := func(e error) (*AttachStream, error) {
		opened.Stop()
		pw.Close()
		cancel()
		return nil, e
	}
	resp, err := c.Do(req)
	if err != nil {
		return fail(&AttachError{http.StatusBadGateway, machine + " didn't answer: " + briefErr(err).Error()})
	}
	if resp.StatusCode != http.StatusOK {
		var e struct{ Error string }
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&e)
		resp.Body.Close()
		if e.Error == "" {
			e.Error = machine + " answered " + resp.Status
		}
		return fail(&AttachError{resp.StatusCode, e.Error})
	}
	s := &AttachStream{Machine: machine, body: resp.Body, br: bufio.NewReader(resp.Body), pw: pw, cancel: cancel}
	f, err := attach.ReadFrame(s.br, rule.MaxInputFrame)
	if err == nil {
		s.Hello, err = attach.ReadHello(f)
	}
	if err != nil {
		resp.Body.Close()
		return fail(&AttachError{http.StatusBadGateway, machine + " didn't start the stream"})
	}
	opened.Stop()
	return s, nil
}

// Close ends the stream: the other machine sees the viewer leave.
func (s *AttachStream) Close() { s.stop(nil) }

// stop ends the stream once. With an error, the request's body ends with
// it, so the HTTP/2 stream is reset at once, even while the transport waits
// to read more of the body (cancelling the context alone doesn't reach a
// read under way); without, the other machine sees the body end, as a
// viewer that left.
func (s *AttachStream) stop(err error) {
	s.once.Do(func() {
		if err != nil {
			s.pw.CloseWithError(err)
		} else {
			s.pw.Close()
		}
		s.cancel()
		s.body.Close()
	})
}

// Relay passes frames between a viewer (agentctl, on the unix socket) and
// the other machine until the stream ends, and gives why it ended. The
// viewer gets the Hello first. Each side's frames are checked against the
// limits before they go on (a frame too big, too many frames, typing too
// fast): past one, the stream ends. The other machine sends at least a ping
// every PingEvery; nothing from it for DeadAfter is a dropped link. The
// viewer always gets an End frame saying why, unless it left.
func (s *AttachStream) Relay(ctx context.Context, in io.Reader, out io.Writer, flush func()) string {
	defer s.Close()
	done := make(chan struct{})
	defer close(done)
	var mu sync.Mutex
	why := ""
	end := func(w string) {
		mu.Lock()
		if why == "" {
			why = w
		}
		mu.Unlock()
		s.stop(errors.New(w))
	}
	reason := func() string {
		mu.Lock()
		defer mu.Unlock()
		return why
	}
	if attach.WriteFrame(out, attach.HelloFrame(s.Hello)) != nil {
		return attach.WhyDetached
	}
	flush()

	go func() { // viewer → owner
		meter := rule.ViewerMeter()
		for {
			f, err := attach.ReadFrame(in, rule.MaxInputFrame)
			if errors.Is(err, attach.ErrTooBig) {
				end("a frame was too big")
				return
			}
			if err != nil {
				s.pw.Close() // the viewer left: the owner sees it end
				return
			}
			n := 0
			if f.Kind == attach.Keys {
				n = len(f.Payload)
			}
			if w := meter.Frame(n, time.Now()); w != "" {
				end(w)
				return
			}
			if attach.WriteFrame(s.pw, f) != nil {
				return
			}
			if f.Kind == attach.Detach {
				s.pw.Close()
				return
			}
		}
	}()

	frames := make(chan attach.Frame)
	failed := make(chan error, 1)
	go func() { // owner → here
		for {
			f, err := attach.ReadFrame(s.br, rule.MaxScreenFrame)
			if err != nil {
				failed <- err
				return
			}
			select {
			case frames <- f:
			case <-done:
				return
			}
		}
	}()
	idle := time.NewTimer(rule.DeadAfter)
	defer idle.Stop()
	meter := rule.OwnerMeter()
	tell := func(w string) string {
		_ = attach.WriteFrame(out, attach.EndFrame(w))
		flush()
		return w
	}
	for {
		select {
		case f := <-frames:
			idle.Reset(rule.DeadAfter)
			if w := meter.Frame(0, time.Now()); w != "" {
				return tell(s.Machine + " sent " + w)
			}
			if f.Kind == attach.Hello || f.Kind == attach.Keys || f.Kind == attach.Size || f.Kind == attach.Detach {
				return tell(s.Machine + " sent a frame of the wrong kind")
			}
			if attach.WriteFrame(out, f) != nil {
				end(attach.WhyDetached)
				return reason()
			}
			flush()
			if f.Kind == attach.End {
				return string(f.Payload)
			}
		case err := <-failed:
			if w := reason(); w != "" {
				return tell(w)
			}
			if errors.Is(err, attach.ErrTooBig) {
				return tell(s.Machine + " sent a frame too big")
			}
			return tell("the link to " + s.Machine + " dropped")
		case <-idle.C:
			end(s.Machine + " stopped answering: the link dropped")
			return tell(reason())
		case <-ctx.Done():
			end(attach.WhyClosed)
			return tell(reason())
		}
	}
}
