// Package feed is the workspace's shared feed: state that any machine of
// the workspace may change, replicated to all of them, merged by HLC
// timestamps (domain/clock) with the rules in domain/replica. Projects,
// links between agents, the map and workspace settings live on it
// (services/records); this package is the feed itself, with a generic API:
//
//   - registers, last writer wins: Put, Delete, Get, List;
//   - add-wins sets: Add, Remove, Members;
//   - several changes at once: Do.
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
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
)

// BatchMax is the most entries in one batch; a batch with more is
// refused.
const BatchMax = 200

// BatchBytes is about the most a batch takes as JSON, counted with every
// HTML escape json.Marshal may add ("<" as six bytes), so a batch stays
// well under the 16 MiB a machine reads however it is encoded (the link
// sends it without them). One entry always goes; it is at most 6 x
// replica.MaxValue.
const BatchBytes = 8 << 20

// Clock is this machine's HLC (clock.HLC).
type Clock interface {
	Now() clock.Timestamp
	Observe(remote clock.Timestamp) (clock.Timestamp, error)
	Restore(kept clock.Timestamp)
}

// Sealer seals this machine's writes (pki.FeedSealer): what in an entry
// this machine wrote, its stamp or an add's removal, and isn't sealed yet.
// Current says whether a seal is one it makes now (its key, bound by the
// CA it has now).
type Sealer interface {
	Name() string
	Seal(e *replica.Entry)
	Current(s *replica.Seal) bool
}

// Verifier checks the seals of a batch's entries from another machine
// (pki.FeedVerifier): for each, nil when each part is sealed by the
// machine it names, else replica.ErrUnsealed, ErrUnknownWriter or
// ErrBadSeal.
type Verifier interface {
	Verify(es []replica.Entry) []error
}

// seals is what UseSeals set.
type seals struct {
	sealer   Sealer   // nil: this machine's writes go unsealed
	verifier Verifier // nil: every entry taken in as it comes (no workspace, tests)
}

func (s *Service) sealsNow() seals {
	if p := s.seals.Load(); p != nil {
		return *p
	}
	return seals{}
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
	// ErrRetired: the batch is from a copy of the feed of a machine that
	// was forgotten here (it left, or was removed). Its entries may bring
	// back what was deleted since, so they are never taken in; it resets
	// its feed when it joins again.
	ErrRetired = errors.New("feed: a batch from a machine that left this workspace")
)

// Batch is what one machine sends another: the entries of its copy changed
// after From, up to Upto. From is what the sender believes the receiver
// has (0: everything, from the start); Epoch names the sender's copy. It
// also says what the sender has of the receiver's copy (HaveEpoch, Have),
// so a machine that lost its copy is noticed by the next batch it sends,
// not only by the next one it gets. Its JSON is the body of POST
// /node/v1/feed.
type Batch struct {
	Epoch     string          `json:"epoch"`
	From      int64           `json:"from"`
	Upto      int64           `json:"seq"`
	HaveEpoch string          `json:"haveEpoch,omitempty"`
	Have      int64           `json:"have,omitempty"`
	Entries   []replica.Entry `json:"entries,omitempty"`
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

	mu           sync.Mutex            // one change at a time: a write here, or a batch in
	seals        atomic.Pointer[seals] // nil: none set (UseSeals); readers look without the lock
	dropped      func(peer string, why error, e replica.Entry)
	onLegacy     []func(legacy []replica.Entry)
	changed      []func(collections []string)
	peerReset    func(peer string)
	reported     map[string]int64 // what each machine last said it has of this copy (Batch.Have)
	resets       []func(why ResetReason)
	beforeResets []func(why ResetReason)
	keeps        []func(why ResetReason) []Op // OnResetKeep
	// gate keeps readers out while Reset empties the feed and its OnReset
	// hooks write back what they carry. Lock order: mu, then gate.
	gate sync.RWMutex
	// resetMu lets one Reset run at a time: taken first, held until it
	// returns. Lock order: resetMu, mu, gate. Writers and readers never
	// take it.
	resetMu sync.Mutex

	// phaseMu guards phase and resetter: where a Reset is, and the
	// goroutine running it (and its hooks). Taken alone, never held while
	// taking another lock.
	phaseMu  sync.Mutex
	phase    resetPhase
	resetter uint64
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
	// Kept under older merge rules: two copies may each hold another
	// winner and never send it again. Every machine is sent everything
	// again and sends everything again, once.
	rules, err := repo.Rules()
	if err != nil {
		return nil, err
	}
	if rules < replica.Rules {
		if err := repo.Resend(); err != nil {
			return nil, err
		}
		if err := repo.SetRules(replica.Rules); err != nil {
			return nil, err
		}
	}
	return &Service{repo: repo, clk: clk, now: now, TTL: replica.TombstoneTTL}, nil
}

