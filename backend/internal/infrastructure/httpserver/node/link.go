package node

// The link: this machine keeps a connection to every machine of the
// workspace and knows, for each, whether it is reachable. When one comes
// back, it reconnects and sends all the work still waiting for it.
//
// Each machine dials every other one over HTTPS on its device listener
// (TLS 1.3, node certificates both ways) and keeps that connection open
// (HTTP keep-alive): a heartbeat every HeartbeatEvery, and the machine's own
// outbox for that machine (outbox.go) goes over it. So a pair of machines has
// two connections, one per direction: each carries what its dialer sends,
// with no channel back to hold open. A machine is reachable while this
// machine's own heartbeat to it answered within AwayAfter: that is when this
// machine's outbox for it can be delivered. A machine that calls this one
// while this one can't dial it is still out of reach, with OneWay set (on a
// routed network only one direction may be open: port 7341). Nothing on
// this machine waits on the link: its agents, screens and API go on alone.

import (
	"context"
	"log"
	"net"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/notifier"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/throttle"
)

// Timing, all tunable (tests shorten them).
var (
	HeartbeatEvery = 10 * time.Second // a heartbeat this often while reachable
	AwayAfter      = 40 * time.Second // this long without word: out of reach
	BackoffMin     = 1 * time.Second  // reconnecting: the first wait,
	BackoffMax     = 60 * time.Second // doubling up to this
	// A machine that keeps no shared feed (an older version) is asked again
	// after FeedRetryMin, doubling up to FeedRetryMax, and at once when its
	// hello says it restarted or changed version (feed.go).
	FeedRetryMin = 30 * time.Second
	FeedRetryMax = 5 * time.Minute
	WatchEvery   = time.Second // how often reachability is looked at
)

// AwayWord is what screens say about a machine that can't be reached. Every
// place that shows the state uses it; JSON and Deck Link carry `reachable`
// and `awaySince`, so the word can change in one line. Open question:
// "out of reach" (the canvas) or "offline".
const AwayWord = "out of reach"

// When a machine is out of reach (config.json "onAway"): "ask" (default) or
// "nothing". With "ask", one machine.ask event goes out per absence after
// AskAfter, for the screens to show a card. Open question: the wait and the
// default; both are kept here.
const (
	OnAwayAsk     = "ask"
	OnAwayNothing = "nothing"
)

var (
	DefaultOnAway = OnAwayAsk
	AskAfter      = 10 * time.Minute
)

type peer struct {
	lastOK, heard, awaySince time.Time
	rtt                      time.Duration
	version                  string
	started                  int64  // its hello's Started (0: not said)
	view                     string // whether it can be viewed, from its hello (viewer.go: CanView)
	reachable, asked         bool
	wake                     chan struct{}
	client                   *http.Client
	clientCert               string // the certificate client shows (Machine.Cert)
	// direct is client's dial before dialFallback wrapped it (nil: the
	// default): the heartbeat's dialAll dials each address with it as it is.
	direct  func(ctx context.Context, network, addr string) (net.Conn, error)
	streams *http.Client // attach streams (HTTP/2): StreamClient
	// Its wall clock against this machine's, from its last hello (clock.go):
	// skew is how far ahead it is (negative: behind), known once a hello
	// carried a clock, skewed while that is worth a warning (clock.Skewed).
	skew              time.Duration
	skewKnown, skewed bool
	refused           time.Duration // its last reading was this far ahead and not taken in (0: it was)
	askedRemoved      time.Time     // when this machine last asked it whether it was removed (removal.go)
	// The shared feed (feed.go): feedChecked once a push was answered since
	// it was last reachable (until then a push goes even with nothing new,
	// to check where it is); feedPausedAt while it refuses this machine's
	// batches for the clock.
	feedChecked  bool
	feedPausedAt time.Time
	// feedHoldUntil: it answered 404 (no feed: feedNoneWait, doubling) or
	// refused a batch (4xx: BackoffMax), held until then, or until its
	// hello says it restarted or changed version, or it comes back from out
	// of reach; feedRefusedAt: since when it refuses (logged once).
	feedNoneWait  time.Duration
	feedHoldUntil time.Time
	feedRefusedAt time.Time
	// feedRefusedCode and feedRefusedWhy: its last refusal (WorkspaceFacts).
	feedRefusedCode int
	feedRefusedWhy  string
}

