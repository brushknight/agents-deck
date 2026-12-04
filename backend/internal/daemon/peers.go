package daemon

import (
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/claude"
	"github.com/brushknight/agents-deck/backend/internal/store"
	"github.com/brushknight/agents-deck/backend/internal/traffic"
)

// Messages between Claude sessions (Claude Code's SendMessage) travel over
// the sessions' own sockets, which the deck can't see. The receiver's
// transcript records each one with the sender's socket, named after its
// process id, and session name: claude.PeerMessage hands them here, and each
// becomes one traffic event (kind "message", via "transcript"). Never the
// text: claude.Peer doesn't carry it.

const (
	peerQueue    = 256                // messages waiting to be counted (more are dropped)
	peerSeenFor  = 7 * 24 * time.Hour // message ids remembered, so a re-read never counts twice
	peerSeenMax  = 50000
	peerSeenTrim = time.Hour
)

// peerMsg is one message seen in a transcript, and the agent that got it.
type peerMsg struct {
	to string
	p  claude.Peer
}

// peerCounter turns messages seen in transcripts into traffic.
type peerCounter struct {
	once    sync.Once
	queue   chan peerMsg
	started time.Time // messages recorded before the service started were counted then, or never

	mu       sync.Mutex
	seen     map[string]time.Time // message id -> when it was recorded
	trimmed  time.Time
	sessions map[int]string // process id -> Claude session id, from `claude agents --json`
	log      *traffic.Log   // nil: not counted
	on       func() bool    // the setting "Count messages between sessions" (nil: on)
}

// CountMessages makes messages between Claude sessions traffic in log, while
// on says so (nil: always). Safe to call while the daemon runs.
func (d *Daemon) CountMessages(log *traffic.Log, on func() bool) {
	d.peers.mu.Lock()
	d.peers.log, d.peers.on = log, on
	d.peers.mu.Unlock()
}

// startPeers hooks transcripts' messages from other sessions. Counting runs
// on its own goroutine: claude.PeerMessage is called under the store's lock.
func (d *Daemon) startPeers() {
	d.peers.started = time.Now().UTC()
	d.peers.queue = make(chan peerMsg, peerQueue)
	d.peers.seen = map[string]time.Time{}
	claude.PeerMessage = d.peerMessage
}

// peerMessage is claude.PeerMessage: queue it, never block a transcript read.
func (d *Daemon) peerMessage(e *store.Entry, p claude.Peer) {
	d.peers.once.Do(func() { go d.countPeers() })
	select {
	case d.peers.queue <- peerMsg{to: e.A.ID, p: p}:
	default:
	}
}

func (d *Daemon) countPeers() {
	for m := range d.peers.queue {
		d.countPeer(m)
	}
}

// countPeer records one message as traffic, when the setting is on and it
// wasn't counted already.
func (d *Daemon) countPeer(m peerMsg) {
	d.peers.mu.Lock()
	log, on := d.peers.log, d.peers.on
	d.peers.mu.Unlock()
	if log == nil || on != nil && !on() {
		return
	}
	if m.p.At.Before(d.peers.started) || !d.peers.first(m.p.ID, m.p.At) {
		return
	}
	machine := ""
	if d.Store.Machine != nil {
		machine = d.Store.Machine()
	}
	log.Add(traffic.Event{At: m.p.At, From: d.peerSender(m.p), To: m.to,
		Kind: traffic.KindMessage, Via: traffic.ViaTranscript, Machine: machine})
}

// first says whether this is the first time message id is seen (and
// remembers it).
func (c *peerCounter) first(id string, at time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.seen[id]; ok {
		return false
	}
	now := time.Now()
	if now.Sub(c.trimmed) > peerSeenTrim || len(c.seen) >= peerSeenMax {
		c.trimmed = now
		for k, t := range c.seen {
			if now.Sub(t) > peerSeenFor {
				delete(c.seen, k)
			}
		}
	}
	c.seen[id] = at
	return true
}

// peerSender is the agent that sent p: the one whose Claude process has the
// socket's number, else the only agent titled exactly as the sender's
// session, else unknown.
func (d *Daemon) peerSender(p claude.Peer) string {
	d.peers.mu.Lock()
	sid := d.peers.sessions[p.PID]
	d.peers.mu.Unlock()
	if sid != "" {
		if id := d.Store.FindBySession(sid); id != "" {
			return id
		}
	}
	if p.Name != "" {
		found := ""
		for _, e := range d.Store.Entries() {
			if e.A.Title != p.Name {
				continue
			}
			if found != "" {
				return traffic.Unknown // two agents share the name
			}
			found = e.A.ID
		}
		if found != "" {
			return found
		}
	}
	return traffic.Unknown
}

// setPeerSessions keeps which Claude process runs which session.
func (d *Daemon) setPeerSessions(list []claude.Live) {
	m := make(map[int]string, len(list))
	for _, l := range list {
		if l.PID > 0 && l.SessionID != "" {
			m[l.PID] = l.SessionID
		}
	}
	d.peers.mu.Lock()
	d.peers.sessions = m
	d.peers.mu.Unlock()
}