// Resend has peer sent everything of this machine's feed again: for a
// machine that now runs another version, whose merge rules may differ
// (replica.Rules), so it hears every winner here again once.
func (s *Service) Resend(peer string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.repo.SetAcked(peer, 0)
}

// UseSeals has this machine seal what it writes (sealer; nil: unsealed)
// and check the seals of what it takes in (verifier; nil: no check).
//
// Entries this machine made itself (repository.Own: written or removed
// here, as the feed has kept since entries were sealed) that have no seal,
// or one it no longer makes (its CA or key changed since), are sealed now
// and go to every machine again.
//
// Entries in its name kept from before the feed knew where entries were
// made (repository.Legacy: before the upgrade, or changed by an older
// build since) may have been forged in its name. Those whose meaning
// doesn't depend on who wrote them (replica.AnyWriter: a project's name,
// its tags, a link) are sealed as they are, stamps kept, and marked
// adopted (not made here: repository.OwnEntry.Adopted): any machine could
// have written them in its own name, apart from a removed add (a tag or
// link taken out), which may still show on other machines. The others
// never are: the OnLegacy
// hooks are told them, on every call while there are any, and write again, fresh, those
// this machine can tell are its own. Call it once, before the feed is
// used between machines.
func (s *Service) UseSeals(sealer Sealer, verifier Verifier) error {
	s.mu.Lock()
	s.seals.Store(&seals{sealer: sealer, verifier: verifier})
	if sealer == nil {
		s.mu.Unlock()
		return nil
	}
	n, err := s.resealOwn(sealer)
	var legacy, owned []replica.Entry
	adopted := 0
	if err == nil {
		legacy, err = s.repo.Legacy(sealer.Name())
	}
	if err == nil {
		var free []replica.Entry
		for _, e := range legacy {
			// A removed add goes to the hooks, never adopted here: a tag or
			// link taken out unsealed may still show on other machines, and
			// sealing its removal would take it out there too. Only a hook
			// that can tell (RebuildOwn, for this machine's own folders)
			// seals one, with Adopt.
			if !replica.AnyWriter(e) || (e.Kind == replica.SetAdd && e.Deleted) {
				owned = append(owned, e)
				continue
			}
			sealer.Seal(&e)
			free = append(free, e)
		}
		if len(free) > 0 {
			adopted, err = s.repo.Adopt(free)
		}
	}
	hooks := s.onLegacy
	s.mu.Unlock()
	if n > 0 {
		log.Printf("feed: %d entries this machine made are sealed now (written before it sealed them, or under another key)", n)
	}
	if adopted > 0 {
		log.Printf("feed: %d entries in this machine's name from before the upgrade are sealed now (ones any machine could write)", adopted)
	}
	if err != nil || len(owned) == 0 {
		return err
	}
	for _, fn := range hooks {
		fn(owned)
	}
	return nil
}

// resealOwn seals the entries this machine made that have no seal, or
// one it no longer makes. mu held.
func (s *Service) resealOwn(sealer Sealer) (int, error) {
	own, err := s.repo.Own(sealer.Name())
	if err != nil {
		return 0, err
	}
	var fix []replica.Entry
	for _, o := range own {
		e, change := o.Entry, false
		if (o.Wrote || o.Adopted) && (e.Seal == nil || !sealer.Current(e.Seal)) {
			e.Seal, change = nil, true
		}
		if o.Removed && e.Kind == replica.SetAdd && e.Deleted && (e.RmSeal == nil || !sealer.Current(e.RmSeal)) {
			e.RmSeal, change = nil, true
		}
		if !change {
			continue
		}
		sealer.Seal(&e)
		fix = append(fix, e)
	}
	if len(fix) == 0 {
		return 0, nil
	}
	return s.repo.Reseal(fix)
}

