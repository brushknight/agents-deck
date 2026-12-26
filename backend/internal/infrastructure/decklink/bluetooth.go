package decklink

// Deck Link over Bluetooth: a session on the byte stream of every board you
// added there, and adding one. The carrier (the helper and its streams) is
// infrastructure/ble; what a board added this way becomes is the device
// service's (services/device, bluetooth.go).

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/audit"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/bluetooth"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	"github.com/brushknight/agents-deck/backend/internal/application/services/device"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	carrier "github.com/brushknight/agents-deck/backend/internal/infrastructure/ble"
)

// Carrier is Bluetooth as Deck Link uses it: the helper's state, the boards
// nearby, and a byte stream to one of them. The helper (*carrier.Central)
// is the real one; tests use their own.
type Carrier interface {
	Status() carrier.Status
	// Usable is nil when boards can be connected to now, else why not.
	Usable() error
	Scan(on bool) error
	Nearby() []carrier.Nearby
	Seen(id string) (carrier.Nearby, bool)
	// Connect connects to a board and returns its stream once it is paired
	// and subscribed; passkey is told when the computer asks for the code.
	Connect(ctx context.Context, id string, passkey func(msg string)) (Conn, error)
	Forget(id string)
}

// Conn is a connected board's byte stream.
type Conn interface {
	io.ReadWriteCloser
	// SaidID is the board id in the Info the board gave over the
	// encrypted link ("" if it couldn't be read).
	SaidID() string
}

// bleCentral is the helper as a Carrier.
type bleCentral struct{ c *carrier.Central }

func (x bleCentral) Status() carrier.Status                { return x.c.Status() }
func (x bleCentral) Usable() error                         { return x.c.Usable() }
func (x bleCentral) Scan(on bool) error                    { return x.c.Scan(on) }
func (x bleCentral) Nearby() []carrier.Nearby              { return x.c.Nearby() }
func (x bleCentral) Seen(id string) (carrier.Nearby, bool) { return x.c.Seen(id) }
func (x bleCentral) Forget(id string)                      { x.c.Forget(id) }
func (x bleCentral) Connect(ctx context.Context, id string, passkey func(string)) (Conn, error) {
	st, err := x.c.Connect(ctx, id, passkey)
	if err != nil {
		return nil, err
	}
	return bleStream{st}, nil
}

type bleStream struct{ *carrier.Stream }

func (s bleStream) SaidID() string { return s.BoardID }

// Uplinks runs a Deck Link session over Bluetooth for every board you added
// there (devices.Device.BLE), when its uplink preference lets Bluetooth be
// the one in use. A board seen over Bluetooth is never connected to, let
// alone approved, on sight: Add is the only way in, and it needs the passkey
// on the board's own screen.
type Uplinks struct {
	Central *carrier.Central
	// Carrier is the Bluetooth the links go over; nil: Central.
	Carrier Carrier
	Deck    Deck
	Hub     *Hub
	Devices *devices.Registry
	Audit   func(devices.AuditEntry) // optional
	Every   time.Duration            // how often it looks at the registry (2 s)
	// Tune adjusts each session before it runs (tests shorten its timings).
	Tune func(*Session)

	mu    sync.Mutex
	runs  map[string]*run // by Bluetooth identifier
	retry map[string]time.Time
	fails map[string]int
	known map[string]bool   // identifiers bound to a device last time
	why   map[string]string // the last attempt's problem, by identifier, until a Hello
}

type run struct {
	id     string
	device string // "" while it is being added
	adding bool
	cancel context.CancelFunc
	done   chan struct{}
	state  string // connecting | connected
	since  time.Time
	hello  bool  // the board said Hello in this run
	err    error // why the session ended
}

func (u *Uplinks) init() {
	if u.runs == nil {
		u.runs, u.retry, u.fails, u.known, u.why = map[string]*run{}, map[string]time.Time{}, map[string]int{}, map[string]bool{}, map[string]string{}
	}
}

