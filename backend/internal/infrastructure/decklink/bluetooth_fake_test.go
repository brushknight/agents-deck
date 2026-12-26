package decklink

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/bluetooth"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	carrier "github.com/brushknight/agents-deck/backend/internal/infrastructure/ble"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/decklink/linkpb"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
)

// fakeCarrier is Bluetooth in memory: made-up boards nearby, each
// connection a pipe whose other end the test plays as the board. A board
// in setup asks for the code; wrongCode makes pairing fail as a mistyped
// code does. No helper, no radio.
type fakeCarrier struct {
	mu        sync.Mutex
	available bool
	boards    map[string]fakePeriph
	calls     []string
	open      map[string]net.Conn // the deck's end, by identifier
	ends      chan net.Conn       // the board's end of each new connection
}

type fakePeriph struct {
	n         carrier.Nearby
	wrongCode bool
	said      string // the board id over the encrypted link ("": the advertised one)
}

func newFakeCarrier(ps ...fakePeriph) *fakeCarrier {
	c := &fakeCarrier{available: true, boards: map[string]fakePeriph{}, open: map[string]net.Conn{}, ends: make(chan net.Conn, 4)}
	for _, p := range ps {
		c.boards[p.n.ID] = p
	}
	return c
}

func (c *fakeCarrier) call(s string) { c.mu.Lock(); c.calls = append(c.calls, s); c.mu.Unlock() }

func (c *fakeCarrier) called() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.calls, ",")
}

func (c *fakeCarrier) Status() carrier.Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.available {
		return carrier.Status{Helper: "running", Radio: "off", Why: "Bluetooth is off"}
	}
	return carrier.Status{Available: true, Helper: "running", Radio: "on"}
}

func (c *fakeCarrier) Usable() error {
	if st := c.Status(); !st.Available {
		return errors.New(st.Why)
	}
	return nil
}

func (c *fakeCarrier) Scan(on bool) error {
	c.call("scan " + map[bool]string{true: "on", false: "off"}[on])
	return nil
}

func (c *fakeCarrier) Nearby() []carrier.Nearby {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []carrier.Nearby
	for _, p := range c.boards {
		out = append(out, p.n)
	}
	return out
}

func (c *fakeCarrier) Seen(id string) (carrier.Nearby, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, ok := c.boards[id]
	return p.n, ok
}

func (c *fakeCarrier) Connect(ctx context.Context, id string, passkey func(string)) (Conn, error) {
	c.call("connect " + id)
	c.mu.Lock()
	p, ok := c.boards[id]
	c.mu.Unlock()
	if !ok {
		return nil, &carrier.LinkError{Code: "unknown-peripheral", Reason: "this computer doesn't know that board"}
	}
	if p.n.Setup && passkey != nil {
		passkey("Type the code")
	}
	if p.wrongCode {
		return nil, &carrier.LinkError{Code: "pairing-failed", Reason: "pairing failed"}
	}
	deck, board := net.Pipe()
	c.mu.Lock()
	c.open[id] = deck
	c.mu.Unlock()
	c.ends <- board
	said := p.said
	if said == "" {
		said = p.n.BoardID
	}
	return fakeConn{deck, said}, nil
}

func (c *fakeCarrier) Forget(id string) {
	c.call("forget " + id)
	c.mu.Lock()
	conn := c.open[id]
	delete(c.open, id)
	c.mu.Unlock()
	if conn != nil {
		conn.Close()
	}
}

type fakeConn struct {
	net.Conn
	said string
}

func (f fakeConn) SaidID() string { return f.said }

// fakeRig is a deck whose Bluetooth is the fake carrier.
type fakeRig struct {
	t   *testing.T
	srv *server.Server
	ctl *bleCtl
	c   *fakeCarrier
	up  *Uplinks
	dir string
}