// timings is a copy of the settings above, taken when Run starts, so the
// link's goroutines never read the shared ones.
type timings struct {
	heartbeat, away, backoffMin, backoffMax, watch, ask time.Duration
	feedRetryMin, feedRetryMax                          time.Duration
}

func current() timings {
	return timings{HeartbeatEvery, AwayAfter, BackoffMin, BackoffMax, WatchEvery, AskAfter, FeedRetryMin, FeedRetryMax}
}

// linkState is the link's part of the Manager.
type linkState struct {
	tm      timings // set by Run before anything starts
	lmu     sync.Mutex
	peers   map[string]*peer
	gone    map[string]bool   // machines Run dropped the loop of (peer)
	events  notifier.Notifier // the deck's (SetNotifier); nil: nobody hears
	OnAway  func() string     // config.json "onAway"; nil: DefaultOnAway
	hlc     *clock.HLC        // this machine's clock (clock.go); lmu guards the pointer, not the clock
	started time.Time         // when this machine's link started (Hello.Started)
	// joinErrs: the last time joining a member introduced here failed,
	// and why, by its name (introLoop; WorkspaceFacts). Cleared once linked.
	joinErrs map[string]joinErr
	// seenUnlinked: when WorkspaceFacts first saw each member not linked
	// here (lmu): a member's record can be older than this machine's join.
	seenUnlinked map[string]time.Time
}

// joinErr is the last failed try to join a member this machine was
// introduced to.
type joinErr struct {
	at  time.Time
	why string
}

// peer is the link's state for a machine, made if need be. A machine Run
// dropped (gone) gets a state of its own that nothing keeps: a loop that
// ends after its machine was dropped, or a call about a machine just
// removed, never brings it back as a ghost that watch would call out of
// reach (and ask about). lmu held.
func (m *Manager) peer(name string) *peer {
	if p := m.peers[name]; p != nil {
		return p
	}
	if m.gone[name] {
		return &peer{}
	}
	return m.addPeer(name)
}

// addPeer is the link's state for a machine, made if need be (no longer
// gone): Run, for a machine it starts a loop for. lmu held.
func (m *Manager) addPeer(name string) *peer {
	if m.peers == nil {
		m.peers = map[string]*peer{}
	}
	delete(m.gone, name)
	p := m.peers[name]
	if p == nil {
		p = &peer{wake: make(chan struct{}, 1)}
		m.peers[name] = p
	}
	return p
}

// Heard notes a request from a machine. It doesn't make it reachable (this
// machine's own dial decides that); it tells a one-way link apart.
func (m *Manager) Heard(name string) {
	m.lmu.Lock()
	m.peer(name).heard = m.clock()
	m.lmu.Unlock()
}

// SetNotifier has the link tell its events on n, the deck's notifier (its
// machines topic). Whoever wants them subscribes there.
func (m *Manager) SetNotifier(n notifier.Notifier) {
	m.lmu.Lock()
	m.events = n
	m.lmu.Unlock()
}

// publish tells the deck's notifier, which never waits. lmu held.
func (m *Manager) publish(e notifier.Machine) {
	notifier.Publish(m.events, notifier.Machines, e)
}