// carrier is the Bluetooth the links go over (nil: none).
func (u *Uplinks) carrier() Carrier {
	switch {
	case u == nil:
		return nil
	case u.Carrier != nil:
		return u.Carrier
	case u.Central != nil:
		return bleCentral{u.Central}
	}
	return nil
}

// devices is the device service, which decides what a board added here
// becomes and writes it in the audit log.
func (u *Uplinks) devices() *device.Service {
	return device.NewService(device.Deps{Devices: u.Devices, Audit: auditFunc(u.Audit)})
}

// auditFunc is Audit as the audit port (nil writes nothing).
type auditFunc func(devices.AuditEntry)

func (f auditFunc) Log(e devices.AuditEntry) {
	if f != nil {
		f(e)
	}
}

var _ audit.Audit = auditFunc(nil)

// Run follows the registry until ctx ends.
func (u *Uplinks) Run(ctx context.Context) {
	every := u.Every
	if every <= 0 {
		every = 2 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		u.reconcile(ctx)
		select {
		case <-ctx.Done():
			u.mu.Lock()
			for _, r := range u.runs {
				r.cancel()
			}
			u.mu.Unlock()
			return
		case <-t.C:
		}
	}
}

// reconcile starts and stops links to match the registry and the boards'
// other uplinks.
func (u *Uplinks) reconcile(ctx context.Context) {
	c := u.carrier()
	if c == nil || u.Devices == nil {
		return
	}
	bound := map[string]devices.Device{}
	for _, d := range u.Devices.List() {
		if d.Kind == devices.Serial && d.BLE != "" {
			bound[d.BLE] = d
		}
	}
	var forget []string
	u.mu.Lock()
	u.init()
	for id, r := range u.runs {
		select {
		case <-r.done:
			delete(u.runs, id)
			if r.hello {
				u.fails[id] = 0
			} else {
				u.fails[id]++
			}
			u.retry[id] = time.Now().Add(backoff(u.fails[id]))
			continue
		default:
		}
		if r.adding {
			continue
		}
		d, ok := bound[id]
		switch {
		case !ok || d.Name != r.device: // revoked, removed, or bound to another board
			log.Printf("bluetooth: %s is no longer one of your boards here: disconnecting", r.device)
			r.cancel()
			if !ok {
				forget = append(forget, id)
				delete(u.known, id)
			}
		case !d.Active():
			r.cancel()
		case !boardlink.UplinkAllowed(d, boardlink.OverBLE) || u.Hub.Preferred(d.Name, boardlink.OverBLE, d.Uplink) != "":
			r.cancel() // its preference leaves Bluetooth out, or a better uplink is in use
		}
	}
	for id := range u.known {
		if _, ok := bound[id]; !ok {
			forget = append(forget, id)
			delete(u.known, id)
		}
	}
	for id := range bound {
		u.known[id] = true
	}
	var start []devices.Device
	for id, d := range bound {
		if u.runs[id] != nil || !d.Active() || time.Now().Before(u.retry[id]) {
			continue
		}
		if !boardlink.UplinkAllowed(d, boardlink.OverBLE) || u.Hub.Preferred(d.Name, boardlink.OverBLE, d.Uplink) != "" {
			continue
		}
		start = append(start, d)
	}
	u.mu.Unlock()
	for _, id := range forget {
		c.Forget(id)
	}
	if !c.Status().Available {
		return
	}
	for _, d := range start {
		u.connect(ctx, d)
	}
}

func backoff(fails int) time.Duration {
	d := 2 * time.Second
	for i := 0; i < fails && d < time.Minute; i++ {
		d *= 2
	}
	return min(d, time.Minute)
}

// claim registers a run for id, or says why there can't be one.
func (u *Uplinks) claim(ctx context.Context, id, device string, adding bool) (*run, context.Context, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.init()
	if r := u.runs[id]; r != nil {
		select {
		case <-r.done:
		default:
			if r.adding {
				return nil, nil, errors.New("that board is being added already")
			}
			return nil, nil, errors.New("that board is connected already")
		}
	}
	rctx, cancel := context.WithCancel(ctx)
	r := &run{id: id, device: device, adding: adding, cancel: cancel, done: make(chan struct{}), state: "connecting", since: time.Now()}
	u.runs[id] = r
	return r, rctx, nil
}