func newFakeRig(t *testing.T, ps ...fakePeriph) *fakeRig {
	t.Helper()
	dir := t.TempDir()
	st := store.New(nil, "test-mac", "9.9")
	st.Add(&sessions.Entry{A: model.Agent{ID: "a1", Slot: 0, Title: "checkout-api", Tool: "claude", Status: model.Running}})
	ctl := &bleCtl{}
	srv := &server.Server{Store: st, Ctl: ctl, Static: fstest.MapFS{},
		Devices: &devices.Registry{Path: filepath.Join(dir, "devices.json"), Files: filestore.JSON{}},
		Audit:   &devices.Audit{Path: filepath.Join(dir, "audit.log")}}
	r := &fakeRig{t: t, srv: srv, ctl: ctl, c: newFakeCarrier(ps...), dir: dir}
	r.up = &Uplinks{Carrier: r.c, Deck: ServerDeck{S: srv}, Hub: &Hub{}, Devices: srv.Devices, Audit: srv.Audit.Log,
		Every: 20 * time.Millisecond, Tune: func(s *Session) { s.RecheckEvery, s.Debounce = 50*time.Millisecond, 20*time.Millisecond }}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go r.up.Run(ctx)
	return r
}

func (r *fakeRig) board() *bleBoard {
	r.t.Helper()
	select {
	case c := <-r.c.ends:
		r.t.Cleanup(func() { c.Close() })
		return &bleBoard{t: r.t, conn: c}
	case <-time.After(5 * time.Second):
		r.t.Fatal("no connection to the board")
	}
	return nil
}

func (r *fakeRig) audit() []devices.AuditEntry {
	b, _ := os.ReadFile(filepath.Join(r.dir, "audit.log"))
	var es []devices.AuditEntry
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var e devices.AuditEntry
		if l != "" && json.Unmarshal([]byte(l), &e) == nil {
			es = append(es, e)
		}
	}
	return es
}

func inSetup(id, boardID string) fakePeriph {
	return fakePeriph{n: carrier.Nearby{ID: id, Name: "deck-" + strings.ToLower(strings.ReplaceAll(boardID[9:], ":", "")), Board: "round",
		BoardID: boardID, Firmware: "0.4.0", Setup: true, HasInfo: true}}
}