// States is every machine's state, by name.
func (m *Manager) States() []machines.State {
	names := m.List()
	waiting := make(map[string]int, len(names)) // before lmu: the outbox has its own lock
	for _, x := range names {
		waiting[x.Name] = m.Pending(x.Name)
	}
	m.lmu.Lock()
	defer m.lmu.Unlock()
	if m.tm == (timings{}) {
		m.tm = current()
	}
	out := make([]machines.State, 0, len(names))
	colors := colorsOf(m.Name, names)
	for _, x := range names {
		p := m.peer(x.Name)
		s := machines.State{Name: x.Name, Reachable: p.reachable, Version: p.version, Waiting: waiting[x.Name], Color: colors[x.Name]}
		if p.reachable {
			s.RTTMs = int(p.rtt.Milliseconds())
		} else {
			s.AwaySince = p.awaySince
			s.OneWay = !p.heard.IsZero() && m.clock().Sub(p.heard) < m.tm.away
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Run keeps the links up until ctx ends: one loop per machine (started and
// stopped as machines join and leave) and a watch on reachability. It
// returns once every loop it started has ended.
func (m *Manager) Run(ctx context.Context) {
	if m.Panes != nil { // no stream outlives a restart: no window stays at a viewer's size
		if err := m.Panes.GiveBack(); err != nil {
			log.Printf("node: the agents' windows not given back to tmux's sizing: %v", err)
		}
	}
	m.lmu.Lock()
	m.tm = current()
	tm := m.tm
	if m.started.IsZero() {
		m.started = m.clock()
	}
	m.lmu.Unlock()
	m.migrateFile() // addresses.go
	intros := make(chan struct{})
	go func() { m.introLoop(ctx, tm); close(intros) }() // introduce.go
	defer func() { <-intros }()
	running := map[string]context.CancelFunc{}
	var loops sync.WaitGroup
	defer loops.Wait()
	t := time.NewTicker(tm.watch)
	defer t.Stop()
	for {
		want := map[string]bool{}
		for _, x := range m.List() {
			if x.Held != nil {
				continue // cut off until confirmed (held.go): its loop stops
			}
			want[x.Name] = true
			if running[x.Name] == nil {
				c, cancel := context.WithCancel(ctx)
				running[x.Name] = cancel
				m.lmu.Lock()
				m.addPeer(x.Name)
				m.lmu.Unlock()
				loops.Add(1)
				go func(name string) { defer loops.Done(); m.dial(c, name) }(x.Name)
			}
		}
		for name, cancel := range running {
			if !want[name] {
				cancel()
				delete(running, name)
				m.lmu.Lock()
				delete(m.peers, name)
				if m.gone == nil {
					m.gone = map[string]bool{}
				}
				m.gone[name] = true
				m.clearAwaySince(name) // since when it was away: nothing to say of a machine gone
				m.lmu.Unlock()
			}
		}
		m.applyRemovals(ctx) // removal.go
		m.dropStaleJoins()   // join.go
		m.sweepViews()       // view.go: a machine that may no longer view loses its view
		m.watch()
		select {
		case <-ctx.Done():
			for _, cancel := range running {
				cancel()
			}
			return
		case <-t.C:
		}
	}
}

// dial is one machine's loop. The heartbeat runs on its own (beatLoop),
// so a long catch-up never holds it back: while the outbox, the agent
// index and the shared feed go, a batch at a time, the machine stays
// reachable as long as it answers. After each heartbeat that got through
// (and when something waits to be sent) the sync work runs: the outbox,
// the agent index, the member list and the shared feed. It returns once
// both have ended.
func (m *Manager) dial(ctx context.Context, name string) {
	m.lmu.Lock()
	tm := m.tm
	wake := m.peer(name).wake
	m.lmu.Unlock()
	beatOK := make(chan struct{}, 1)  // a heartbeat got through: sync
	beatNow := make(chan struct{}, 1) // something to send while it is away: beat now
	var failing atomic.Bool           // the last heartbeat failed
	var beats sync.WaitGroup
	beats.Add(1)
	go func() { defer beats.Done(); m.beatLoop(ctx, name, tm, beatOK, beatNow, &failing) }()
	defer beats.Wait()
	var retry <-chan time.Time
	var wait time.Duration // the retry's wait, doubling while syncs fail
	for {
		select {
		case <-ctx.Done():
			return
		case <-beatOK:
		case <-retry:
			if !m.reachable(name) || failing.Load() {
				retry = nil
				continue // the next heartbeat that gets through syncs
			}
		case <-wake: // something to send: go now
			if !m.reachable(name) || failing.Load() {
				poke(beatNow)
				continue
			}
		}
		retry = nil
		if m.syncWith(ctx, name) {
			wait = 0
			continue
		}
		// Try again, sooner than the next heartbeat at first, then less
		// often while it keeps failing; never while the heartbeat fails.
		wait = throttle.Double(wait, tm.backoffMin, tm.backoffMax)
		retry = time.After(wait)
	}
}

// beatLoop sends a heartbeat every HeartbeatEvery, or with backoff while
// they fail, until ctx ends; each one that gets through pokes ok.
func (m *Manager) beatLoop(ctx context.Context, name string, tm timings, ok chan<- struct{}, now <-chan struct{}, failing *atomic.Bool) {
	backoff := time.Duration(0)
	for ctx.Err() == nil {
		wait := tm.heartbeat
		err := m.beat(ctx, name)
		failing.Store(err != nil)
		if err != nil {
			backoff = throttle.Double(backoff, tm.backoffMin, tm.backoffMax)
			wait = backoff
			if certRefused(err) {
				m.askRemoved(ctx, name) // removal.go
			}
		} else {
			backoff = 0
			poke(ok)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		case <-now:
		}
	}
}

// syncWith sends a machine what waits for it: the outbox, the agent index,
// the member list and the shared feed. false: something failed, and it
// should run again soon.
func (m *Manager) syncWith(ctx context.Context, name string) bool {
	done := true
	m.deliver(ctx, name)
	if _, err := m.pushIndex(ctx, name); err != nil {
		done = false
	}
	if !m.pushMembers(ctx, name) { // members.go
		done = false
	}
	if _, err := m.pushFeed(ctx, name); err != nil {
		done = false
	}
	m.collectFeed()
	return done
}

// poke sends on a channel of one without waiting: one waiting is enough.
func poke(c chan<- struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// answered notes that a machine answered a call of this machine's own
// link (resp: any answer, an error status too): proof of life, as a
// heartbeat is, so a long catch-up (the outbox, the agent index, the
// shared feed, a batch at a time) never shows it out of reach while it
// answers. nil: no answer. Only a 2xx counts: a machine that refuses
// every call (403 once it removed this one, 404, 5xx) is no proof of a
// working link, and must go out of reach as its heartbeat fails.
func (m *Manager) answered(name string, resp *http.Response) {
	if resp == nil || resp.StatusCode < 200 || resp.StatusCode > 299 {
		return
	}
	now := m.clock()
	m.lmu.Lock()
	if p := m.peers[name]; p != nil && now.After(p.lastOK) {
		p.lastOK = now
	}
	m.lmu.Unlock()
}

// reachable is whether this machine's own dial to name works now.
func (m *Manager) reachable(name string) bool {
	m.lmu.Lock()
	defer m.lmu.Unlock()
	return m.peer(name).reachable
}

// Wake makes a machine's loop try at once (a call went into its outbox).
func (m *Manager) Wake(name string) {
	m.lmu.Lock()
	p := m.peer(name)
	m.lmu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// beat sends one heartbeat: GET /node/v1/hello. While the machine is
// reachable it goes to the address that answered last, on the kept-open
// connection; when it isn't, or that fails, to every address it may be at,
// all at once (addresses.go).
func (m *Manager) beat(ctx context.Context, name string) error {
	c, x, err := m.linkClient(name)
	if err != nil {
		return err
	}
	m.lmu.Lock()
	away, direct := m.tm.away, m.peer(name).direct
	m.lmu.Unlock()
	var a helloAnswer
	reach := m.reachable(name)
	if reach {
		a, err = m.helloAt(ctx, c, x.Address, away/2)
	}
	if !reach || err != nil {
		if a, err = m.dialAll(ctx, c, direct, x.dialable(m.lanFor(name)...), away/2); err != nil {
			return err
		}
	}
	m.lmu.Lock()
	p := m.peer(name)
	upgraded := p.version != "" && a.hello.Version != p.version
	if upgraded || (p.started != 0 && a.hello.Started != p.started) {
		// It restarted, perhaps on another version: what was held back
		// from it (it had no feed, or refused a batch) goes again now.
		p.feedHoldUntil, p.feedNoneWait, p.feedChecked = time.Time{}, 0, false
	}
	p.lastOK, p.rtt, p.version, p.started = a.received, a.rtt, a.hello.Version, a.hello.Started
	p.view = viewWord(a.hello.View)
	m.lmu.Unlock()
	if upgraded && m.Feed != nil {
		// Another version may merge by other rules (replica.Rules): it is
		// sent the whole feed again, once, so it hears every winner here.
		// A restart on the same version sends only what it misses.
		if err := m.Feed.Resend(name); err != nil {
			log.Printf("node: the shared feed isn't sent to %s again after its update: %v", name, err)
		}
	}
	m.noteAddresses(name, a.addr, a.hello.Addresses)
	m.noteClock(name, a.hello, a.sent, a.received, a.rtt)
	m.watch()
	return nil
}

// linkClient is the machine's client, kept so its connection stays open.
func (m *Manager) linkClient(name string) (*http.Client, Machine, error) {
	x, ok := m.Get(name)
	if !ok {
		return nil, Machine{}, errorf("no machine %q", name)
	}
	if x.Cert == "" {
		// Its join hasn't finished: no certificate to show yet. Kept
		// without one, the client would be refused for good.
		return nil, x, errorf("joining %q hasn't finished", name)
	}
	m.lmu.Lock()
	defer m.lmu.Unlock()
	p := m.peer(name)
	if p.client != nil && p.clientCert != x.Cert {
		// Joined again since: the kept client shows the certificate from
		// before, which that machine no longer lets in.
		p.client.CloseIdleConnections()
		p.client = nil
	}
	if p.client == nil {
		c, err := m.Client(x)
		if err != nil {
			return nil, x, err
		}
		c.Timeout = 0 // each call sets its own deadline
		if t, ok := c.Transport.(*http.Transport); ok {
			p.direct = t.DialContext
			t.DialContext = m.dialFallback(name, t.DialContext) // addresses.go
		}
		p.client, p.clientCert = c, x.Cert
	}
	return p.client, x, nil
}

// dropClient forgets the kept client for a machine (it was forgotten): it
// holds the certificate from before, which a join again replaces, and the
// machine's loop may not have stopped yet when it joins again.
func (m *Manager) dropClient(name string) {
	m.lmu.Lock()
	defer m.lmu.Unlock()
	if p := m.peers[name]; p != nil && p.client != nil {
		p.client.CloseIdleConnections()
		p.client = nil
	}
	if p := m.peers[name]; p != nil && p.streams != nil { // its certificate too
		p.streams.CloseIdleConnections()
		p.streams = nil
	}
}

// linkStreams is the machine's client for attach streams, kept as
// linkClient is, so streams share its one connection.
func (m *Manager) linkStreams(name string) (*http.Client, Machine, error) {
	x, ok := m.Get(name)
	if !ok {
		return nil, Machine{}, errorf("no machine %q", name)
	}
	m.lmu.Lock()
	defer m.lmu.Unlock()
	p := m.peer(name)
	if p.streams == nil {
		c, err := m.StreamClient(x)
		if err != nil {
			return nil, x, err
		}
		p.streams = c
	}
	return p.streams, x, nil
}

// watch decides who is reachable, tells subscribers when that changed, and
// raises machine.ask once per absence.
func (m *Manager) watch() {
	onAway := DefaultOnAway
	if m.OnAway != nil {
		if v := m.OnAway(); v != "" {
			onAway = v
		}
	}
	now := m.clock()
	m.lmu.Lock()
	defer m.lmu.Unlock()
	if m.tm == (timings{}) { // not running (a test, or before Run)
		m.tm = current()
	}
	changed := false
	for name, p := range m.peers {
		last := p.lastOK // only this machine's own dial counts (OneWay says the rest)
		reach := !last.IsZero() && now.Sub(last) < m.tm.away
		flip := reach != p.reachable
		if flip || (!reach && p.awaySince.IsZero()) {
			changed = changed || flip
			p.reachable = reach
			if reach {
				p.awaySince, p.asked = time.Time{}, false
				m.clearAwaySince(name)
				log.Printf("node: %s is reachable", name)
			} else {
				p.feedChecked, p.feedHoldUntil, p.feedNoneWait = false, time.Time{}, 0 // back later: check where it is first, and whether it has a feed
				p.awaySince = last
				if last.IsZero() { // not reached since this deck started
					p.awaySince = m.savedAwaySince(name, now)
				}
				m.saveAwaySince(name, p.awaySince)
				if flip {
					log.Printf("node: %s is %s", name, AwayWord)
				}
			}
		}
		if !reach && !p.asked && onAway == OnAwayAsk && now.Sub(p.awaySince) >= m.tm.ask {
			p.asked = true
			m.publish(notifier.Machine{Kind: "machine.ask", Machine: name, Since: p.awaySince.UTC().Format(time.RFC3339)})
		}
	}
	if changed {
		m.publish(notifier.Machine{Kind: "machines"})
	}
}