// Legacy is the entries in this machine's name, kept from before the feed
// knew where entries were made, that are still unsealed and whose meaning
// may depend on who wrote them (and every removed add, whatever its key): what OnLegacy hooks are told, as
// it is now (nil while this machine doesn't seal). An entry written over
// since (a tile moved, a folder taken out, a reset) is no longer one.
func (s *Service) Legacy() ([]replica.Entry, error) {
	x := s.seals.Load()
	if x == nil || x.sealer == nil {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	legacy, err := s.repo.Legacy(x.sealer.Name())
	if err != nil {
		return nil, err
	}
	var owned []replica.Entry
	for _, e := range legacy {
		if !replica.AnyWriter(e) || (e.Kind == replica.SetAdd && e.Deleted) { // as UseSeals tells the hooks
			owned = append(owned, e)
		}
	}
	return owned, nil
}

// Adopt seals entries in this machine's name kept from before the feed
// knew where entries were made (Legacy), as they are, stamps kept, and
// marks them adopted (not made here for sure), so they go to every
// machine again, sealed. For what an OnLegacy hook can tell is this
// machine's but can't write again: a folder it removed is gone, and
// removing it again changes nothing. Only an entry this machine wrote
// (and, removed, removed) that is kept exactly so, unsealed, with no
// origin and not adopted already, is sealed; the count is how many were. Nothing while this machine doesn't
// seal.
func (s *Service) Adopt(es []replica.Entry) (int, error) {
	x := s.seals.Load()
	if x == nil || x.sealer == nil || len(es) == 0 {
		return 0, nil
	}
	me := x.sealer.Name()
	var mine []replica.Entry
	for _, e := range es {
		// Its own entry, and for a removed add its own removal too: never
		// another machine's, which only that machine seals.
		if e.Stamp.Node != me || (e.Kind == replica.SetAdd && e.Deleted && e.Removed.Node != me) {
			continue
		}
		x.sealer.Seal(&e)
		mine = append(mine, e)
	}
	if len(mine) == 0 {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.repo.Adopt(mine)
}

// OnLegacy adds a hook told, by UseSeals, the live entries in this
// machine's name kept from before the feed knew where entries were made
// whose meaning may depend on who wrote them (not replica.AnyWriter). They
// stay unsealed (the other machines leave them out); the hook writes
// again, fresh, those this machine can tell are its own from what it
// holds itself. It runs after the feed's lock is let go, and may write.
// Add hooks before UseSeals.
func (s *Service) OnLegacy(fn func(legacy []replica.Entry)) {
	s.mu.Lock()
	s.onLegacy = append(s.onLegacy, fn)
	s.mu.Unlock()
}

// OnDropped sets what is told of each entry Apply leaves out because its
// seal doesn't hold (Verifier): the machine that sent it, why, and the
// entry. Called under the feed's lock: it must not wait, nor use the feed.
// Set it before the feed is used.
func (s *Service) OnDropped(fn func(peer string, why error, e replica.Entry)) {
	s.mu.Lock()
	s.dropped = fn
	s.mu.Unlock()
}

// Refetch has every other machine send everything again: for entries left
// out because their writer wasn't known here yet (replica.ErrUnknownWriter),
// once this machine learns a new member. What this machine has of each
// copy goes to nothing; the next batch from each starts over.
func (s *Service) Refetch() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.repo.Refetch()
}

// proven: e's stamp names the machine that wrote it, as far as this
// machine can tell: it is sealed (every seal kept was checked when it was
// taken in), or this machine wrote it itself, or seals aren't checked here.
func (s *Service) proven(e replica.Entry) bool {
	return e.Seal != nil || s.sealsNow().verifier == nil || e.Stamp.Node == s.me()
}

// me is this machine's name, as its clock stamps it ("": unknown).
func (s *Service) me() string {
	if sl := s.sealsNow().sealer; sl != nil {
		return sl.Name()
	}
	if n, ok := s.clk.(interface{ Node() string }); ok {
		return n.Node()
	}
	return ""
}

// OnChange adds fn to what is told, after a change was kept, which
// collections it touched: a write here or entries taken in from another
// machine (none after Reset: everything). The link wakes on it to send the
// change on; the shared records (services/records) reload on it, and the
// screens redraw. fn is called on the writer's goroutine, after the feed's
// lock is let go, but maybe while the writer holds locks of its own: it
// must not wait, and must not write to the feed. Add listeners before the
// feed is used.
func (s *Service) OnChange(fn func(collections []string)) {
	s.mu.Lock()
	s.changed = append(s.changed, fn)
	s.mu.Unlock()
}

// tell calls every listener with the collections es touched.
func tell(fns []func([]string), es []replica.Entry) {
	if len(fns) == 0 {
		return
	}
	c := collections(es)
	for _, fn := range fns {
		fn(c)
	}
}

// OnPeerReset sets what is told when a machine turns out to have a new
// copy of the feed (it lost its file, or reset it): it is sent everything
// again, and the link should push to it now. Set it before the feed is
// used.
func (s *Service) OnPeerReset(fn func(peer string)) {
	s.mu.Lock()
	s.peerReset = fn
	s.mu.Unlock()
}

// ResetReason is why this machine's feed was emptied (Reset). Hooks get
// it (OnReset): a machine's own records that were only in the feed may be
// carried into the new copy after ResetLeft or ResetRemoved, never after
// ResetStale.
type ResetReason string

const (
	// ResetLeft: this machine left the workspace.
	ResetLeft ResetReason = "left"
	// ResetRemoved: another machine removed this one from the workspace.
	ResetRemoved ResetReason = "removed"
	// ResetStale: the copy is one the workspace no longer takes: a machine
	// refused it (410: this machine was removed while out of reach).
	ResetStale ResetReason = "stale"
)

// OnBeforeReset adds a hook told, before Reset empties the feed, why it
// is about to. It runs while writes to the feed wait (a write here, or a
// batch from another machine), so what it reads (Get, List, Members) is
// the feed as it is emptied: the place to take what an OnReset hook
// carries into the new copy. It must not change the feed: a write, a
// batch, Collect or Forget from it returns ErrInResetHook. Every hook
// added is told, in the order added. Add them before the feed is used.
func (s *Service) OnBeforeReset(fn func(why ResetReason)) {
	s.mu.Lock()
	s.beforeResets = append(s.beforeResets, fn)
	s.mu.Unlock()
}

// OnResetKeep adds a hook asked, before Reset empties the feed, what to
// keep on it: puts and adds only, written as new writes of this machine
// in the same transaction that empties the feed, so a stop part way never
// leaves it empty of them. It runs as an OnBeforeReset hook does (after
// those), with the same rules: it may read the feed, not change it.
func (s *Service) OnResetKeep(fn func(why ResetReason) []Op) {
	s.mu.Lock()
	s.keeps = append(s.keeps, fn)
	s.mu.Unlock()
}

// OnReset adds a hook told, after Reset emptied the feed, why. It runs
// while readers (Get, List, Members) wait, so none sees the empty feed
// before every OnReset hook has written back what it carries (Put, Add);
// writes don't wait, and don't tell OnChange (Reset does, once, after).
// It must not read the feed: Get, List and Members from it return
// ErrInResetHook; what it needs comes from an OnBeforeReset hook. Neither
// hook may call Reset. Every hook added is told, in the order added.
// Add them before the feed is used.
func (s *Service) OnReset(fn func(why ResetReason)) {
	s.mu.Lock()
	s.resets = append(s.resets, fn)
	s.mu.Unlock()
}

// Reset empties this machine's feed and names it anew: every entry and
// everything known of other machines goes. The hook for this machine
// leaving a workspace (why says how), so nothing deleted in one workspace
// comes back in it later, and nothing of one workspace leaks into another.
//
// In order: the OnBeforeReset hooks, with writes waiting; then, with
// readers waiting too, the feed is emptied; writes go on again and the
// OnReset hooks run, readers still waiting and OnChange not told; then
// readers go on, and OnChange is told once with no collections:
// everything may have changed (also when emptying failed). One Reset runs
// at a time; another waits for it.
func (s *Service) Reset(why ResetReason) error {
	_, err := s.reset("", why)
	return err
}

// ResetEpoch is Reset, only if the feed's copy is still epoch: a refusal
// of a copy that was already replaced (a second 410 for it) doesn't empty
// the feed again, which would drop what was written since. reset says
// whether it did.
func (s *Service) ResetEpoch(epoch string, why ResetReason) (reset bool, err error) {
	return s.reset(epoch, why)
}

func (s *Service) reset(epoch string, why ResetReason) (bool, error) {
	if err := s.inHook(notResetting, resetInReset); err != nil {
		return false, err
	}
	s.resetMu.Lock()
	defer s.resetMu.Unlock()
	if epoch != "" && s.repo.Epoch() != epoch {
		return false, nil
	}
	s.mu.Lock()
	before := append([]func(ResetReason){}, s.beforeResets...)
	keeps := append([]func(ResetReason) []Op{}, s.keeps...)
	after := append([]func(ResetReason){}, s.resets...)
	fns := s.changed
	s.setPhase(beforeReset)
	for _, h := range before {
		h(why)
	}
	var keep []Op
	for _, h := range keeps {
		keep = append(keep, h(why)...)
	}
	s.gate.Lock()
	es, err := s.keepEntries(keep)
	if err == nil {
		err = s.repo.Reset(es)
	}
	if err == nil {
		s.reported = nil
	}
	s.setPhase(afterReset)
	s.mu.Unlock()
	if err == nil {
		for _, h := range after {
			h(why)
		}
	}
	s.gate.Unlock()
	s.setPhase(notResetting)
	// The hooks' writes didn't tell OnChange (a listener that reads would
	// have waited on the gate held for them): this covers them, and
	// whatever a failed reset may have left half done.
	for _, fn := range fns {
		fn(nil)
	}
	return err == nil, err
}

// keepEntries is what Reset keeps, as entries written here now, sealed
// and checked as a write is. Puts and adds only. s.mu held.
func (s *Service) keepEntries(ops []Op) ([]replica.Entry, error) {
	sealer := s.sealsNow().sealer
	var es []replica.Entry
	for _, op := range ops {
		var e replica.Entry
		switch op.kind {
		case opPut:
			b, err := marshal(op.value)
			if err != nil {
				return nil, err
			}
			e = replica.Entry{Kind: replica.Register, Collection: op.collection, Key: op.key, Stamp: s.clk.Now(), Value: b}
		case opAdd:
			e = replica.Entry{Kind: replica.SetAdd, Collection: op.collection, Key: op.key, Elem: op.elem, Stamp: s.clk.Now()}
		default:
			return nil, errors.New("feed: a reset keeps puts and adds only")
		}
		if sealer != nil {
			sealer.Seal(&e)
		}
		if err := replica.Check(e); err != nil {
			return nil, err
		}
		if err := checkClassified(e); err != nil {
			return nil, err
		}
		es = append(es, e)
	}
	return es, nil
}

// Close closes the feed's file.
func (s *Service) Close() error { return s.repo.Close() }

// ---- registers ---------------------------------------------------------------------------------

// Put sets the register (collection, key) to value (any JSON value) with a
// fresh timestamp: it wins over every write this machine has seen.
func (s *Service) Put(collection, key string, value any) error {
	b, err := marshal(value)
	if err != nil {
		return err
	}
	return s.write(func() ([]replica.Entry, error) {
		return []replica.Entry{{Kind: replica.Register, Collection: collection, Key: key, Stamp: s.clk.Now(), Value: b}}, nil
	})
}

// marshal is v as JSON without HTML escaping ("<" stays one byte), so
// replica.MaxValue counts what was written.
func marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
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
	if err := s.inHook(afterReset, readInOnReset); err != nil {
		return false, err
	}
	s.gate.RLock()
	defer s.gate.RUnlock()
	e, ok, err := s.repo.Register(collection, key)
	if err != nil || !ok || e.Deleted {
		return false, err
	}
	return true, json.Unmarshal(e.Value, out)
}

