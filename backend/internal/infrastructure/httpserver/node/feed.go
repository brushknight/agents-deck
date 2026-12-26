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

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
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
	Feed        *feed.Service
	lastCollect time.Time // lmu
}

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
	m.lmu.Unlock()
	if paused {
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
		if err != nil {
			if resp != nil && resp.StatusCode == http.StatusConflict {
				m.feedPaused(name, err)
				return sent, nil
			}
			return sent, err
		}
		if err := f.Ack(name, ans.Epoch, ans.Seq); err != nil {
			return sent, err
		}
		sent += len(b.Entries)
		if !checked {
			checked = true
			m.lmu.Lock()
			p := m.peer(name)
			p.feedChecked = true
			if !p.feedPausedAt.IsZero() {
				p.feedPausedAt = time.Time{}
				log.Printf("node: the shared feed goes to %s again", name)
			}
			m.lmu.Unlock()
		}
	}
	return sent, nil
}

// feedPaused logs, once per pause, that a machine refused this machine's
// batches for its clock.
func (m *Manager) feedPaused(name string, err error) {
	m.lmu.Lock()
	p := m.peer(name)
	first := p.feedPausedAt.IsZero()
	if first {
		p.feedPausedAt = m.clock()
	}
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

// wakeAll makes every machine's loop push now (the feed changed).
func (m *Manager) wakeAll() {
	for _, x := range m.List() {
		m.Wake(x.Name)
	}
}

// WireFeed has a change to the feed, here or taken in, wake the links, so
// it goes on to every machine. Call it once, after setting Feed.
func (m *Manager) WireFeed() {
	if m.Feed != nil {
		m.Feed.OnChange(func([]string) { m.wakeAll() })
	}
}