// connect runs a known board's link in the background: connect (waiting for
// it to come in range), then its Deck Link session.
func (u *Uplinks) connect(ctx context.Context, d devices.Device) {
	r, rctx, err := u.claim(ctx, d.BLE, d.Name, false)
	if err != nil {
		return
	}
	go func() {
		defer close(r.done)
		defer r.cancel()
		st, err := u.carrier().Connect(rctx, d.BLE, nil)
		if err != nil {
			if rctx.Err() == nil {
				log.Printf("bluetooth: %s: %v", d.Name, err)
				u.mu.Lock()
				u.why[d.BLE] = err.Error() // "the board no longer knows this computer: …" and the like
				u.mu.Unlock()
			}
			return
		}
		u.session(rctx, r, st, bleDeck{Deck: u.Deck, u: u, r: r, boardID: d.BoardID})
	}()
}

// session runs Deck Link on a connected board until it ends.
func (u *Uplinks) session(ctx context.Context, r *run, st Conn, deck bleDeck) {
	var err error
	defer func() {
		u.mu.Lock()
		r.err = err
		u.mu.Unlock()
	}()
	u.mu.Lock()
	r.state, r.since = "connected", time.Now()
	u.mu.Unlock()
	name := r.device
	if name == "" {
		name = r.id
	}
	s := NewSession(deck, st, name+"@ble")
	s.Hub, s.Transport, s.Where, s.IdleTimeout = u.Hub, boardlink.OverBLE, "bluetooth", NetworkIdle
	if u.Hub != nil {
		s.Wifi = u.Hub.Wifi // a board paired with its passkey is in hand: it may get the default network
	}
	if n, ok := u.carrier().Seen(r.id); ok && n.Name != "" {
		s.Where = "bluetooth " + n.Name
	}
	if u.Tune != nil {
		u.Tune(s)
	}
	log.Printf("bluetooth: %s connected", name)
	err = s.Run(ctx)
	_ = st.Close()
	if ctx.Err() == nil {
		log.Printf("bluetooth: %s left (%v)", name, err)
	}
}

// bleDeck is the Deck for a session over Bluetooth: the board must say Hello
// with the board id it was added with; while it is being added, its Hello
// binds it to this Bluetooth identifier and approves it, unless the board
// has a live session on USB or Wi-Fi: then that session must confirm the
// link (Uplinks.Add) and this Hello is turned away.
type bleDeck struct {
	Deck
	u       *Uplinks
	r       *run
	boardID string // what it must say in Hello
	add     *adding
}

type adding struct {
	scope access.Scope
	hello chan devices.Device
}

func (b bleDeck) Board(boardID, typ, firmware string) (devices.Device, error) {
	if b.boardID != "" && boardID != b.boardID {
		return devices.Device{}, fmt.Errorf("this Bluetooth link belongs to board %q, but the board said Hello as %q", b.boardID, boardID)
	}
	if b.add != nil {
		if d, ok := b.u.Devices.ByBoardID(boardID); ok {
			if via, _ := b.u.Hub.BLEConfirm(d.Name, time.Time{}); via != "" {
				return devices.Device{}, fmt.Errorf("%s is connected over %s: the board confirms this Bluetooth link there", d.Name, viaWords(via))
			}
		}
	}
	d, err := b.Deck.Board(boardID, typ, firmware)
	if err != nil {
		return d, err
	}
	b.u.mu.Lock()
	b.r.hello = true
	delete(b.u.why, b.r.id)
	if b.add != nil {
		b.r.device = d.Name
	}
	b.u.mu.Unlock()
	if b.add == nil {
		return d, nil
	}
	nd, err := b.u.bind(d, b.r, b.add.scope, "its Hello over the encrypted link")
	if err != nil {
		return d, err
	}
	select {
	case b.add.hello <- nd:
	default:
	}
	return nd, nil
}

