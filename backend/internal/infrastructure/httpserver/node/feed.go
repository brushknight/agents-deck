package node

// The shared feed between machines (services/feed): state any machine may
// change, merged by HLC timestamps.
//
// Like the agent index, each machine pushes over its own dial: after the
// heartbeat and the outbox, POST /node/v1/feed with what the other machine
// hasn't confirmed, a batch at a time, until it is up to date. Its answer
// (the epoch and Seq of this machine's copy it has everything up to) is
// kept in feed.db, so a restart sends only what was missed, not the whole
// feed again.
//
// Anti-entropy on reconnect: the first push after a machine came back (or
// after this machine started) goes even when nothing changed here. It
// tells the other machine where this one believes it is; when that is
// wrong (its copy was lost, or it is a new one), it answers with what it
// really has and the push starts again from there. Entries are sent as
// they are now, not as the changes that made them, and merging them is
// order-free and idempotent: so a machine also passes on what it took in
// from a third one, and two machines that can't reach each other still
// converge through a third.
//
// A machine whose clock readings are refused (more than clock.MaxAhead
// ahead, clock.go) is paused both ways: nothing is pushed to it, and its
// batches are answered 409 until real time catches up. Taking its
// timestamps in would drag this machine's clock along for good.
//
// A machine that answers 404 keeps no feed (an older version, or one still
// starting): it is asked again after FeedRetryMin, doubling up to
// FeedRetryMax. Any other refusal (4xx) holds the feed for that machine for
// BackoffMax, so a batch it can't take doesn't turn the link loop into a
// 1-second retry. Either hold ends at once when the machine's hello says it
// restarted or changed version (Hello.Started, Version), or when it comes
// back from out of reach. Each is logged once. A machine that now runs
// another version is sent the whole feed again, once (Feed.Resend): its
// merge rules may differ (replica.Rules).
//
// Leaving a workspace resets the feed (ResetFeed): on Leave, when another
// machine says it removed this one, and when a machine answers 410 (it
// forgot this machine's copy: removed while out of reach). A copy kept
// across a leave would bring back, on rejoining, what the others deleted
// and collected meanwhile, and carry one workspace's state into another.
// Joining keeps the feed and merges it into the workspace (any machine may
// be the one that joins).
//
// Seals (domain/replica, pki/feedseal.go): this machine seals what it
// writes with its feed key (FeedSealer), and checks every entry it takes
// in against the CA it trusts for the machine the entry's stamp names:
// its own, or the one pinned in machines.json. An entry whose seal doesn't
// hold is left out and audited, at most once per DropAuditEvery for each
// machine and reason: a forged stamp (bad seal), an entry from an older
// version (no seal), or one from a machine this one doesn't know (not
// joined here yet, or removed). Learning a machine (put) has every machine
// send everything again (Feed.Refetch), so what was left out for not
// knowing its writer comes in now.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
	"github.com/brushknight/agents-deck/backend/internal/domain/throttle"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// CollectEvery is how often the feed's tombstones are looked at for
// collection (feed.Service.Collect). Tunable: tests shorten it.
var CollectEvery = time.Hour

// maxFeedBody is the most a machine reads of one batch.
const maxFeedBody = 16 << 20

// feedState is the feed's part of the Manager.
type feedState struct {
	// Feed is this machine's copy of the shared feed; nil: none (a demo
	// deck, a test without one).
	Feed *feed.Service
	// FeedSealer seals this machine's writes to the feed (nil: they go
	// unsealed, and the other machines leave them out).
	FeedSealer  feed.Sealer
	lastCollect time.Time // lmu

	dropMu    sync.Mutex
	dropNotes throttle.Every // machine and reason → the last audit, and how many were left out since
}

// DropAuditEvery is the least time between two audit lines for entries a
// machine sent that were left out for the same reason. Tunable.
var DropAuditEvery = 10 * time.Minute

// feedAnswer is the answer to POST /node/v1/feed.
type feedAnswer struct {
	Epoch string `json:"epoch"`
	Seq   int64  `json:"seq"`
}

