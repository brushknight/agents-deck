// Package replica is the shared feed's merge rules: how two machines that
// changed the same shared state while apart end up with the same state,
// whatever order the changes reach them in.
//
// The feed is a set of entries. Each entry is either
//
//   - a register (Register): one value under a key, last writer wins. The
//     entry with the later HLC timestamp (domain/clock) is kept; a removed
//     register stays as a tombstone (Deleted) so an older write arriving
//     late can't bring it back; or
//   - one add of an element to a set (SetAdd): add wins. Every add is its
//     own entry, named by the timestamp it was made with (its tag). A
//     remove marks the adds it has seen as Deleted, never the ones it
//     hasn't: so an add made on another machine at the same time as a
//     remove survives it, and the element stays in the set.
//
// Merge is commutative, associative and idempotent: a machine can take in
// the same entry twice, or entries in any order, or entries relayed by a
// third machine, and the result is the same. That is what lets the feed
// heal after a partition with nothing but "send what the other side hasn't
// acknowledged".
//
// Tombstones are kept until every member of the workspace has seen them,
// and at least TombstoneTTL (Collectable).
package replica

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
)

// Kind is what an entry is.
type Kind string

const (
	Register Kind = "register" // last writer wins
	SetAdd   Kind = "add"      // one add to an add-wins set
)

// Limits on one entry. A batch from another machine with an entry past
// them is refused whole.
const (
	MaxName  = 256      // bytes in Collection, Key and Elem
	MaxValue = 64 << 10 // bytes of a register's value (JSON)
)

// TombstoneTTL is the least time a tombstone is kept, even once every
// member has seen it (brief section 2: "at least 30 days").
const TombstoneTTL = 30 * 24 * time.Hour

// Entry is one row of the feed: what is stored, sent between machines and
// merged. Its JSON is what goes on the wire (POST /node/v1/feed).
type Entry struct {
	Kind       Kind   `json:"kind"`
	Collection string `json:"coll"`           // what the state is about: "project", "link", "setting"...
	Key        string `json:"key"`            // register: its key; set: the set's name
	Elem       string `json:"elem,omitempty"` // set only: the element added
	// Stamp is when it was written: for a register, the write; for an add,
	// the add, which is also its tag (part of its identity).
	Stamp clock.Timestamp `json:"ts"`
	// Value is a register's value, any JSON; none once it is deleted.
	Value json.RawMessage `json:"value,omitempty"`
	// Deleted: a removed register, or an add a remove has seen. A
	// tombstone.
	Deleted bool `json:"deleted,omitempty"`
	// Removed is when an add was removed (the remove's timestamp; the
	// latest when several removes saw it). Zero for registers: their Stamp
	// is the removal.
	Removed clock.Timestamp `json:"removed,omitzero"`
	// Seal proves Stamp.Node wrote it; RmSeal, for a removed add, that
	// Removed.Node removed it (seal.go). None on an entry written by a
	// machine with no seal of its own yet (not in a workspace), or kept
	// from before entries were sealed.
	Seal   *Seal `json:"seal,omitempty"`
	RmSeal *Seal `json:"rmSeal,omitempty"`
}

// ID names an entry: two entries with the same ID are versions of one
// another and merge. A register is named by its collection and key; an add
// also by its element and tag.
type ID struct {
	Kind       Kind
	Collection string
	Key        string
	Elem       string
	Tag        clock.Timestamp // adds only
}

// ID is e's identity.
func (e Entry) ID() ID {
	id := ID{Kind: e.Kind, Collection: e.Collection, Key: e.Key}
	if e.Kind == SetAdd {
		id.Elem, id.Tag = e.Elem, e.Stamp
	}
	return id
}

// Last is the latest timestamp in e: its stamp, or the removal of an add.
func (e Entry) Last() clock.Timestamp {
	if e.Stamp.Before(e.Removed) {
		return e.Removed
	}
	return e.Stamp
}

// DeletedAt is when a tombstone was made (zero for a live entry).
func (e Entry) DeletedAt() time.Time {
	switch {
	case !e.Deleted:
		return time.Time{}
	case e.Kind == SetAdd:
		return e.Removed.Time()
	}
	return e.Stamp.Time()
}

// Errors from Check.
var ErrBadEntry = errors.New("replica: bad entry")