// List is every live register of a collection: key to value (JSON).
func (s *Service) List(collection string) (map[string]json.RawMessage, error) {
	if err := s.inHook(afterReset, readInOnReset); err != nil {
		return nil, err
	}
	s.gate.RLock()
	defer s.gate.RUnlock()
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

// Stamped is a register's value and when it was written. Proven: its
// stamp names the machine that wrote it (sealed, or written here), not
// only claims to.
type Stamped struct {
	Value  json.RawMessage
	Stamp  clock.Timestamp
	Proven bool
}

// ListStamped is List with when each register was written.
func (s *Service) ListStamped(collection string) (map[string]Stamped, error) {
	if err := s.inHook(afterReset, readInOnReset); err != nil {
		return nil, err
	}
	s.gate.RLock()
	defer s.gate.RUnlock()
	es, err := s.repo.Registers(collection)
	if err != nil {
		return nil, err
	}
	out := map[string]Stamped{}
	for _, e := range es {
		if !e.Deleted {
			out[e.Key] = Stamped{Value: e.Value, Stamp: e.Stamp, Proven: s.proven(e)}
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
	if err := s.inHook(afterReset, readInOnReset); err != nil {
		return nil, err
	}
	s.gate.RLock()
	defer s.gate.RUnlock()
	adds, err := s.repo.Adds(collection, key)
	if err != nil {
		return nil, err
	}
	return replica.Members(adds), nil
}

// Member is an element of a set with who added it: the machines (Node of
// each live add's stamp) whose adds keep it in, counted only where that is
// proven (sealed, or added here).
type Member struct {
	Elem string
	By   []string
}

// MembersBy is Members with who added each element, in the same order. A
// record that only one machine may write (a machine's own folder in a
// project) counts an element only when that machine added it.
func (s *Service) MembersBy(collection, key string) ([]Member, error) {
	if err := s.inHook(afterReset, readInOnReset); err != nil {
		return nil, err
	}
	s.gate.RLock()
	defer s.gate.RUnlock()
	adds, err := s.repo.Adds(collection, key)
	if err != nil {
		return nil, err
	}
	by := map[string][]string{}
	for _, a := range adds {
		if a.Kind == replica.SetAdd && !a.Deleted && s.proven(a) && !slices.Contains(by[a.Elem], a.Stamp.Node) {
			by[a.Elem] = append(by[a.Elem], a.Stamp.Node)
		}
	}
	elems := replica.Members(adds)
	out := make([]Member, len(elems))
	for i, e := range elems {
		out[i] = Member{Elem: e, By: by[e]}
	}
	return out, nil
}

// ---- several changes at once -------------------------------------------------------------------

// Op is one change for Do: PutOp, DeleteOp, AddOp or RemoveOp.
type Op struct {
	kind       opKind
	collection string
	key        string
	elem       string
	value      any
}

type opKind int

const (
	opPut opKind = iota + 1
	opDelete
	opAdd
	opRemove
)

// PutOp is Put as one change of a Do.
func PutOp(collection, key string, value any) Op {
	return Op{kind: opPut, collection: collection, key: key, value: value}
}

// DeleteOp is Delete as one change of a Do.
func DeleteOp(collection, key string) Op { return Op{kind: opDelete, collection: collection, key: key} }

// AddOp is Add as one change of a Do.
func AddOp(collection, key, elem string) Op {
	return Op{kind: opAdd, collection: collection, key: key, elem: elem}
}

// RemoveOp is Remove as one change of a Do. It marks the adds kept before
// the Do, not one made earlier in the same Do.
func RemoveOp(collection, key, elem string) Op {
	return Op{kind: opRemove, collection: collection, key: key, elem: elem}
}

// Do makes the changes ops at once: kept in one transaction, each with a
// later timestamp than the one before it (so elements added in one Do keep
// their order in Members), and told to OnChange once. Another machine may
// still take them in over two batches. Nothing is kept when one of them
// can't be.
func (s *Service) Do(ops ...Op) error {
	if len(ops) == 0 {
		return nil
	}
	values := make([][]byte, len(ops))
	for i, op := range ops {
		if op.kind == opPut {
			b, err := marshal(op.value)
			if err != nil {
				return err
			}
			values[i] = b
		}
	}
	return s.write(func() ([]replica.Entry, error) {
		var es []replica.Entry
		for i, op := range ops {
			switch op.kind {
			case opPut:
				es = append(es, replica.Entry{Kind: replica.Register, Collection: op.collection, Key: op.key, Stamp: s.clk.Now(), Value: values[i]})
			case opDelete:
				es = append(es, replica.Entry{Kind: replica.Register, Collection: op.collection, Key: op.key, Stamp: s.clk.Now(), Deleted: true})
			case opAdd:
				es = append(es, replica.Entry{Kind: replica.SetAdd, Collection: op.collection, Key: op.key, Elem: op.elem, Stamp: s.clk.Now()})
			case opRemove:
				adds, err := s.repo.Adds(op.collection, op.key)
				if err != nil {
					return nil, err
				}
				live := false
				for _, a := range adds {
					live = live || a.Elem == op.elem && !a.Deleted
				}
				if live {
					es = append(es, replica.Remove(adds, op.elem, s.clk.Now())...)
				}
			default:
				return nil, errors.New("feed: an empty Op")
			}
		}
		return es, nil
	})
}

// notify is OnChange, or nil while a Reset's OnReset hooks run: Reset
// tells it once they are done. Call with mu held.
func (s *Service) notify() []func([]string) {
	if p, _ := s.resetting(); p == afterReset {
		return nil
	}
	return s.changed
}

// write keeps the entries build returns, under the lock, and tells
// OnChange.
func (s *Service) write(build func() ([]replica.Entry, error)) error {
	if err := s.inHook(beforeReset, writeInBefore); err != nil {
		return err
	}
	s.mu.Lock()
	es, err := build()
	if err == nil {
		sealer := s.sealsNow().sealer
		for i := range es {
			if sealer != nil {
				sealer.Seal(&es[i])
			}
			if err = replica.Check(es[i]); err != nil {
				break
			}
			if err = checkClassified(es[i]); err != nil {
				break
			}
		}
	}
	n := 0
	if err == nil && len(es) > 0 {
		n, err = s.repo.Merge(es, nil)
	}
	fns := s.notify()
	s.mu.Unlock()
	if err == nil && n > 0 {
		tell(fns, es)
	}
	return err
}

// StrictKeys makes a write of a key on neither of replica's lists of who
// may write what (replica.Classified) fail, instead of being logged once.
// The records' tests set it, so a new key that isn't classified fails
// them wherever it is written from.
var StrictKeys atomic.Bool

var unclassified sync.Map // collection and first key part → logged

// checkClassified: a key written here must be on one of replica's lists
// (replica.AnyWriter); one that isn't counts as writer-matters, and is
// said once in the log for each collection and first part of its key.
func checkClassified(e replica.Entry) error {
	if replica.Classified(e.Collection, e.Key) {
		return nil
	}
	err := fmt.Errorf("the shared feed: %s %q is on neither of replica's lists of who may write what (AnyWriter, writerMatters)", e.Collection, e.Key)
	if StrictKeys.Load() {
		return err
	}
	part, _, _ := strings.Cut(e.Key, "/")
	if _, seen := unclassified.LoadOrStore(e.Collection+"\x00"+part, true); !seen {
		log.Printf("%v: it counts as writer-matters", err)
	}
	return nil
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
	// What this machine has of peer's copy, read first: a batch taken in
	// meanwhile only makes it more than said, never less.
	haveEpoch, have, err := s.repo.Received(peer)
	if err != nil {
		return Batch{}, err
	}
	acked, err := s.repo.Acked()
	if err != nil {
		return Batch{}, err
	}
	from := acked[peer]
	es, seqs, upto, err := s.repo.Since(from, BatchMax)
	if err != nil {
		return Batch{}, err
	}
	size := 0
	for i, e := range es {
		b, _ := json.Marshal(e) // the most it can take: the link sends it without HTML escapes
		if size += len(b); size > BatchBytes && i > 0 {
			es, upto = es[:i], seqs[i-1]
			break
		}
	}
	return Batch{Epoch: s.repo.Epoch(), From: from, Upto: upto, HaveEpoch: haveEpoch, Have: have, Entries: es}, nil
}

// Ack records peer's answer to a batch: the epoch and Seq of this
// machine's copy it has everything up to. Another epoch (it has nothing
// of this copy) starts it over from the beginning.
//
// A Seq past this machine's own last change means this copy went back in
// time (feed.db put back from a backup): its numbers since then were
// given again to other changes, which the others would take as already
// had. The copy gets a new epoch, and every machine is sent everything
// again.
func (s *Service) Ack(peer, epoch string, seq int64) error {
	if epoch != s.repo.Epoch() {
		return s.repo.SetAcked(peer, 0)
	}
	own, err := s.repo.Seq()
	if err != nil {
		return err
	}
	if seq > own {
		log.Printf("feed: %s has changes %d of this machine's feed, which has only %d: this feed went back in time; every machine gets it all again", peer, seq, own)
		return s.repo.NewEpoch()
	}
	return s.repo.SetAcked(peer, seq)
}

// Apply takes in a batch from peer and returns the Seq of peer's copy this
// machine now has everything up to: b.Upto when it was taken in. When the
// batch doesn't start where this machine is (b.From isn't what it has, or
// it has another epoch of peer's copy), nothing is taken in and the answer
// is what it has (0 for another epoch): the sender starts again from
// there.
//
// The answer may be more than b.Upto: the sender's copy went back in time
// (a backup put back) and this machine has changes it no longer has. The
// sender sees that in Ack and starts a new epoch.
//
// A batch saying peer has less of this machine's copy than it confirmed
// (it lost its file, or reset) has it sent everything again from what it
// has (OnPeerReset). A batch from a forgotten machine's copy is refused
// (ErrRetired).
func (s *Service) Apply(peer string, b Batch) (have int64, err error) {
	if len(b.Entries) > BatchMax {
		return 0, fmt.Errorf("%w: %d entries, at most %d", ErrBadBatch, len(b.Entries), BatchMax)
	}
	if b.Upto < b.From {
		return 0, fmt.Errorf("%w: up to %d, from %d", ErrBadBatch, b.Upto, b.From)
	}
	if err := s.inHook(beforeReset, writeInBefore); err != nil {
		return 0, err
	}
	s.mu.Lock()
	if retired, err := s.repo.Retired(b.Epoch); err != nil || retired {
		s.mu.Unlock()
		if err == nil {
			err = ErrRetired
		}
		return 0, err
	}
	epoch, seq, err := s.repo.Received(peer)
	if err != nil {
		s.mu.Unlock()
		return 0, err
	}
	var reset func(string) // told after the lock is let go, however Apply ends
	defer func() {
		if reset != nil {
			reset(peer)
		}
	}()
	// What peer has of this machine's copy (b.HaveEpoch, b.Have): another
	// epoch means it has none of this copy (it lost its file, or this one
	// is new); less than it last said means its copy went back. Either way
	// it is sent everything again from what it has. Less than it
	// confirmed, alone, is only a batch still on its way.
	own := s.repo.Epoch()
	acked, err := s.repo.Acked()
	if err != nil {
		s.mu.Unlock()
		return 0, err
	}
	has := b.Have
	if b.HaveEpoch != own {
		has = 0
	}
	last, said := s.reported[peer]
	if has < acked[peer] && (b.HaveEpoch != own || (said && has < last)) {
		if err := s.repo.SetAcked(peer, has); err != nil {
			s.mu.Unlock()
			return 0, err
		}
		reset = s.peerReset
	}
	if s.reported == nil {
		s.reported = map[string]int64{}
	}
	s.reported[peer] = has
	if epoch != b.Epoch {
		seq = 0
	}
	if b.From != 0 && b.From != seq {
		s.mu.Unlock()
		return seq, nil
	}
	for _, e := range b.Entries {
		if err := replica.Check(e); err != nil {
			s.mu.Unlock()
			return seq, fmt.Errorf("%w: %v", ErrBadBatch, err)
		}
	}
	// Each entry's seals are checked against the machines it names; one
	// that doesn't hold is left out, and told (OnDropped). The batch
	// still counts as taken in: an entry from a writer not known here
	// yet comes again when one is (Refetch), and the rest never will be
	// taken in.
	keep := b.Entries
	if v := s.sealsNow().verifier; v != nil {
		keep = make([]replica.Entry, 0, len(b.Entries))
		errs := v.Verify(b.Entries)
		for i, e := range b.Entries {
			if errs[i] != nil {
				if s.dropped != nil {
					s.dropped(peer, errs[i], e)
				}
				continue
			}
			keep = append(keep, e)
		}
	}
	// The clock moves only for entries taken in: a dropped entry's stamp
	// (forged, or from a machine not known here) says nothing of real
	// time.
	var latest clock.Timestamp
	for _, e := range keep {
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
	n, err := s.repo.Merge(keep, &repository.FeedSource{Peer: peer, Epoch: b.Epoch, Seq: b.Upto})
	fns := s.notify()
	s.mu.Unlock()
	if err != nil {
		return seq, err
	}
	if n > 0 {
		tell(fns, keep)
	}
	return b.Upto, nil
}

// Collect drops the tombstones every member has confirmed (members: the
// other machines of the workspace) that are at least TTL old. A member
// that never confirmed anything holds every tombstone back. It returns how
// many went.
func (s *Service) Collect(members []string) (int, error) {
	if err := s.inHook(beforeReset, writeInBefore); err != nil {
		return 0, err
	}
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
func (s *Service) Forget(peer string) error {
	if err := s.inHook(beforeReset, writeInBefore); err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.reported, peer)
	s.mu.Unlock()
	return s.repo.Forget(peer)
}