// The whole of adding a board over the fake carrier: a mistyped code, the
// right one, Hello and Welcome, a command and its result both ways, then
// revoke: the link ends and the board is forgotten.
func TestBluetoothOverTheFakeCarrier(t *testing.T) {
	wrong := inSetup(periph2, board2)
	wrong.wrongCode = true
	r := newFakeRig(t, inSetup(periph1, board1), wrong)

	// A mistyped code: not added, and the board is let go.
	var stages []string
	if _, err := r.up.Add(context.Background(), periph2, access.Act, func(s, _ string) { stages = append(stages, s) }); err == nil ||
		err.Error() != "pairing failed: the code typed didn't match the one on the board, or pairing was cancelled" {
		t.Fatalf("wrong code: %v", err)
	}
	if strings.Join(stages, ",") != "connect,passkey" || r.c.called() != "connect "+periph2+",forget "+periph2 {
		t.Fatalf("wrong code: stages %v, carrier %s", stages, r.c.called())
	}
	if _, ok := r.srv.Devices.ByBoardID(board2); ok {
		t.Fatal("a board with a mistyped code became a device")
	}

	// The right code: Hello over the link binds and approves it.
	type res struct {
		d   devices.Device
		err error
	}
	done := make(chan res, 1)
	stages = nil
	go func() {
		d, err := r.up.Add(context.Background(), periph1, access.Act, func(s, _ string) { stages = append(stages, s) })
		done <- res{d, err}
	}()
	b := r.board()
	b.send(bleHello(board1))
	w := b.next().GetWelcome()
	got := <-done
	if got.err != nil || w == nil || !w.Approved || w.Scope != linkpb.Scope_SCOPE_ACT || w.DeviceName != got.d.Name {
		t.Fatalf("add: %+v %v, welcome %+v", got.d, got.err, w)
	}
	if strings.Join(stages, ",") != "connect,passkey,connected,done" {
		t.Fatalf("stages: %v", stages)
	}
	d, _ := r.srv.Devices.Get(got.d.Name)
	if d.BLE != periph1 || d.Scope != access.Act || !d.Approved || d.BoardID != board1 {
		t.Fatalf("stored: %+v", d)
	}
	es := r.audit()
	if len(es) != 2 || es[0].Action != "approve" || es[0].Detail != "added over Bluetooth with the passkey on its screen, scope act" ||
		es[1].Device != "local" || es[1].Action != "bluetooth add "+d.Name ||
		es[1].Detail != "board id "+board1+", confirmed by its Hello over the encrypted link" {
		t.Fatalf("audit: %+v", es)
	}

	// Frames both ways, in order.
	b.send(&linkpb.Frame{Seq: 7, Body: &linkpb.Frame_Focus{Focus: &linkpb.Focus{AgentId: "a1"}}})
	if res := b.next(); res.Seq != 7 || res.GetResult().GetCode() != 204 {
		t.Fatalf("focus: %+v", res)
	}
	if !r.ctl.has("focus a1") {
		t.Fatal("the focus didn't reach the agent")
	}

	// Revoked: the link ends, the board is forgotten, nothing connects again.
	if err := r.srv.Devices.Revoke(d.Name); err != nil {
		t.Fatal(err)
	}
	if !b.closed() {
		t.Fatal("the link stayed up after revoke")
	}
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(r.c.called(), "forget "+periph1) {
		if time.Now().After(deadline) {
			t.Fatalf("not forgotten: %s", r.c.called())
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if n := strings.Count(r.c.called(), "connect "+periph1); n != 1 {
		t.Fatalf("connected %d times: %s", n, r.c.called())
	}
}

// Over the encrypted link the board must be the one it advertised, and a
// board never gets admin this way.
func TestBluetoothAddRefusesOverTheFakeCarrier(t *testing.T) {
	liar := inSetup(periph1, board1)
	liar.said = board2
	r := newFakeRig(t, liar)
	if _, err := r.up.Add(context.Background(), periph1, access.Admin, nil); err == nil || !strings.Contains(err.Error(), "view or act") {
		t.Fatalf("admin: %v", err)
	}
	if r.c.called() != "" {
		t.Fatalf("admin connected: %s", r.c.called())
	}
	if _, err := r.up.Add(context.Background(), periph1, access.View, nil); err == nil || !strings.Contains(err.Error(), "over the encrypted link the board says it is") {
		t.Fatalf("another board id: %v", err)
	}
	if !strings.HasSuffix(r.c.called(), "forget "+periph1) {
		t.Fatalf("not let go: %s", r.c.called())
	}
	if len(r.srv.Devices.List()) != 0 || len(r.audit()) != 0 {
		t.Fatalf("something was added: %+v %+v", r.srv.Devices.List(), r.audit())
	}
	r.c.mu.Lock()
	r.c.available = false
	r.c.mu.Unlock()
	if _, err := r.up.Add(context.Background(), periph1, access.View, nil); err == nil || err.Error() != "Bluetooth is off" {
		t.Fatalf("off: %v", err)
	}
}

// The uplinks are the device service's radio: what they say is the
// carrier's, in the port's words.
func TestUplinksAreTheRadio(t *testing.T) {
	r := newFakeRig(t, inSetup(periph1, board1))
	var radio bluetooth.Radio = r.up
	if st := radio.Status(); st != bluetooth.Status(r.c.Status()) {
		t.Errorf("status: %+v", st)
	}
	if n, ok := radio.Seen(periph1); !ok || n.BoardID != board1 || !n.Setup {
		t.Errorf("seen: %+v %v", n, ok)
	}
	if ns := radio.Nearby(); len(ns) != 1 || ns[0].ID != periph1 {
		t.Errorf("nearby: %+v", ns)
	}
	if err := radio.Scan(true); err != nil {
		t.Fatal(err)
	}
	radio.Forget(periph1)
	if r.c.called() != "scan on,forget "+periph1 {
		t.Errorf("carrier: %s", r.c.called())
	}
	if bluetooth.NotHere != carrier.NotHere {
		t.Error("the port and the carrier word a missing helper differently")
	}
	var none *Uplinks
	if st := none.Status(); st.Helper != "none" || st.Why != bluetooth.NotHere {
		t.Errorf("no uplinks: %+v", st)
	}
	if err := none.Scan(true); err == nil || err.Error() != bluetooth.NotHere {
		t.Errorf("no uplinks, scan: %v", err)
	}
	none.Forget(periph1) // nothing to forget, nothing breaks
}