func viaWords(t string) string {
	switch t {
	case boardlink.OverSerial:
		return "USB"
	case boardlink.OverWifi:
		return "Wi-Fi"
	}
	return t
}

// bind makes d one of your boards over Bluetooth with the identifier of r
// (the device service binds, approves and audits it), and r its run.
func (u *Uplinks) bind(d devices.Device, r *run, scope access.Scope, how string) (devices.Device, error) {
	nd, err := u.devices().AddBluetooth(d, r.id, scope, how)
	if err != nil {
		return d, err
	}
	u.mu.Lock()
	r.adding, r.hello, r.device = false, true, nd.Name
	delete(u.why, r.id)
	u.mu.Unlock()
	return nd, nil
}

// confirmed binds the board added on r when its live USB or Wi-Fi session
// confirms the Bluetooth link: the board reported a secure central there
// since the attempt began. ok is false while it hasn't (or it has no such
// session; via says which).
func (u *Uplinks) confirmed(boardID string, r *run, since time.Time, scope access.Scope) (d devices.Device, via string, ok bool, err error) {
	d, found := u.Devices.ByBoardID(boardID)
	if !found {
		return d, "", false, nil
	}
	via, yes := u.Hub.BLEConfirm(d.Name, since)
	if !yes {
		return d, via, false, nil
	}
	d, err = u.bind(d, r, scope, "its "+viaWords(via)+" session (NetStatus: Bluetooth connected)")
	return d, via, err == nil, err
}

// AddTimeout bounds adding a board: connecting, the person typing the code,
// and the board's confirmation.
var AddTimeout = 3 * time.Minute

