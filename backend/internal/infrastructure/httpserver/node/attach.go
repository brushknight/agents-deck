package node

// Attach: agentctl attach <id>@<tag> shows an agent of another machine in
// this machine's terminal. The machine that runs the agent streams its
// tmux pane over the node link, as one HTTP/2 stream on a connection kept
// for streams (linkStreams: TLS 1.3, node certificates both ways, the CA
// pinned, pings), next to the link's own on HTTP/1.1: no other port, no
// SSH. POST /node/v1/attach opens it; the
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
	windows map[string]*window // agents typed into now, by id
	cuts    map[string]map[int]func(error)
	nCut    int
	busy    map[string]busyNote // the 429s not yet in the audit log, by machine
}

// window is an agent's window while typing viewers hold it: how many, and
// whether one of them resized it.
type window struct {
	n       int
	resized bool
}

// busyNote: refusals for too many streams go in the audit log at most
// once per BusyAuditEvery for each machine, with how many were left out.
type busyNote struct {
	at      time.Time
	skipped int
}

// BusyAuditEvery is how often a machine's refusals for too many streams
// are written to the audit log, at most.
var BusyAuditEvery = time.Minute

// AttachCheckEvery is how often an open stream is checked against the
// workspace: the other machine still in it, still reachable, its scope
// still enough for the stream.
var AttachCheckEvery = 500 * time.Millisecond

// holdWindow counts a typing viewer of agent.
func (m *Manager) holdWindow(agent string) {
	m.amu.Lock()
	defer m.amu.Unlock()
	if m.windows == nil {
		m.windows = map[string]*window{}
	}
	w := m.windows[agent]
	if w == nil {
		w = &window{}
		m.windows[agent] = w
	}
	w.n++
}

// leaveWindow: a typing viewer of agent left; whether the window goes back
// to tmux's sizing now (the last one left, and one of them resized it).
func (m *Manager) leaveWindow(agent string, resized bool) bool {
	m.amu.Lock()
	defer m.amu.Unlock()
	w := m.windows[agent]
	if w == nil {
		return resized
	}
	w.resized = w.resized || resized
	w.n--
	if w.n > 0 {
		return false
	}
	delete(m.windows, agent)
	return w.resized
}

// onCut has cut called when the streams with machine are cut (it left the
// workspace); the func returned stops that.
func (m *Manager) onCut(machine string, cut func(error)) (stop func()) {
	m.amu.Lock()
	defer m.amu.Unlock()
	if m.cuts == nil {
		m.cuts = map[string]map[int]func(error){}
	}
	if m.cuts[machine] == nil {
		m.cuts[machine] = map[int]func(error){}
	}
	m.nCut++
	id := m.nCut
	m.cuts[machine][id] = cut
	return func() {
		m.amu.Lock()
		defer m.amu.Unlock()
		delete(m.cuts[machine], id)
		if len(m.cuts[machine]) == 0 {
			delete(m.cuts, machine)
		}
	}
}

// Attached is how many streams run here now, both ways: served to other
// machines and relayed from them.
func (m *Manager) Attached() int {
	m.amu.Lock()
	defer m.amu.Unlock()
	n := 0
	for _, c := range m.cuts {
		n += len(c)
	}
	return n
}

// cutStreams ends every stream with machine, both ways, saying why.
func (m *Manager) cutStreams(machine, why string) {
	m.amu.Lock()
	var fns []func(error)
	for _, f := range m.cuts[machine] {
		fns = append(fns, f)
	}
	m.amu.Unlock()
	for _, f := range fns {
		f(errors.New(why))
	}
}

// busyAudit says whether this 429 for machine goes in the audit log, and
// how many before it were left out.
func (m *Manager) busyAudit(machine string) (write bool, skipped int) {
	m.amu.Lock()
	defer m.amu.Unlock()
	if m.busy == nil {
		m.busy = map[string]busyNote{}
	}
	n := m.busy[machine]
	now := m.clock()
	if !n.at.IsZero() && now.Sub(n.at) < BusyAuditEvery {
		n.skipped++
		m.busy[machine] = n
		return false, 0
	}
	m.busy[machine] = busyNote{at: now}
	return true, n.skipped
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
	if !m.takeStream(from.Name) { // before tmux is asked anything
		msg := m.Name + " already streams as many terminals as it serves at once: close one first"
		if write, skipped := m.busyAudit(from.Name); write {
			detail := "refused: too many streams"
			if skipped > 0 {
				detail += fmt.Sprintf(" (and %d more refused since the last such line)", skipped)
			}
			refuse(http.StatusTooManyRequests, detail, msg)
		} else {
			writeErr(w, http.StatusTooManyRequests, msg)
		}
		return
	}
	defer m.dropStream(from.Name)
	if _, err := m.Panes.Screen(agent); errors.Is(err, panes.ErrGone) {
		// Watched, not started by the deck (a session added by hand): no
		// terminal of the deck's own to show.
		refuse(http.StatusConflict, "not run: no terminal of the deck's", agent+" runs in a terminal of its own on "+m.Name+", not the deck's: open it there")
		return
	}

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
	ctx, cut := context.WithCancelCause(r.Context())
	defer cut(nil)
	defer m.onCut(from.Name, cut)()
	go m.guardStream(ctx, cut, from, asked, rule.Need(mode))
	st := attach.Stream{Panes: m.Panes, Agent: agent, Typing: typing, Cols: cols, Rows: rows}
	if typing {
		m.holdWindow(agent)
		st.Leave = func(resized bool) bool { return m.leaveWindow(agent, resized) }
	}
	res := attach.Serve(ctx, st, r.Body, w, flush)
	detail := fmt.Sprintf("from %s, asked by %s: %s ended after %s: %s", from.Name, by, verb(mode), m.clock().Sub(start).Round(time.Second), res.Why)
	if typing {
		detail += fmt.Sprintf("; typed %d bytes in %d frames", res.Typed, res.Keys)
	}
	m.audit(from.Name, action, http.StatusOK, detail)
}

