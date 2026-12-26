// Package feed is the workspace's shared feed: state that any machine of
// the workspace may change, replicated to all of them, merged by HLC
// timestamps (domain/clock) with the rules in domain/replica. Projects,
// links between agents, the map and workspace settings move onto it in a
// later PR; this one is the feed itself, with a generic API:
//
//   - registers, last writer wins: Put, Delete, Get, List;
//   - add-wins sets: Add, Remove, Members.
//
// Every change, made here or taken in from another machine, gets the next
// number (Seq) of this machine's copy. Each other machine is sent what it
// hasn't confirmed (Next, then Ack with its answer), and takes in what it
// is sent (Apply). Merging is order-free and idempotent, so a batch relayed
// by a third machine, sent twice, or sent again from the start after a
// partition does no harm: the copies end up the same.
//
// Tombstones (removed registers, removed adds) are kept until every member
// has confirmed them and they are TombstoneTTL old (Collect). A member out
// of reach holds them back; removing it from the workspace lets them go.
package feed

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
)

// BatchMax is the most entries in one batch. With values up to
// replica.MaxValue, a batch stays under the 16 MiB a machine reads.
const BatchMax = 200

// Clock is this machine's HLC (clock.HLC).
type Clock interface {
	Now() clock.Timestamp
	Observe(remote clock.Timestamp) (clock.Timestamp, error)
	Restore(kept clock.Timestamp)
}

// Errors from Apply.
var (
	// ErrBadBatch: an entry this version can't merge (replica.Check). The
	// whole batch is refused, so nothing is skipped for good: the sender
	// tries again, and an upgraded machine takes it in.
	ErrBadBatch = errors.New("feed: a batch with an entry this machine can't read")
	// ErrClockAhead: the batch carries a timestamp more than
	// clock.MaxAhead ahead of this machine's clock. Taking it in would
	// drag this machine's clock along for good, so the feed pauses for
	// the sender until real time catches up.
	ErrClockAhead = errors.New("feed: a batch with timestamps too far ahead of this machine's clock")
)

// Batch is what one machine sends another: the entries of its copy changed
// after From, up to Upto. From is what the sender believes the receiver
// has (0: everything, from the start); Epoch names the sender's copy. Its
// JSON is the body of POST /node/v1/feed.
type Batch struct {
	Epoch   string          `json:"epoch"`
	From    int64           `json:"from"`
	Upto    int64           `json:"seq"`
	Entries []replica.Entry `json:"entries,omitempty"`
}

// Service is one machine's copy of the feed. Safe for use from any
// goroutine.
type Service struct {
	repo repository.FeedRepository
	clk  Clock
	now  func() time.Time
	// TTL is the least age of a tombstone before Collect drops it
	// (replica.TombstoneTTL; tests shorten it).
	TTL time.Duration

	mu      sync.Mutex // one change at a time: a write here, or a batch in
	changed func(collections []string)
}

// New opens the feed kept in repo, on this machine's clock clk, reading
// the wall clock now (for tombstone ages). The clock is moved past the
// latest timestamp kept, so a write after a restart orders after every
// entry already there, even if the wall clock stepped back meanwhile.
func New(repo repository.FeedRepository, clk Clock, now func() time.Time) (*Service, error) {
	latest, err := repo.Latest()
	if err != nil {
		return nil, err
	}
	if !latest.IsZero() {
		clk.Restore(latest)
	}
	return &Service{repo: repo, clk: clk, now: now, TTL: replica.TombstoneTTL}, nil
}

// OnChange sets what is told, after a change was kept, which collections
// it touched: a write here or entries taken in from another machine. The
// link wakes on it to send the change on; screens will redraw on it. Set
// it before the feed is used.
func (s *Service) OnChange(fn func(collections []string)) {
	s.mu.Lock()
	s.changed = fn
	s.mu.Unlock()
}

// Close closes the feed's file.
func (s *Service) Close() error { return s.repo.Close() }

// ---- registers ---------------------------------------------------------------------------------

// Put sets the register (collection, key) to value (any JSON value) with a
// fresh timestamp: it wins over every write this machine has seen.
func (s *Service) Put(collection, key string, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return s.write(func() ([]replica.Entry, error) {
		return []replica.Entry{{Kind: replica.Register, Collection: collection, Key: key, Stamp: s.clk.Now(), Value: b}}, nil
	})
}

// Delete removes the register (collection, key): a tombstone with a fresh
// timestamp, so an older write arriving later doesn't bring it back. A
// write made after it, anywhere, does.
func (s *Service) Delete(collection, key string) error {
	return s.write(func() ([]replica.Entry, error) {
		return []replica.Entry{{Kind: replica.Register, Collection: collection, Key: key, Stamp: s.clk.Now(), Deleted: true}}, nil
	})
}

// Get reads the register (collection, key) into out. found is false when
// there is none, or it was deleted.
func (s *Service) Get(collection, key string, out any) (found bool, err error) {
	e, ok, err := s.repo.Register(collection, key)
	if err != nil || !ok || e.Deleted {
		return false, err
	}
	return true, json.Unmarshal(e.Value, out)
}

// List is every live register of a collection: key to value (JSON).
func (s *Service) List(collection string) (map[string]json.RawMessage, error) {
	es, err := s.repo.Registers(collection)
	if err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{}
	for _, e := range es {
		if !e.Deleted {
			out[e.Key] = e.Value
		}
	}
	return out, nil
}

// ---- sets --------------------------------------------------------------------------------------