// Add connects to a board seen in the scan and lets the computer pair with
// it (the person types the code shown on the board; a board this computer
// is still paired with needs none). Once the link is encrypted the helper
// reads the board's Info again over it; the board id there must be the one
// it advertised. Then the board is bound to this Bluetooth identifier and
// approved with scope, on what the encrypted link proves:
//
//   - a board with a live session on USB or Wi-Fi (its certificate) keeps
//     Bluetooth for an introduction: that session must report the secure
//     central (NetStatus.ble CONNECTED) after the attempt began. No session
//     runs over Bluetooth then; the link closes, and Bluetooth stands by.
//   - any other board says Hello over the encrypted link, and its session
//     carries on over Bluetooth.
//
// A revoked board is refused: approve it first. Stages: connect, passkey (only
// when the board is in setup), connected, done.
func (u *Uplinks) Add(ctx context.Context, id string, scope access.Scope, prog bluetooth.Progress) (devices.Device, error) {
	if prog == nil {
		prog = func(string, string) {}
	}
	c := u.carrier()
	if c == nil {
		return devices.Device{}, carrier.ErrUnavailable
	}
	if err := c.Usable(); err != nil {
		return devices.Device{}, err
	}
	if err := device.BluetoothScope(scope); err != nil {
		return devices.Device{}, err
	}
	n, ok := c.Seen(id)
	if !ok {
		return devices.Device{}, errors.New("no such board nearby: scan first (agentctl bluetooth scan)")
	}
	// A scan reads what a board is on a short connection without pairing. A
	// board that is already paired with this computer doesn't answer that
	// (seen on a real board), so its id may be unknown here: then it is taken
	// from the read made over the encrypted link, which is the one that counts.
	boardID := n.BoardID
	known := func(boardID string) (devices.Device, error) { return u.devices().CanAddBluetooth(id, boardID) }
	if boardID != "" {
		if d, err := known(boardID); err != nil {
			return d, err
		}
	}
	name := orText(n.Name, "the board")
	ctx, cancel := context.WithTimeout(ctx, AddTimeout)
	defer cancel()
	r, rctx, err := u.claim(context.Background(), id, "", true)
	if err != nil {
		return devices.Device{}, err
	}
	stop := context.AfterFunc(ctx, r.cancel) // a cancelled job ends the attempt; a finished one leaves the link up
	defer stop()
	since := time.Now()
	prog("connect", "Connecting to "+name)
	var asked atomic.Bool
	// The helper says "passkey" once it is connected, has read Info (the board
	// is in setup) and asks for TX: macOS opens its window for the code now,
	// and the board shows it.
	st, err := c.Connect(rctx, id, func(string) {
		asked.Store(true)
		prog("passkey", "Type the code shown on "+name+" into the window this computer opens.")
	})
	if err != nil {
		r.cancel()
		close(r.done)
		c.Forget(id)
		return devices.Device{}, addFailed(ctx, err, asked.Load(), n.Setup)
	}
	fail := func(err error) (devices.Device, error) {
		r.cancel()
		<-r.done
		c.Forget(id)
		return devices.Device{}, err
	}
	if boardID == "" {
		if st.SaidID() == "" {
			go func() { defer close(r.done); _ = st.Close() }()
			return fail(errors.New("couldn't read what " + name + " is, even over the encrypted link: bring it closer and try again"))
		}
		boardID = st.SaidID()
		if d, err := known(boardID); err != nil {
			go func() { defer close(r.done); _ = st.Close() }()
			r.cancel()
			<-r.done
			return d, err
		}
	}
	if said := st.SaidID(); said != "" && said != boardID {
		go func() { defer close(r.done); _ = st.Close() }()
		return fail(fmt.Errorf("over the encrypted link the board says it is %q, but it advertised %q", said, boardID))
	}
	if asked.Load() {
		prog("connected", "Paired. Checking with the board.")
	} else {
		prog("connected", "Connected with the pairing this computer already has. Checking with the board.")
	}
	add := &adding{scope: scope, hello: make(chan devices.Device, 1)}
	go func() {
		defer close(r.done)
		defer r.cancel()
		u.session(rctx, r, st, bleDeck{Deck: u.Deck, u: u, r: r, boardID: boardID, add: add})
	}()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case d := <-add.hello:
			stop()
			prog("done", d.Name+" is one of your boards now, connected over Bluetooth.")
			return d, nil
		case <-tick.C:
			d, via, ok, err := u.confirmed(boardID, r, since, scope)
			if err != nil {
				return fail(err)
			}
			if ok {
				r.cancel() // the board uses another link: Bluetooth stands by
				<-r.done
				prog("done", d.Name+" is one of your boards now. It uses "+viaWords(via)+
					" now; Bluetooth takes over when its uplink preference says so (agentctl devices uplink "+d.Name+" ble).")
				return d, nil
			}
		case <-r.done:
			// The session ended: maybe the board confirmed elsewhere just before.
			if d, via, ok, err := u.confirmed(boardID, r, since, scope); err == nil && ok {
				prog("done", d.Name+" is one of your boards now. It uses "+viaWords(via)+" now.")
				return d, nil
			}
			c.Forget(id)
			u.mu.Lock()
			err := r.err
			u.mu.Unlock()
			if ctx.Err() != nil {
				return devices.Device{}, u.unconfirmed(ctx, boardID)
			}
			if err != nil {
				return devices.Device{}, fmt.Errorf("not added: %v", err)
			}
			return devices.Device{}, errors.New("the board dropped the Bluetooth link before it confirmed")
		case <-ctx.Done():
			r.cancel()
			<-r.done
			c.Forget(id)
			return devices.Device{}, u.unconfirmed(ctx, boardID)
		}
	}
}

// unconfirmed: the link came up but the board neither said Hello over it nor
// confirmed it on its other session in time.
func (u *Uplinks) unconfirmed(ctx context.Context, boardID string) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return errors.New("cancelled")
	}
	if d, ok := u.Devices.ByBoardID(boardID); ok {
		if via, _ := u.Hub.BLEConfirm(d.Name, time.Time{}); via != "" {
			return fmt.Errorf("timed out: paired, but %s didn't confirm the Bluetooth link over %s (its firmware may be older than this computer's agents deck: update it and add it again)", d.Name, viaWords(via))
		}
	}
	return errors.New("timed out: paired, but the board didn't start a session over Bluetooth (with its uplink preference wifi it keeps Bluetooth for setup only: plug it in with a USB cable and add it again)")
}