// pushFeed sends a machine what it hasn't confirmed of this machine's
// feed, a batch at a time. It returns how many entries went (tests).
func (m *Manager) pushFeed(ctx context.Context, name string) (int, error) {
	f := m.Feed
	if f == nil {
		return 0, nil
	}
	m.lmu.Lock()
	p := m.peer(name)
	paused, checked := p.refused > 0, p.feedChecked
	held := m.clock().Before(p.feedHoldUntil)
	m.lmu.Unlock()
	if paused || held {
		return 0, nil
	}
	sent := 0
	for range 10000 { // a bound, never reached: each round moves forward or starts over once
		b, err := f.Next(name)
		if err != nil {
			return sent, err
		}
		if checked && b.Upto == b.From {
			return sent, nil
		}
		c, x, err := m.linkClient(name)
		if err != nil {
			return sent, err
		}
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		var ans feedAnswer
		resp, err := post(cctx, c, "https://"+x.Address+"/node/v1/feed", b, &ans)
		cancel()
		m.answered(name, resp)
		if err != nil {
			switch code := statusOf(resp); {
			case code == http.StatusConflict:
				m.feedPaused(name, err)
				return sent, nil
			case code == http.StatusGone:
				// It forgot this machine's copy: this machine was removed
				// while out of reach, and joined again. Start over; the
				// others send everything back. Only if this copy is still
				// the one refused: a second 410 for it (from another
				// machine, or after Leave) must not empty the new copy.
				m.resetStale(b.Epoch, name+" no longer takes this machine's copy (removed while out of reach)")
				return sent, nil
			case code >= 400 && code < 500:
				m.feedRefused(name, code, err)
				return sent, nil
			}
			return sent, err // no answer, or 5xx: soon again
		}
		if err := f.Ack(name, ans.Epoch, ans.Seq); err != nil {
			return sent, err
		}
		sent += len(b.Entries)
		if !checked {
			checked = true
			m.lmu.Lock()
			p := m.peer(name)
			p.feedChecked, p.feedNoneWait = true, 0
			if !p.feedPausedAt.IsZero() || !p.feedRefusedAt.IsZero() {
				p.feedPausedAt, p.feedRefusedAt = time.Time{}, time.Time{}
				p.feedRefusedCode, p.feedRefusedWhy = 0, ""
				log.Printf("node: the shared feed goes to %s again", name)
			}
			m.lmu.Unlock()
		}
	}
	return sent, nil
}

// feedRefused notes a 4xx answer other than 409: 404 (no feed there) holds
// the machine for a wait that doubles from FeedRetryMin to FeedRetryMax;
// the rest hold it for BackoffMax. A restart there ends the hold (beat).
// Logged once until a push goes through again.
func (m *Manager) feedRefused(name string, code int, err error) {
	m.lmu.Lock()
	p := m.peer(name)
	first := p.feedRefusedAt.IsZero()
	if first {
		p.feedRefusedAt = m.clock()
	}
	p.feedRefusedCode = code
	p.feedRefusedWhy = ""
	if err != nil {
		p.feedRefusedWhy = briefErr(err).Error()
	}
	if code == http.StatusNotFound {
		p.feedNoneWait = throttle.Double(p.feedNoneWait, m.tm.feedRetryMin, m.tm.feedRetryMax)
		p.feedHoldUntil = m.clock().Add(p.feedNoneWait)
	} else {
		p.feedHoldUntil = m.clock().Add(m.tm.backoffMax)
	}
	p.feedChecked = false
	m.lmu.Unlock()
	switch {
	case !first:
	case code == http.StatusNotFound:
		log.Printf("node: %s keeps no shared feed (an older version?): asked again from time to time, and when it restarts", name)
	default:
		log.Printf("node: %s refused this machine's shared feed (%d: %v): tried again every %s", name, code, err, m.tm.backoffMax)
	}
}