// Add puts elem in the set (collection, key). Every add is its own entry
// with its own tag, so a remove made elsewhere at the same time, which
// can't have seen it, doesn't take it out: add wins.
func (s *Service) Add(collection, key, elem string) error {
	return s.write(func() ([]replica.Entry, error) {
		return []replica.Entry{{Kind: replica.SetAdd, Collection: collection, Key: key, Elem: elem, Stamp: s.clk.Now()}}, nil
	})
}

// Remove takes elem out of the set (collection, key): every add of it this
// machine has seen is marked removed. Nothing to remove is no error.
func (s *Service) Remove(collection, key, elem string) error {
	return s.write(func() ([]replica.Entry, error) {
		adds, err := s.repo.Adds(collection, key)
		if err != nil {
			return nil, err
		}
		for _, a := range adds {
			if a.Elem == elem && !a.Deleted {
				return replica.Remove(adds, elem, s.clk.Now()), nil
			}
		}
		return nil, nil // no live add: nothing to do, no timestamp spent
	})
}

// Members is the elements of the set (collection, key).
func (s *Service) Members(collection, key string) ([]string, error) {
	adds, err := s.repo.Adds(collection, key)
	if err != nil {
		return nil, err
	}
	return replica.Members(adds), nil
}

// write keeps the entries build returns, under the lock, and tells
// OnChange.
func (s *Service) write(build func() ([]replica.Entry, error)) error {
	s.mu.Lock()
	es, err := build()
	if err == nil {
		for _, e := range es {
			if err = replica.Check(e); err != nil {
				break
			}
		}
	}
	n := 0
	if err == nil && len(es) > 0 {
		n, err = s.repo.Merge(es, nil)
	}
	fn := s.changed
	s.mu.Unlock()
	if err == nil && n > 0 && fn != nil {
		fn(collections(es))
	}
	return err
}

func collections(es []replica.Entry) []string {
	seen := map[string]bool{}
	var out []string
	for _, e := range es {
		if !seen[e.Collection] {
			seen[e.Collection] = true
			out = append(out, e.Collection)
		}
	}
	return out
}

// ---- between machines --------------------------------------------------------------------------

// Epoch names this machine's copy of the feed.
func (s *Service) Epoch() string { return s.repo.Epoch() }

// Seq is the number of the last change of this machine's copy.
func (s *Service) Seq() (int64, error) { return s.repo.Seq() }

// Next is the batch to send peer: what changed after the Seq it last
// confirmed (Ack), at most BatchMax entries. A batch with no entries
// (Upto == From) still tells peer where this machine believes it is, which
// it checks: that is how a reconnect finds out a copy was lost.
func (s *Service) Next(peer string) (Batch, error) {
	acked, err := s.repo.Acked()
	if err != nil {
		return Batch{}, err
	}
	from := acked[peer]
	es, upto, err := s.repo.Since(from, BatchMax)
	if err != nil {
		return Batch{}, err
	}
	return Batch{Epoch: s.repo.Epoch(), From: from, Upto: upto, Entries: es}, nil
}

// Ack records peer's answer to a batch: the epoch and Seq of this
// machine's copy it has everything up to. Another epoch (it has nothing
// of this copy) starts it over from the beginning.
func (s *Service) Ack(peer, epoch string, seq int64) error {
	if epoch != s.repo.Epoch() {
		seq = 0
	}
	return s.repo.SetAcked(peer, seq)
}

// Apply takes in a batch from peer and returns the Seq of peer's copy this
// machine now has everything up to: b.Upto when it was taken in. When the
// batch doesn't start where this machine is (b.From isn't what it has, or
// it has another epoch of peer's copy), nothing is taken in and the answer
// is what it has (0 for another epoch): the sender starts again from
// there.
func (s *Service) Apply(peer string, b Batch) (have int64, err error) {
	s.mu.Lock()
	epoch, seq, err := s.repo.Received(peer)
	if err != nil {
		s.mu.Unlock()
		return 0, err
	}
	if epoch != b.Epoch {
		seq = 0
	}
	if b.From != 0 && b.From != seq {
		s.mu.Unlock()
		return seq, nil
	}
	var latest clock.Timestamp
	for _, e := range b.Entries {
		if err := replica.Check(e); err != nil {
			s.mu.Unlock()
			return seq, fmt.Errorf("%w: %v", ErrBadBatch, err)
		}
		if latest.Before(e.Last()) {
			latest = e.Last()
		}
	}
	if !latest.IsZero() {
		if _, err := s.clk.Observe(latest); errors.Is(err, clock.ErrTooFarAhead) {
			s.mu.Unlock()
			return seq, ErrClockAhead
		}
	}
	n, err := s.repo.Merge(b.Entries, &repository.FeedSource{Peer: peer, Epoch: b.Epoch, Seq: b.Upto})
	fn := s.changed
	s.mu.Unlock()
	if err != nil {
		return seq, err
	}
	if n > 0 && fn != nil {
		fn(collections(b.Entries))
	}
	return b.Upto, nil
}

// Collect drops the tombstones every member has confirmed (members: the
// other machines of the workspace) that are at least TTL old. A member
// that never confirmed anything holds every tombstone back. It returns how
// many went.
func (s *Service) Collect(members []string) (int, error) {
	acked, err := s.repo.Acked()
	if err != nil {
		return 0, err
	}
	seen, err := s.repo.Seq()
	if err != nil {
		return 0, err
	}
	for _, m := range members {
		seen = min(seen, acked[m])
	}
	if seen == 0 {
		return 0, nil
	}
	now, ttl := s.now(), s.TTL
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.repo.Collect(seen, func(e replica.Entry) bool { return replica.Collectable(e, true, now, ttl) })
}

// Forget drops what is known of a machine that left the workspace, so it
// no longer holds tombstones back.
func (s *Service) Forget(peer string) error { return s.repo.Forget(peer) }