// addFailed says why connecting and pairing failed, from the person's side.
func addFailed(ctx context.Context, err error, asked, setup bool) error {
	var le *carrier.LinkError
	if errors.As(err, &le) {
		switch le.Code {
		case "pairing-failed":
			if asked {
				return errors.New("pairing failed: the code typed didn't match the one on the board, or pairing was cancelled")
			}
			if !setup {
				return errors.New("the board refused this computer: it is paired with another computer, or it forgot this one. " +
					"Put it back in setup (hold BOOT for 5 seconds, then press it again), remove it in System Settings, Bluetooth if it is listed there, and add it again")
			}
		case "pairing-timeout":
			return errors.New("pairing timed out: the code shown on the board wasn't typed in time")
		case "gone":
			if asked {
				return errors.New("the board dropped the Bluetooth link before pairing finished")
			}
			return errors.New("the board dropped the Bluetooth link")
		}
		return err
	}
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return errors.New("cancelled")
	case ctx.Err() != nil && asked:
		return errors.New("timed out: the code shown on the board wasn't typed")
	case ctx.Err() != nil:
		return errors.New("timed out connecting: the board isn't advertising or is out of range (is it on and nearby? scan again)")
	}
	return err
}

// State is the board's Bluetooth link ("" state when it has none).
func (u *Uplinks) State(d devices.Device) bluetooth.LinkState {
	if u == nil || d.BLE == "" {
		return bluetooth.LinkState{}
	}
	ls := bluetooth.LinkState{ID: d.BLE}
	u.mu.Lock()
	ls.Problem = u.why[d.BLE]
	r := u.runs[d.BLE]
	if r != nil {
		select {
		case <-r.done:
			r = nil
		default:
			ls.State, ls.Since = r.state, r.since
		}
	}
	u.mu.Unlock()
	if r != nil {
		return ls
	}
	if !boardlink.UplinkAllowed(d, boardlink.OverBLE) {
		ls.State = "not used"
		return ls
	}
	if uses := u.Hub.Preferred(d.Name, boardlink.OverBLE, d.Uplink); uses != "" {
		ls.State, ls.Uses = "standing by", uses
		return ls
	}
	if c := u.carrier(); c == nil || !c.Status().Available {
		ls.State = "off"
		return ls
	}
	ls.State = "connecting"
	return ls
}

// Status is Bluetooth on this computer.
func (u *Uplinks) Status() bluetooth.Status {
	c := u.carrier()
	if c == nil {
		return bluetooth.Status{Helper: "none", Why: carrier.NotHere}
	}
	return bluetooth.Status(c.Status())
}

// Scan starts or stops looking for boards (Central.Scan).
func (u *Uplinks) Scan(on bool) error {
	c := u.carrier()
	if c == nil {
		if !on {
			return nil
		}
		return carrier.ErrUnavailable
	}
	return c.Scan(on)
}

// Nearby lists the boards seen since the scan started (Central.Nearby).
func (u *Uplinks) Nearby() []bluetooth.Nearby {
	c := u.carrier()
	if c == nil {
		return nil
	}
	ns := c.Nearby()
	out := make([]bluetooth.Nearby, len(ns))
	for i, n := range ns {
		out[i] = bluetooth.Nearby(n)
	}
	return out
}

// Seen is a board from the scan, by identifier (Central.Seen).
func (u *Uplinks) Seen(id string) (bluetooth.Nearby, bool) {
	c := u.carrier()
	if c == nil {
		return bluetooth.Nearby{}, false
	}
	n, ok := c.Seen(id)
	return bluetooth.Nearby(n), ok
}

// Forget drops a board: its link ends and the helper lets it go
// (Central.Forget).
func (u *Uplinks) Forget(id string) {
	if c := u.carrier(); c != nil {
		c.Forget(id)
	}
}

var _ bluetooth.Radio = (*Uplinks)(nil)

func orText(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
