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
// A removal is a record too (Removed set): the name, the CA that was
// removed, who removed it and when, signed like any record. It replaces the
// name's record and wins over every older one, so a copy of the list from a
// member that hasn't heard of the removal yet can't bring the machine back.
// Only a newer record written by another machine (a fresh join) can: a
// machine's own record never undoes its removal. Removals are kept for
// RemovedTTL and at most MaxRemoved of them (Prune), so the list doesn't
// only grow.
package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"

	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
)

// MaxMembers is the most members a list holds: the mesh has a link per
// pair, so it is meant for a handful of machines.
const MaxMembers = 32

// MaxAddresses is the most addresses a record carries.
const MaxAddresses = 8

// MaxRemoved is the most removals a list keeps; past it the oldest goes.
// They don't count against MaxMembers.
const MaxRemoved = 64

// Member is one machine of the workspace, as its writer recorded it.
type Member struct {
	Name          string   `json:"name"`
	CAFingerprint string   `json:"caFingerprint"` // SHA-256 of its CA, hex
	CA            string   `json:"ca"`            // its CA certificate (PEM)
	Addresses     []string `json:"addresses,omitempty"`
	// Removed: the machine was removed (or left): this record is the
	// removal, written and signed by whoever removed it (the machine itself
	// when it left). It carries no CA certificate and no addresses.
	Removed bool            `json:"removed,omitempty"`
	AddedBy string          `json:"addedBy"` // who wrote (and signed) this record
	Added   clock.Timestamp `json:"added"`   // when, on the writer's clock
	Sig     []byte          `json:"sig"`     // AddedBy's CA over Signed()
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
	// already kept stays.
	ErrOtherCA = errors.New("a member with this name has another CA")
	// ErrFull: the list holds MaxMembers already.
	ErrFull = errors.New("the member list is full")
	// ErrIncomplete: a record without a name, a CA, a writer or a time.
	ErrIncomplete = errors.New("the member record is incomplete")
)

// Check says whether a record is complete enough to keep.
func Check(m Member) error {
	if m.Removed {
		if m.Name == "" || m.CAFingerprint == "" || m.AddedBy == "" || m.Added.IsZero() || len(m.Sig) == 0 ||
			m.CA != "" || len(m.Addresses) > 0 {
			return ErrIncomplete
		}
		return nil
	}
	if m.Name == "" || m.CA == "" || m.CAFingerprint == "" || m.AddedBy == "" || m.Added.IsZero() || len(m.Sig) == 0 {
		return ErrIncomplete
	}
	if len(m.Addresses) > MaxAddresses {
		return ErrIncomplete
	}
	return nil
}

// Merge takes one record into the list. pinned is the CA fingerprint this
// machine pins for that name, when it is linked with it ("" when not): an
// added record that names another CA for a machine this one is linked with
// is refused, whoever wrote it. Otherwise a new name is added, and a record
// for a name already listed replaces the kept one when it was written later
// (by its Added timestamp; the HLC orders them the same way on every
// machine).
//
// Removals win: a removal replaces any older record for the name (pinned or
// not), and a kept removal is replaced only by a newer record that the
// machine itself didn't write. changed: the list is different now.
func Merge(list map[string]Member, in Member, pinned string) (changed bool, err error) {
	if err := Check(in); err != nil {
		return false, err
	}
	have, ok := list[in.Name]
	if ok && !have.Added.Before(in.Added) {
		if have.CAFingerprint != in.CAFingerprint && !in.Removed && !have.Removed {
			return false, ErrOtherCA // older, and about another machine
		}
		return false, nil // older or the same
	}
	switch {
	case in.Removed:
		if !ok {
			evictRemoved(list)
		}
		list[in.Name] = in
		return true, nil
	case pinned != "" && in.CAFingerprint != pinned:
		return false, ErrOtherCA
	case ok && have.Removed && in.AddedBy == in.Name:
		return false, nil // its own record doesn't undo its removal
	case !ok && live(list) >= MaxMembers:
		return false, ErrFull
	case ok && !have.Removed && have.CAFingerprint != in.CAFingerprint && pinned != "":
		return false, ErrOtherCA
	}
	// New, newer, or newer than its removal and written by another
	// machine (a fresh join). Not linked here, a newer record with another
	// CA wins too: the machine was set up again and added again.
	if ok && have.Removed && live(list) >= MaxMembers {
		return false, ErrFull
	}
	list[in.Name] = in
	return true, nil
}

// live counts the members that weren't removed.
func live(list map[string]Member) int {
	n := 0
	for _, m := range list {
		if !m.Removed {
			n++
		}
	}
	return n
}

// evictRemoved makes room for one more removal: the oldest goes when
// MaxRemoved are kept.
func evictRemoved(list map[string]Member) {
	var oldest *Member
	n := 0
	for _, m := range list {
		if !m.Removed {
			continue
		}
		n++
		if oldest == nil || m.Added.Before(oldest.Added) {
			m := m
			oldest = &m
		}
	}
	if n >= MaxRemoved && oldest != nil {
		delete(list, oldest.Name)
	}
}

// Prune drops the removals written before horizon (RemovedTTL ago): by
// then every member has had time to hear of them. changed: something went.
func Prune(list map[string]Member, horizon clock.Timestamp) (changed bool) {
	for n, m := range list {
		if m.Removed && m.Added.Before(horizon) {
			delete(list, n)
			changed = true
		}
	}
	return changed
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

// Live is the members that weren't removed, by name.
func Live(list map[string]Member) []Member {
	out := []Member{}
	for _, m := range Sorted(list) {
		if !m.Removed {
			out = append(out, m)
		}
	}
	return out
}

// Sorted is the list by name, removals included.
func Sorted(list map[string]Member) []Member {
	out := make([]Member, 0, len(list))
	for _, m := range list {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
