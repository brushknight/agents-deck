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
	// already kept stays.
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

// Merge takes one record into the list. pinned is the CA fingerprint this
// machine pins for that name, when it is linked with it ("" when not): a
// record that names another CA for a machine this one is linked with is
// refused, whoever wrote it. Otherwise a new name is added, and a record for
// a name already listed replaces the kept one when it was written later (by
// its Added timestamp; the HLC orders them the same way on every machine).
// changed: the list is different now.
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
	case have.CAFingerprint != in.CAFingerprint && pinned == "" && have.Added.Before(in.Added):
		// Not linked here: the later record wins (the machine was set up
		// again with a new CA and added again).
		list[in.Name] = in
		return true, nil
	case have.CAFingerprint != in.CAFingerprint:
		return false, ErrOtherCA
	case have.Added.Before(in.Added):
		list[in.Name] = in
		return true, nil
	}
	return false, nil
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