// guardStream cuts a stream from machine from, every AttachCheckEvery,
// once from is no longer in the workspace, its scope here no longer covers
// need, or it stopped being reachable.
func (m *Manager) guardStream(ctx context.Context, cut context.CancelCauseFunc, from devices.Device, asked string, need access.Scope) {
	t := time.NewTicker(AttachCheckEvery)
	defer t.Stop()
	seen := m.reachable(from.Name)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if m.Devices != nil {
			d, ok := m.Devices.ByCertSerial(from.CertSerial)
			if !ok || d.Name != from.Name {
				cut(errors.New(from.Name + " is no longer in the workspace"))
				return
			}
			if scope, ok := machinerule.Scope(asked, d.Scope); !ok || !scope.Allows(need) {
				cut(errors.New(m.Name + " no longer lets " + from.Name + " do this: it needs " + string(need)))
				return
			}
		}
		switch r := m.reachable(from.Name); {
		case r:
			seen = true
		case seen:
			cut(errors.New(from.Name + " is " + AwayWord + ": the link dropped"))
			return
		}
	}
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

	m      *Manager
	wmu    sync.Mutex // one frame at a time to the other machine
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
	c, x, err := m.linkStreams(machine)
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
		e.Error = rule.Clean(e.Error, 4*rule.MaxWords) // words from another machine
		if e.Error == "" {
			e.Error = machine + " answered " + resp.Status
		}
		return fail(&AttachError{resp.StatusCode, e.Error})
	}
	s := &AttachStream{Machine: machine, m: m, body: resp.Body, br: bufio.NewReader(resp.Body), pw: pw, cancel: cancel}
	f, err := attach.ReadFrame(s.br, rule.MaxInputFrame)
	if err == nil {
		s.Hello, err = attach.ReadHello(f)
	}
	s.Hello.Machine = machine // as this machine knows it
	s.Hello.Agent = rule.Clean(s.Hello.Agent, rule.MaxWords)
	s.Hello.Title = rule.Clean(s.Hello.Title, 4*rule.MaxWords)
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

// send writes one frame to the other machine.
func (s *AttachStream) send(f attach.Frame) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	return attach.WriteFrame(s.pw, f)
}

// Relay passes frames between a viewer (agentctl, on the unix socket) and
// the other machine until the stream ends, and gives why it ended. The
// viewer gets the Hello first. Each side's frames are checked against the
// limits before they go on (a frame too big, too many frames, typing too
// fast): past one, the stream ends. Both sides ping each other every
// PingEvery; nothing from the other machine for DeadAfter is a dropped
// link, and so is the other machine going away or leaving the workspace.
// Why the other machine ended it is passed on cut to MaxWords, with no
// control characters. The viewer always gets an End frame saying why,
// unless it left.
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
	if s.m != nil {
		defer s.m.onCut(s.Machine, func(e error) { end(e.Error()) })()
	}

	pings := time.NewTicker(rule.PingEvery)
	defer pings.Stop()
	go func(t *time.Ticker) { // here → owner: the viewer is still there
		for {
			select {
			case <-done:
				return
			case <-t.C:
				if s.send(attach.Frame{Kind: attach.Ping}) != nil {
					return
				}
			}
		}
	}(pings)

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
			if s.send(f) != nil {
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
	check := time.NewTicker(AttachCheckEvery)
	defer check.Stop()
	seen := s.m == nil || s.m.reachable(s.Machine)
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
			if f.Kind == attach.End { // words from another machine
				f = attach.EndFrame(rule.Clean(string(f.Payload), rule.MaxWords))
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
		case <-check.C:
			switch r := s.m == nil || s.m.reachable(s.Machine); {
			case r:
				seen = true
			case seen:
				end(s.Machine + " is " + AwayWord + ": the link dropped")
				return tell(reason())
			}
		case <-ctx.Done():
			end(attach.WhyClosed)
			return tell(reason())
		}
	}
}
