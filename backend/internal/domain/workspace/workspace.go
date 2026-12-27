// Package workspace holds the rules for the member list of a workspace
// (multi-node): which machines are members, who added each one, and how two
// copies of the list merge.
//
// Every machine keeps its own copy and sends it to the machines it is
// linked with. Each record is signed by the machine that wrote it (its
// AddedBy): the machine that took the member in, or the member itself for
// its own record. A copy that arrives is merged record by record, and only
// records whose writer this machine can check are taken (the adapter checks
// the signature against the writer's CA; this package says which records
// win).
//
// Removal comes later (P4: remove wins). Here a record is only added or
// replaced.
package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
)

// MaxMembers is the most members a list holds: the mesh has a link per
// pair, so it is meant for a handful of machines.
const MaxMembers = 32

// MaxAddresses is the most addresses a record carries.
const MaxAddresses = 8

// Member is one machine of the workspace, as its writer recorded it.
type Member struct {
	Name          string          `json:"name"`
	CAFingerprint string          `json:"caFingerprint"` // SHA-256 of its CA, hex
	CA            string          `json:"ca"`            // its CA certificate (PEM)
	Addresses     []string        `json:"addresses,omitempty"`
	AddedBy       string          `json:"addedBy"` // who wrote (and signed) this record
	Added         clock.Timestamp `json:"added"`   // when, on the writer's clock
	Sig           []byte          `json:"sig"`     // AddedBy's CA over Signed()
}

// Signed is what the writer signs: the record without its signature, in a
// fixed order (the struct's), so every machine reads the same bytes.
func (m Member) Signed() []byte {
	m.Sig = nil
	b, _ := json.Marshal(m)
	return b
}

// Errors a record can be refused with.
var (
	// ErrOtherCA: the name is a member already, with another CA. The record
	// already kept stays: a record never changes a name's CA.
	ErrOtherCA = errors.New("a member with this name has another CA")
	// ErrFull: the list holds MaxMembers already.
	ErrFull = errors.New("the member list is full")
	// ErrIncomplete: a record without a name, a CA, a writer or a time.
	ErrIncomplete = errors.New("the member record is incomplete")
)

// Check says whether a record is complete enough to keep.
func Check(m Member) error {
	if m.Name == "" || m.CA == "" || m.CAFingerprint == "" || m.AddedBy == "" || m.Added.IsZero() || len(m.Sig) == 0 {
		return ErrIncomplete
	}
	if len(m.Addresses) > MaxAddresses {
		return ErrIncomplete
	}
	return nil
}

// Self is whether a record was written by the member itself.
func (m Member) Self() bool { return m.AddedBy == m.Name }

// TooNew: the record says it was written further ahead of now than any
// clock may be (clock.MaxAhead). Refused: a record from the future would
// win every merge until real time caught up.
func TooNew(m Member, now time.Time) bool {
	return m.Added.Time().After(now.Add(clock.MaxAhead))
}

// Merge takes one record into the list. pinned is the CA fingerprint this
// machine pins for that name, when it is linked with it ("" when not): a
// record that names another CA for a machine this one is linked with is
// refused, whoever wrote it. Otherwise a new name is added. A record that
// names another CA than the one listed for that name is refused too
// (ErrOtherCA). For a name already listed, the member's own record wins over anyone else's (so every
// machine linked with it ends up with the same one); between two records of
// the same kind, the later one wins (by its Added timestamp; the HLC orders
// them the same way on every machine). changed: the list is different now.
func Merge(list map[string]Member, in Member, pinned string) (changed bool, err error) {
	if err := Check(in); err != nil {
		return false, err
	}
	if pinned != "" && in.CAFingerprint != pinned {
		return false, ErrOtherCA
	}
	have, ok := list[in.Name]
	switch {
	case !ok && len(list) >= MaxMembers:
		return false, ErrFull
	case !ok:
		list[in.Name] = in
		return true, nil
	case have.Self() && !in.Self() && have.CAFingerprint == in.CAFingerprint:
		return false, nil
	case in.Self() && !have.Self() && have.CAFingerprint == in.CAFingerprint:
		list[in.Name] = in
		return true, nil
	case have.CAFingerprint != in.CAFingerprint:
		// A record never changes a name's CA, linked or not, whoever wrote
		// it: the first one kept stays. Otherwise any member could take
		// over a name this machine isn't linked with.
		return false, ErrOtherCA
	case have.Added.Before(in.Added):
		list[in.Name] = in
		return true, nil
	}
	return false, nil
}

// Evict makes room for one record: it drops the oldest record whose name
// keep doesn't hold (machines this one is linked with, and itself, are
// kept). false: nothing could go.
func Evict(list map[string]Member, keep func(name string) bool) bool {
	victim := ""
	for n, m := range list {
		if keep(n) {
			continue
		}
		if victim == "" || m.Added.Before(list[victim].Added) {
			victim = n
		}
	}
	if victim == "" {
		return false
	}
	delete(list, victim)
	return true
}

// Digest is a short fingerprint of the whole list, the same on every
// machine that holds the same records: two machines whose digests match
// have nothing to send each other.
func Digest(list map[string]Member) string {
	names := make([]string, 0, len(list))
	for n := range list {
		names = append(names, n)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		h.Write(list[n].Signed())
		h.Write(list[n].Sig)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// Sorted is the list by name.
func Sorted(list map[string]Member) []Member {
	out := make([]Member, 0, len(list))
	for _, m := range list {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