// ResetFeed empties this machine's shared feed and starts a new copy
// (feed.Service.Reset), for why (feed.ResetLeft, ResetRemoved or
// ResetStale), with detail for the log. The hook for every way this
// machine itself leaves a workspace: Leave, being removed (POST
// /node/v1/leave with "why": "removed") and a 410 to a push call it; the
// membership PRs (introductions, removal reaching every member) call it
// from their own paths when this machine leaves or is removed. Never for
// another machine leaving: that is Feed.Forget, through forget.
func (m *Manager) ResetFeed(why feed.ResetReason, detail string) error {
	if m.Feed == nil {
		return nil
	}
	if err := m.Feed.Reset(why); err != nil {
		log.Printf("node: the shared feed was not emptied (%s: %s): %v", why, detail, err)
		return err
	}
	log.Printf("node: the shared feed starts empty (%s): %s", why, detail)
	return nil
}

// resetStale is ResetFeed(feed.ResetStale) for a 410 to a batch of copy
// epoch, if the feed is still that copy.
func (m *Manager) resetStale(epoch, detail string) {
	why := feed.ResetStale
	switch did, err := m.Feed.ResetEpoch(epoch, why); {
	case err != nil:
		log.Printf("node: the shared feed was not emptied (%s: %s): %v", why, detail, err)
	case did:
		log.Printf("node: the shared feed starts empty (%s): %s", why, detail)
	}
}

// feedPaused notes that a machine refused this machine's batches for its
// clock (409: this machine's readings are ahead of its clock), logged once
// per pause. The machine is held for BackoffMax, as feedRefused holds,
// rather than sent a batch of up to 8 MiB at every heartbeat until real
// time catches up; a restart there ends the hold (beat).
func (m *Manager) feedPaused(name string, err error) {
	m.lmu.Lock()
	p := m.peer(name)
	first := p.feedPausedAt.IsZero()
	if first {
		p.feedPausedAt = m.clock()
	}
	p.feedHoldUntil = m.clock().Add(m.tm.backoffMax)
	p.feedChecked = false
	m.lmu.Unlock()
	if first {
		log.Printf("node: %s refused this machine's shared feed: %v", name, err)
	}
}

// ServeFeed: POST /node/v1/feed from a machine: a batch of its feed.
func (m *Manager) ServeFeed(w http.ResponseWriter, r *http.Request, from devices.Device) {
	f := m.Feed
	if f == nil {
		writeErr(w, http.StatusNotFound, "this machine keeps no shared feed")
		return
	}
	if !from.Scope.Allows(access.Act) {
		// The feed changes shared projects, links and the map: a machine
		// narrowed to view here only looks.
		writeErr(w, http.StatusForbidden, from.Name+" may not change the shared feed on "+m.Name+": that needs act, it has "+string(from.Scope))
		return
	}
	m.lmu.Lock()
	paused := m.peer(from.Name).refused > 0
	m.lmu.Unlock()
	if paused {
		writeErr(w, http.StatusConflict, "your clock readings are more than 5 minutes ahead of this machine's clock: the shared feed waits until real time catches up")
		return
	}
	var b feed.Batch
	if err := json.NewDecoder(io.LimitReader(r.Body, maxFeedBody)).Decode(&b); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json")
		return
	}
	have, err := f.Apply(from.Name, b)
	switch {
	case errors.Is(err, feed.ErrClockAhead):
		writeErr(w, http.StatusConflict, "the batch has timestamps more than 5 minutes ahead of this machine's clock: the shared feed waits until real time catches up")
		return
	case errors.Is(err, feed.ErrRetired):
		writeErr(w, http.StatusGone, "this copy of your shared feed is from before you left this workspace: it is not taken in")
		return
	case errors.Is(err, feed.ErrBadBatch):
		log.Printf("node: %s sent a shared feed batch this machine can't read: %v", from.Name, err)
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	case err != nil:
		log.Printf("node: %s's shared feed batch not kept: %v", from.Name, err)
		writeErr(w, http.StatusServiceUnavailable, "the shared feed couldn't be written here")
		return
	}
	writeJSON(w, http.StatusOK, feedAnswer{Epoch: b.Epoch, Seq: have})
}

// collectFeed drops the feed's tombstones every machine of the workspace
// confirmed (feed.Service.Collect), at most once per CollectEvery.
func (m *Manager) collectFeed() {
	f := m.Feed
	if f == nil {
		return
	}
	now := m.clock()
	m.lmu.Lock()
	due := now.Sub(m.lastCollect) >= CollectEvery
	if due {
		m.lastCollect = now
	}
	m.lmu.Unlock()
	if !due {
		return
	}
	var members []string
	for _, x := range m.List() {
		members = append(members, x.Name)
	}
	if n, err := f.Collect(members); err != nil {
		log.Printf("node: shared feed tombstones not collected: %v", err)
	} else if n > 0 {
		log.Printf("node: %d shared feed tombstones collected (every machine has them)", n)
	}
}