// Check says whether an entry is one this version can merge: a known kind,
// names and value within the limits, a timestamp, nothing that belongs to
// the other kind.
func Check(e Entry) error {
	bad := func(why string) error {
		return fmt.Errorf("%w: %s %q/%q: %s", ErrBadEntry, e.Kind, e.Collection, e.Key, why)
	}
	for _, n := range []string{e.Collection, e.Key, e.Elem} {
		if len(n) > MaxName || !utf8.ValidString(n) {
			return bad("a name too long or not UTF-8")
		}
	}
	switch {
	case e.Collection == "" || e.Key == "":
		return bad("no collection or key")
	case e.Stamp.IsZero() || e.Stamp.Node == "":
		return bad("no timestamp")
	case ValueSize(e.Value) > MaxValue:
		return bad(fmt.Sprintf("a value over %d bytes", MaxValue))
	case len(e.Value) > 0 && !json.Valid(e.Value):
		return bad("a value that isn't JSON")
	case !checkSeal(e.Seal) || !checkSeal(e.RmSeal):
		return bad("a seal of the wrong size")
	case e.RmSeal != nil && (e.Kind != SetAdd || !e.Deleted):
		return bad("a removal seal on an entry that isn't a removed add")
	}
	switch e.Kind {
	case Register:
		if e.Elem != "" || !e.Removed.IsZero() {
			return bad("a register with an element or a removal")
		}
		if e.Deleted && len(e.Value) > 0 {
			return bad("a deleted register with a value")
		}
		if !e.Deleted && len(e.Value) == 0 {
			return bad("a live register with no value")
		}
	case SetAdd:
		if e.Elem == "" || len(e.Value) > 0 {
			return bad("an add without an element, or with a value")
		}
		if e.Deleted != !e.Removed.IsZero() {
			return bad("an add deleted without a removal, or the other way")
		}
	default:
		return bad("an unknown kind")
	}
	return nil
}

// ValueSize is how long a JSON value is with the escapes Go's encoder may
// add for HTML ("\u003c" for "<", and ">", "&", U+2028, U+2029) taken as
// the characters they stand for. The same value counts the same whether it
// was sent escaped or not, so a value one machine accepted is never over
// MaxValue on another.
func ValueSize(v []byte) int {
	n := len(v)
	for i := 0; i+1 < len(v); i++ {
		if v[i] != '\\' {
			continue
		}
		if v[i+1] == 'u' && i+6 <= len(v) {
			switch string(v[i+2 : i+6]) {
			case "003c", "003e", "0026", "003C", "003E":
				n -= 5 // six bytes for one
			case "2028", "2029":
				n -= 3 // six bytes for three
			}
			i += 5
			continue
		}
		i++ // a two-byte escape: \" \\ \n...
	}
	return n
}

// Rules numbers how entries merge, raised with each change to it: 1, the
// later stamp wins; 2, map tiles rank first (RankBy); 3, entries carry
// their writer's seal, and a sealed copy of a write replaces an unsealed
// one. Copies merged under
// older rules may each hold another winner and never send it again: a
// feed kept under older rules is sent to every machine again, and takes
// every machine's in again, once (feed.New).
const Rules = 3

// Ranker ranks the writes of a collection's registers: the higher rank
// wins before the stamps are compared (RankBy).
type Ranker func(Entry) int

var rankers = map[string]Ranker{}

// RankBy sets how the registers of collection rank (call it at init, before
// any merge). A rank must come from the entry alone (its key, value, stamp
// and Deleted), so every machine ranks a write the same and the copies
// still end up the same: merging stays order-free and idempotent, since
// (rank, stamp) is a total order. The agent map uses it so a spot the map
// placed by itself never replaces one placed by hand (services/records).
func RankBy(collection string, r Ranker) { rankers[collection] = r }

func rank(e Entry) int {
	if r := rankers[e.Collection]; r != nil {
		return r(e)
	}
	return 0
}

// Merge is what a machine keeps of an entry it had (have; nil: none) and
// the same entry from elsewhere (in). changed says whether that differs
// from have. The two must share an ID.
//
// Registers: the higher rank wins (RankBy; 0 in a collection without one),
// then the later stamp (ties can't happen between different writes: the
// stamp names the machine, and one machine never makes the same stamp
// twice). Adds: deleted once either side saw a remove, with the later
// removal time and its seal.
//
// The same write sealed, against one kept without a seal (from before
// entries were sealed), takes the seal: copies end up sealed.
func Merge(have *Entry, in Entry) (out Entry, changed bool) {
	if have == nil {
		return in, true
	}
	switch in.Kind {
	case SetAdd:
		out = *have
		if out.Seal == nil && in.Seal != nil {
			out.Seal = in.Seal
		}
		if in.Deleted {
			out.Deleted = true
			switch {
			case out.Removed.Before(in.Removed):
				out.Removed, out.RmSeal = in.Removed, in.RmSeal
			case out.Removed == in.Removed && out.RmSeal == nil:
				out.RmSeal = in.RmSeal
			}
		}
		return out, out.Deleted != have.Deleted || out.Removed != have.Removed ||
			(out.Seal != nil) != (have.Seal != nil) || (out.RmSeal != nil) != (have.RmSeal != nil)
	default:
		if rh, ri := rank(*have), rank(in); rh != ri {
			if ri > rh {
				return in, true
			}
			return *have, false
		}
		if have.Stamp.Before(in.Stamp) {
			return in, true
		}
		if have.Stamp == in.Stamp && have.Seal == nil && in.Seal != nil {
			return in, true
		}
		return *have, false
	}
}