// wakeAll makes every machine's loop go now (the feed or the member
// list changed).
func (m *Manager) wakeAll() {
	for _, x := range m.List() {
		m.Wake(x.Name)
	}
}

// WireFeed has a change to the feed, here or taken in, wake the links, so
// it goes on to every machine. Call it once, after setting Feed.
func (m *Manager) WireFeed() {
	if m.Feed == nil {
		return
	}
	verifier := &pki.FeedVerifier{CAs: m.feedCAs}
	if err := m.Feed.UseSeals(m.FeedSealer, verifier); err != nil {
		log.Printf("node: this machine's earlier shared feed entries were not sealed: %v", err)
	}
	if m.FeedSealer == nil {
		log.Printf("node: this machine has no feed key: what it writes to the shared feed is not taken in by the other machines")
	}
	m.Feed.OnDropped(m.feedDropped)
	m.Feed.OnChange(func([]string) { m.wakeAll() })
	// A machine with a new copy (it lost its file, or reset): push to it
	// now, everything, without waiting for a change here.
	m.Feed.OnPeerReset(func(name string) {
		m.lmu.Lock()
		m.peer(name).feedChecked = false
		m.lmu.Unlock()
		m.Wake(name)
	})
}

// feedCAs is the CA this machine trusts for each machine, by name: its
// own, the one pinned for each machine in machines.json, and the one in
// each member's record for the members it isn't linked with.
func (m *Manager) feedCAs() map[string]string {
	out := map[string]string{}
	// Members known only through their records (members.go), so entries a
	// member wrote reach this machine through the others before the two
	// are linked. A record was taken from a machine linked here (the
	// member's own, or one written by a member that introduced it), and a
	// record never changes a name's CA. A name offered with another CA too
	// gets none from its record (memberCAs). A linked machine's pinned CA
	// wins.
	for name, ca := range m.memberCAs() {
		out[name] = ca
	}
	for _, x := range m.List() {
		out[x.Name] = x.CA
	}
	if m.CA != nil {
		out[m.Name] = string(m.CA.PEM)
	}
	return out
}

// feedDropped audits an entry the feed left out (Feed.OnDropped), at most
// once per DropAuditEvery for each machine and reason, with how many were
// left out since the last line.
func (m *Manager) feedDropped(peer string, why error, e replica.Entry) {
	var reason, detail string
	switch {
	case errors.Is(why, replica.ErrBadSeal):
		reason, detail = "forged", "a shared feed entry stamped by "+e.Stamp.Node+" whose seal isn't from "+e.Stamp.Node+" was left out"
	case errors.Is(why, replica.ErrUnsealed):
		reason, detail = "unsealed", "a shared feed entry without its writer's seal (an older version wrote or passed it on) was left out"
	case errors.Is(why, replica.ErrUnknownWriter):
		reason, detail = "unknown", "a shared feed entry from a machine this one doesn't know was left out ("+why.Error()+")"
	default:
		reason, detail = "other", "a shared feed entry was left out: "+why.Error()
	}
	now := m.clock()
	m.dropMu.Lock()
	m.dropNotes.Period = DropAuditEvery
	due, skipped := m.dropNotes.AllowCount(peer+"\x00"+reason, now)
	n := skipped + 1 // this one too
	m.dropMu.Unlock()
	if !due {
		return
	}
	detail += " (" + e.Collection + "/" + e.Key + ")"
	if n > 1 {
		detail += fmt.Sprintf("; %d left out for this since the last line", n)
	}
	if m.Audit != nil {
		m.audit(peer, "feed-drop", http.StatusForbidden, "from "+peer+": "+detail)
	}
	log.Printf("node: from %s: %s", peer, detail)
}

func statusOf(resp *http.Response) int {
	if resp == nil {
		return 0
	}
	return resp.StatusCode
}