// Members is the elements of one set, from its adds: an element is in
// while at least one of its adds isn't deleted. Each element once, in the
// order of its first live add.
func Members(adds []Entry) []string {
	first := map[string]clock.Timestamp{}
	for _, a := range adds {
		if a.Kind != SetAdd || a.Deleted {
			continue
		}
		if t, ok := first[a.Elem]; !ok || a.Stamp.Before(t) {
			first[a.Elem] = a.Stamp
		}
	}
	out := make([]string, 0, len(first))
	for e := range first {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if c := first[out[i]].Compare(first[out[j]]); c != 0 {
			return c < 0
		}
		return out[i] < out[j]
	})
	return out
}

// Remove is the change a remove of elem makes to the adds this machine
// has of one set: each live add of elem, marked deleted at stamp. Adds
// this machine hasn't seen are not touched: they win.
func Remove(adds []Entry, elem string, stamp clock.Timestamp) []Entry {
	var out []Entry
	for _, a := range adds {
		if a.Kind == SetAdd && a.Elem == elem && !a.Deleted {
			a.Deleted, a.Removed = true, stamp
			out = append(out, a)
		}
	}
	return out
}

// Collectable says whether a tombstone may go for good: every member has
// seen it (seenByAll) and it is older than ttl (TombstoneTTL on a deck).
// Live entries never go.
func Collectable(e Entry, seenByAll bool, now time.Time, ttl time.Duration) bool {
	return e.Deleted && seenByAll && now.Sub(e.DeletedAt()) >= ttl
}

// Who may write what: every key of the shared feed in use is in one of
// two lists, by collection and key (an exact key, a prefix "…/" or a
// suffix "/…"). AnyWriter is the keys whose meaning doesn't depend on
// which machine wrote them; WriterMatters the keys whose do (a machine's
// own folders, its tiles' rank, rules that decide where agents go). A key
// in neither list counts as writer-matters: never vouched for by a machine
// that didn't write it for sure. A new key goes in one of them (the
// records' tests fail until it does).
var (
	anyWriter = []KeyRule{
		{"project", "/name"}, {"project", "/tool"}, {"project", "/account"}, {"project", "/hat"},
		{"project", "/made"}, {"project", "/tags"}, {"project", "alias/"},
		{"link", "pairs"},
	}
	writerMatters = []KeyRule{
		{"project", "/folders"},
		{"map", "spot/"}, {"map", "view"},
		{"setting", "onAway"}, {"setting", "startOn"}, {"setting", "startByTag/"},
	}
)

// KeyRule is a collection and a key pattern: "/x" a suffix, "x/" a prefix,
// otherwise the exact key.
type KeyRule struct{ Collection, Key string }

func (r KeyRule) match(coll, key string) bool {
	switch {
	case coll != r.Collection:
		return false
	case strings.HasPrefix(r.Key, "/"):
		return strings.HasSuffix(key, r.Key)
	case strings.HasSuffix(r.Key, "/"):
		return strings.HasPrefix(key, r.Key)
	}
	return key == r.Key
}

func inRules(rules []KeyRule, coll, key string) bool {
	for _, r := range rules {
		if r.match(coll, key) {
			return true
		}
	}
	return false
}

// AnyWriter says whether an entry means the same whoever wrote it, so a
// machine may vouch for one in its name it didn't make for sure (a
// project's name, its tags, a link). Everything else, listed as
// WriterMatters or not listed at all, may not.
func AnyWriter(e Entry) bool {
	return inRules(anyWriter, e.Collection, e.Key) && !inRules(writerMatters, e.Collection, e.Key)
}

// Classified says whether a collection's key is in one of the two lists
// (AnyWriter or writer-matters).
func Classified(collection, key string) bool {
	return inRules(anyWriter, collection, key) || inRules(writerMatters, collection, key)
}
