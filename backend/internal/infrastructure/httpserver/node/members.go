package node

// The member list: every machine of the workspace, signed by whoever added
// it (domain/workspace holds the merge rules).
//
// Protocol decisions:
//
//   - Each machine keeps its own copy, members.json next to machines.json.
//     It holds a record per member: name, CA, addresses, who wrote the
//     record and when (HLC). The writer signs the record with its CA key
//     (pki.Sign, purpose member/v1). A machine writes its own record when it
//     first joins or is joined, and a record for every machine it takes in
//     (a join with a code, or with an introduction token).
//   - The list travels on the link: after a heartbeat, a machine sends its
//     whole list (POST /node/v1/members) when it changed since it last sent
//     it, or, at most once per MembersResendEvery, when the other machine
//     answered with a different digest (it couldn't check some records yet).
//     The answer is the receiver's digest after the merge.
//   - A record is taken only when this machine can check its signature: the
//     writer is this machine or a machine it is linked with (machines.json,
//     CA pinned). The rest is skipped and comes again once this machine is
//     linked with the writer. A record that names another CA for a machine
//     this one is linked with is refused, whoever signed it.
//   - A removal is a record too (removal.go): it is taken only from a
//     writer with admin scope here, or from the removed machine itself.
//   - The list says who is a member; trust stays pairwise. Being in the list
//     gives a machine no access anywhere: only a node certificate does, from
//     a join with a code or an introduction token (introduce.go).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/workspace"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// MembersResendEvery is how often a list goes again to a machine whose
// digest differs from this one's, though nothing changed here. Tunable.
var MembersResendEvery = time.Minute

const membersFile = "members.json"

// workspaceState is the member list's and the introductions' part of the
// Manager (introduce.go).
type workspaceState struct {
	wmu     sync.Mutex
	members map[string]workspace.Member // nil: not read yet
	// notes: what this machine saw about the listed names, kept in
	// members.json with them (MemberNote); nil: not read yet.
	notes map[string]MemberNote
	// conflictAt: when a record refused for another CA was last audited,
	// by name and writer (memberConflict).
	conflictAt map[string]time.Time
	// refetchAt: when a record last had the feed asked for again, by name
	// (take).
	refetchAt map[string]time.Time
	sent      map[string]membersSent // machine → what this machine last sent it
	intros    *introFile             // nil: not read yet (introduce.go)
	wake      chan struct{}          // a new token to use (introduce.go)
	// removing: applyRemovals runs (removal.go).
	removing sync.Mutex
	// OnLeft runs when this machine leaves the workspace or is removed
	// (removal.go, onLeft); nil: nothing.
	OnLeft func(why string)
	// leftSt is left.json (removal.go), read once (leftRead).
	leftSt   leftState
	leftRead bool
	leftDone bool // it left since it started (left.json may not be written)
	// leaveStop: a test stops leaving at a step, as a crash would (stopAt).
	leaveStop func(step string) bool
}

// membersSent: the digest last sent to a machine, when, and the digest it
// answered with.
type membersSent struct {
	digest, answered string
	at               time.Time
}

func (m *Manager) stateDir() string { return filepath.Dir(m.Path) }

// errNoDir: the manager has no data folder (Dir, or Path for the member
// files), so nothing is written: never into the working folder.
var errNoDir = errors.New("no data folder for the machines' files")

// errNotRead: a state file couldn't be read now, so it isn't saved over.
var errNotRead = errors.New("the file can't be read now, so it is left as it is")

// loadMembers reads members.json once. A file that doesn't parse is set
// aside and the list starts empty (the other machines send theirs again).
// One that can't be read now (too many open files) is not a broken file:
// the list is empty for this call only, nothing is kept in memory, the
// file is never saved over (saveMembers refuses), and the next call reads
// it again; as machines.json. wmu held.
func (m *Manager) loadMembers() map[string]workspace.Member {
	if m.members != nil {
		return m.members
	}
	var f struct {
		Members map[string]workspace.Member `json:"members"`
		Notes   map[string]MemberNote       `json:"notes"`
	}
	err := filestore.ReadJSONKeep(filepath.Join(m.stateDir(), membersFile), &f)
	var bad *filestore.BadError
	if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.As(err, &bad) {
		log.Printf("node: %s can't be read now, so it is left as it is: %v", membersFile, briefErr(err))
		if m.notes == nil {
			m.notes = map[string]MemberNote{}
		}
		return map[string]workspace.Member{}
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("node: %s: %v", membersFile, briefErr(err))
	}
	if f.Members == nil {
		f.Members = map[string]workspace.Member{}
	}
	if f.Notes == nil {
		f.Notes = map[string]MemberNote{}
	}
	m.members, m.notes = f.Members, f.Notes
	return m.members
}

// saveMembers writes members.json whole, with the notes of the names it
// lists (a note for a name no longer listed goes). wmu held.
func (m *Manager) saveMembers() error {
	if m.loadMembers(); m.members == nil {
		return errNotRead
	}
	for name, n := range m.notes {
		if _, ok := m.members[name]; !ok || n.empty() {
			delete(m.notes, name)
		}
	}
	if m.Path == "" {
		return errNoDir
	}
	b, err := json.MarshalIndent(map[string]any{"members": m.members, "notes": m.notes}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(m.stateDir(), 0o700); err != nil {
		return err
	}
	return filestore.Write(filepath.Join(m.stateDir(), membersFile), b)
}

// Members is the member list, by name: this machine and every other member
// it knows of, linked here or not yet. Removed machines aren't in it.
func (m *Manager) Members() []workspace.Member {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	return workspace.Live(m.loadMembers())
}

// Removals is the removals the list keeps, by name.
func (m *Manager) Removals() []workspace.Member {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	var out []workspace.Member
	for _, r := range workspace.Sorted(m.loadMembers()) {
		if r.Removed {
			out = append(out, r)
		}
	}
	return out
}

// record writes and signs a record about a machine, by this machine.
// fresh: this machine took it in with a join code (workspace.Undoes).
func (m *Manager) record(name, caPEM string, addresses []string, fresh bool) (workspace.Member, error) {
	ca, err := parseCert([]byte(caPEM))
	if err != nil {
		return workspace.Member{}, fmt.Errorf("%s's CA: %w", name, err)
	}
	r := workspace.Member{Name: name, CAFingerprint: pki.Fingerprint(ca.Raw), CA: caPEM,
		Addresses: cleanAddresses(addresses), Fresh: fresh, AddedBy: m.Name, Added: m.HLC().Now()}
	if r.Sig, err = m.CA.Sign(pki.PurposeMember, r.Signed()); err != nil {
		return workspace.Member{}, err
	}
	return r, nil
}

// announced is where this machine says it listens.
func (m *Manager) announced() []string {
	if m.Announce == nil {
		return nil
	}
	return cleanAddresses(m.Announce())
}

// addMember writes a record about a machine (this one, or one it took in)
// and keeps it.
func (m *Manager) addMember(name, caPEM string, addresses []string, fresh bool) (workspace.Member, error) {
	r, err := m.record(name, caPEM, addresses, fresh)
	if err != nil {
		return r, err
	}
	_, err = m.takeMember(r)
	return r, err
}

// ensureSelf keeps this machine's own record in the list, once it is in a
// workspace.
func (m *Manager) ensureSelf() {
	m.wmu.Lock()
	_, ok := m.loadMembers()[m.Name]
	m.wmu.Unlock()
	if ok {
		return
	}
	if _, err := m.addMember(m.Name, string(m.CA.PEM), m.announced(), false); err != nil {
		log.Printf("node: this machine's member record not kept: %v", briefErr(err))
	}
}

// takeMember merges one record, after checking its signature against its
// writer's CA: this machine's own, or the CA pinned for a machine it is
// linked with. A writer this machine isn't linked with: errUnknownWriter.
// A removal also needs a writer with admin scope here, or the removed
// machine itself (it left): else errNotAdmin.
func (m *Manager) takeMember(r workspace.Member) (bool, error) { return m.take(r, false) }

// errRemovedHere: the list holds a removal of the machine a record is for
// (take with unlessRemoved).
var errRemovedHere = errors.New("removed from the workspace")

// take is takeMember; unlessRemoved refuses the record while the list
// holds a removal of its name, checked under the same lock as the write.
func (m *Manager) take(r workspace.Member, unlessRemoved bool) (bool, error) {
	if err := workspace.Check(r); err != nil {
		return false, err
	}
	if err := devices.ValidName(r.Name); err != nil {
		return false, err
	}
	if workspace.TooNew(r, m.clock()) {
		return false, errTooNew
	}
	writer := m.CA.Cert
	if r.AddedBy != m.Name {
		x, ok := m.Get(r.AddedBy)
		if !ok {
			return false, errUnknownWriter
		}
		if writer, _ = parseCert([]byte(x.CA)); writer == nil {
			return false, errUnknownWriter
		}
	}
	if err := pki.Verify(writer, pki.PurposeMember, r.Signed(), r.Sig); err != nil {
		return false, err
	}
	if r.Removed {
		return m.takeRemoval(r)
	}
	ca, err := parseCert([]byte(r.CA))
	if err != nil || !ca.IsCA || pki.Fingerprint(ca.Raw) != r.CAFingerprint {
		return false, errors.New("the record's CA doesn't match its fingerprint")
	}
	pinned := ""
	if r.Name == m.Name {
		pinned = m.CA.Fingerprint()
	} else if x, ok := m.Get(r.Name); ok {
		pinned = x.CAFingerprint
	}
	linked := map[string]bool{m.Name: true}
	for _, x := range m.List() {
		linked[x.Name] = true
	}
	changed, newCA, err := m.merge(r, pinned, linked, unlessRemoved)
	if newCA && m.Feed != nil {
		// A member this machine isn't linked with, new here or with another
		// CA: its shared feed entries, relayed by the others, are checked
		// against that CA now (feedCAs), so the feed is sent again from
		// every machine, as when a machine joins (put). After wmu: the feed
		// reads the members under its own lock.
		if rerr := m.Feed.Refetch(); rerr != nil {
			log.Printf("node: the shared feed isn't asked for again after %s's record came in: %v", r.Name, rerr)
		}
	}
	return changed, err
}

// merge is take's write, under wmu. newCA: the record gives a machine that
// isn't linked here a CA the list didn't have for it.
func (m *Manager) merge(r workspace.Member, pinned string, linked map[string]bool, unlessRemoved bool) (changed, newCA bool, err error) {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	list := m.loadMembers()
	have, had := list[r.Name]
	if unlessRemoved && had && have.Removed {
		return false, false, errRemovedHere
	}
	changed, err = workspace.Merge(list, r, pinned)
	if errors.Is(err, workspace.ErrFull) && workspace.Evict(list, func(n string) bool { return linked[n] }) {
		// A full list never refuses a record: a member that isn't linked
		// here goes (it comes back with its introduction or its own record).
		changed, err = workspace.Merge(list, r, pinned)
	}
	if errors.Is(err, workspace.ErrOtherCA) {
		m.memberConflict(r)
		if !linked[r.Name] {
			m.disputed(r.Name)
		}
	}
	if err != nil || !changed {
		return false, false, err
	}
	if had && have.Removed {
		// What it had here when it was removed; the removal's own word
		// only when nothing was known here then.
		was := m.notes[r.Name].RemovedWith
		if was == "" {
			was = have.CAFingerprint
		}
		if was != r.CAFingerprint {
			m.returnedOtherCA(r, was)
		}
	}
	if err := m.saveMembers(); err != nil {
		log.Printf("node: %s not saved: %v", membersFile, briefErr(err))
	}
	newCA = !linked[r.Name] && (!had || have.Removed || have.CA != list[r.Name].CA)
	if newCA {
		// At most one ask per name every RefetchEvery: a member sending
		// records that come and go can't make every machine send its whole
		// feed over and over.
		now := m.clock()
		if last, ok := m.refetchAt[r.Name]; ok && now.Sub(last) < RefetchEvery {
			newCA = false
		} else {
			if m.refetchAt == nil || len(m.refetchAt) >= 4*workspace.MaxMembers {
				m.refetchAt = map[string]time.Time{}
			}
			m.refetchAt[r.Name] = now
		}
	}
	return true, newCA, nil
}

// RefetchEvery is how often, at most, a member record that gives a name a
// new CA has every machine send the shared feed again (take).
const RefetchEvery = 5 * time.Minute

// disputed marks a name this machine isn't linked with as offered with
// another CA than its record's (a member-conflict): the shared feed takes
// no CA from its record from then on (memberCAs), so what is written in
// its name is left out. Every token for the name is spent, and a join
// with one is refused while it lasts (ServeJoin): a machine that got a
// token before can't settle it by joining. Kept in members.json with the
// name; only an admin here clears it (Resolve, or removing the name
// here). Called under wmu.
func (m *Manager) disputed(name string) {
	m.loadMembers()
	if _, ok := m.members[name]; !ok {
		return
	}
	n := m.notes[name]
	if n.Disputed != nil {
		return
	}
	at := m.clock().UTC()
	n.Disputed = &at
	m.notes[name] = n
	if err := m.saveMembers(); err != nil {
		log.Printf("node: %s not saved: %v", membersFile, briefErr(err))
	}
	f := m.loadIntros()
	f.Issued = slices.DeleteFunc(f.Issued, func(t issued) bool { return t.Name == name })
	f.Pending = slices.DeleteFunc(f.Pending, func(t introToken) bool { return t.Name == name })
	if err := m.saveIntros(); err != nil {
		log.Printf("node: introductions not saved: %v", briefErr(err))
	}
	detail := name + " was offered with two CAs: its tokens are spent, and the shared feed leaves out what is written in its name until an admin here resolves it (agentctl machines resolve " + name + " --ca <fingerprint>)"
	m.audit(name, "feed-unknown", http.StatusConflict, detail)
	log.Printf("node: %s", detail)
}

// errDisputed: a token join for a disputed name.
var errDisputed = errors.New("this machine name is disputed: an admin here must resolve it")

// isDisputed says whether a name is disputed here (disputed).
func (m *Manager) isDisputed(name string) bool {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	m.loadMembers()
	return m.notes[name].Disputed != nil
}

// Resolve settles a disputed name (agentctl machines resolve): the record
// with the CA whose fingerprint is ca stays, the other goes, and the
// shared feed checks the name against that CA again. An admin here only:
// nothing from another machine clears a dispute.
func (m *Manager) Resolve(name, ca string) error {
	if x, ok := m.Get(name); ok && x.CAFingerprint != ca {
		return errorf("%s is linked here with the other CA: agentctl machines remove %s first", name, name)
	}
	m.wmu.Lock()
	list := m.loadMembers()
	n := m.notes[name]
	if n.Disputed == nil {
		m.wmu.Unlock()
		return errorf("%s isn't disputed here", name)
	}
	keep, ok := list[name]
	if !ok || keep.Removed {
		m.wmu.Unlock()
		return errorf("%s isn't listed here", name)
	}
	if keep.CAFingerprint != ca {
		// The CA chosen came in a record that was refused. That record is
		// never installed as its writer wrote it: this machine writes and
		// signs its own, with only the name and the CA chosen.
		caPEM := ""
		for _, c := range n.Conflicts {
			if c.CAFingerprint == ca && c.Record != nil {
				caPEM = c.Record.CA
			}
		}
		if caPEM == "" {
			m.wmu.Unlock()
			return errorf("no record of %s with CA %s here: agentctl machines lists the CAs it was offered with", name, ca)
		}
		r, err := m.record(name, caPEM, nil, false)
		if err == nil && r.CAFingerprint != ca {
			err = errorf("the CA kept for %s doesn't match %s", name, ca)
		}
		if err != nil {
			m.wmu.Unlock()
			return err
		}
		list[name] = r
	}
	n.Disputed = nil
	n.Conflicts = slices.DeleteFunc(n.Conflicts, func(c Conflict) bool { return c.CAFingerprint != ca })
	m.notes[name] = n
	err := m.saveMembers()
	m.wmu.Unlock()
	if err != nil {
		return err
	}
	m.audit(name, "member-resolved", http.StatusOK, name+" keeps CA "+ca+", chosen here; the other goes")
	log.Printf("node: %s keeps CA %s, chosen here", name, ca)
	if m.Feed != nil {
		if err := m.Feed.Refetch(); err != nil {
			log.Printf("node: the shared feed isn't asked for again after %s was resolved: %v", name, err)
		}
	}
	return nil
}

// undispute clears a name's dispute: an admin here removed it.
func (m *Manager) undispute(name string) {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	m.loadMembers()
	n, ok := m.notes[name]
	if !ok || n.Disputed == nil {
		return
	}
	n.Disputed = nil
	m.notes[name] = n
	if err := m.saveMembers(); err != nil {
		log.Printf("node: %s not saved: %v", membersFile, briefErr(err))
	}
}

// memberCAs is the CA in each live member record, by name, but for the
// names offered with another CA too (disputed): what the shared feed
// checks the seals of members it isn't linked with against (feedCAs).
func (m *Manager) memberCAs() map[string]string {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	out := map[string]string{}
	for _, r := range workspace.Live(m.loadMembers()) {
		if m.notes[r.Name].Disputed == nil {
			out[r.Name] = r.CA
		}
	}
	return out
}

// MemberNote is what this machine saw about a listed name, beyond its
// record: shown by agentctl machines (GET /local/machines). Its history
// (Returned, Conflicts) stays when the name is removed; it goes only with
// the name itself, once its removal is dropped from the list.
type MemberNote struct {
	// Returned: each time the name, removed, came back with another CA
	// than the one it was removed with, on its introducer's word (a record
	// marked fresh); the newest last, at most maxNoteHistory.
	Returned []Returned `json:"returned,omitempty"`
	// Conflicts: records refused for naming another CA than the listed
	// one (member-conflict), the newest last, at most maxNoteHistory.
	Conflicts []Conflict `json:"conflicts,omitempty"`
	// RemovedWith: the CA fingerprint the name had here when its removal
	// was taken (the one pinned for it, or its listed record's), not the
	// one the remover wrote; "" when it wasn't known here.
	RemovedWith string `json:"removedWith,omitempty"`
	// Disputed: since when the name, not linked here, was offered with
	// another CA than its record's: the shared feed takes no CA from its
	// record (memberCAs). Only an admin here clears it (Resolve, or
	// removing the name here).
	Disputed *time.Time `json:"disputed,omitempty"`
}

func (n MemberNote) empty() bool {
	return len(n.Returned) == 0 && len(n.Conflicts) == 0 && n.RemovedWith == "" && n.Disputed == nil
}

// Returned: a removed name came back with another CA.
type Returned struct {
	By            string    `json:"by"`            // the machine whose record brought it back
	CAFingerprint string    `json:"caFingerprint"` // the CA it came back with
	WasCA         string    `json:"wasCA"`         // the CA fingerprint it was removed with
	At            time.Time `json:"at"`
}

// Conflict: a record refused for naming another CA than the listed one.
type Conflict struct {
	By            string    `json:"by"`            // the machine that wrote the record
	CAFingerprint string    `json:"caFingerprint"` // the CA it named
	At            time.Time `json:"at"`            // when it was last refused
	// Record: the record refused, kept so an admin here can choose its
	// CA (Resolve).
	Record *workspace.Member `json:"record,omitempty"`
}

// maxNoteHistory: the comebacks and the conflicts kept for each name.
const maxNoteHistory = 5

// Notes is the notes on the listed names, by name.
func (m *Manager) Notes() map[string]MemberNote {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	m.loadMembers()
	out := make(map[string]MemberNote, len(m.notes))
	for k, n := range m.notes {
		n.Returned, n.Conflicts = slices.Clone(n.Returned), slices.Clone(n.Conflicts)
		out[k] = n
	}
	return out
}

// returnedOtherCA notes and audits a removed name coming back with another
// CA than the one it was removed with (member-returned-other-ca). "Fresh"
// is the introducer's word: no join code is redeemed here. wmu held.
func (m *Manager) returnedOtherCA(r workspace.Member, was string) {
	m.loadMembers()
	n := m.notes[r.Name]
	n.Returned = append(n.Returned, Returned{By: r.AddedBy, CAFingerprint: r.CAFingerprint, WasCA: was, At: m.clock().UTC()})
	if len(n.Returned) > maxNoteHistory {
		n.Returned = n.Returned[len(n.Returned)-maxNoteHistory:]
	}
	m.notes[r.Name] = n
	detail := r.Name + " came back with another CA than it was removed with, introduced by " + r.AddedBy
	m.audit(r.AddedBy, "member-returned-other-ca", http.StatusOK, detail)
	log.Printf("node: %s", detail)
}

// noteConflict keeps a refused record's writer and CA in its name's notes
// (the newest maxNoteHistory), saved with the list. wmu held.
func (m *Manager) noteConflict(r workspace.Member, now time.Time) {
	m.loadMembers()
	if _, ok := m.members[r.Name]; !ok {
		return
	}
	n := m.notes[r.Name]
	n.Conflicts = slices.DeleteFunc(n.Conflicts, func(c Conflict) bool {
		return c.By == r.AddedBy && c.CAFingerprint == r.CAFingerprint
	})
	rec := r
	n.Conflicts = append(n.Conflicts, Conflict{By: r.AddedBy, CAFingerprint: r.CAFingerprint, At: now.UTC(), Record: &rec})
	if len(n.Conflicts) > maxNoteHistory {
		n.Conflicts = n.Conflicts[len(n.Conflicts)-maxNoteHistory:]
	}
	m.notes[r.Name] = n
	if err := m.saveMembers(); err != nil {
		log.Printf("node: %s not saved: %v", membersFile, briefErr(err))
	}
}

// takeRemoval merges a removal whose signature was checked.
func (m *Manager) takeRemoval(r workspace.Member) (bool, error) {
	if r.AddedBy != m.Name && r.AddedBy != r.Name {
		d, ok := m.Devices.Get(r.AddedBy)
		if !ok || d.Kind != devices.Node || d.Scope != access.Admin {
			return false, errNotAdmin
		}
	}
	if r.Added.Before(m.removedHorizon()) {
		return false, nil // pruned here already
	}
	pinned := ""
	if x, ok := m.Get(r.Name); ok {
		pinned = x.CAFingerprint
	}
	m.wmu.Lock()
	list := m.loadMembers()
	// The CA the name has here: the one pinned for it, else its listed
	// record's, else the one it was removed with before. A removal that
	// names another is refused: the remover doesn't get to say what CA
	// the name had.
	known := pinned
	if have, ok := list[r.Name]; known == "" && ok && !have.Removed {
		known = have.CAFingerprint
	}
	if known == "" {
		known = m.notes[r.Name].RemovedWith
	}
	if known != "" && r.CAFingerprint != known {
		m.removalConflict(r)
		m.wmu.Unlock()
		return false, errRemovalOtherCA
	}
	changed, err := workspace.Merge(list, r, "")
	if changed {
		n := m.notes[r.Name]
		n.RemovedWith = known
		m.notes[r.Name] = n
		if err := m.saveMembers(); err != nil {
			log.Printf("node: %s not saved: %v", membersFile, briefErr(err))
		}
	}
	m.wmu.Unlock()
	if err != nil || !changed {
		return false, err
	}
	_, _ = m.HLC().Observe(r.Added) // what this machine writes next is newer
	m.forgetIntros(r.Name)
	if r.AddedBy != m.Name {
		log.Printf("node: %s was removed from the workspace by %s", r.Name, r.AddedBy)
	}
	m.wakeAll()
	return true, nil
}

// errRemovalOtherCA: a removal naming another CA than the one the name
// has here.
var errRemovalOtherCA = errors.New("the removal names another CA than the one this machine has for that name")

// removalConflict audits a removal refused for naming another CA than the
// one the name has here (removal-conflict), at most once every
// ConflictAuditEvery for each name and writer. wmu held.
func (m *Manager) removalConflict(r workspace.Member) {
	key := "removal\x00" + r.Name + "\x00" + r.AddedBy
	now := m.clock()
	if last, ok := m.conflictAt[key]; ok && now.Sub(last) < ConflictAuditEvery {
		return
	}
	if m.conflictAt == nil || len(m.conflictAt) >= 4*workspace.MaxMembers {
		m.conflictAt = map[string]time.Time{}
	}
	m.conflictAt[key] = now
	detail := "a removal by " + r.AddedBy + " names another CA for " + r.Name + " than the one it has here: refused"
	m.audit(r.AddedBy, "removal-conflict", http.StatusConflict, detail)
	log.Printf("node: %s", detail)
}

// ConflictAuditEvery is how often a record that would change a name's CA
// is audited, at most, for each name and writer.
const ConflictAuditEvery = 10 * time.Minute

// memberConflict audits a record refused for naming another CA than the
// one listed for its name (member-conflict), at most once every
// ConflictAuditEvery for each name and writer. Called under wmu.
func (m *Manager) memberConflict(r workspace.Member) {
	key := r.Name + "\x00" + r.AddedBy
	now := m.clock()
	m.noteConflict(r, now)
	if last, ok := m.conflictAt[key]; ok && now.Sub(last) < ConflictAuditEvery {
		return
	}
	if m.conflictAt == nil {
		m.conflictAt = map[string]time.Time{}
	}
	if len(m.conflictAt) >= 4*workspace.MaxMembers {
		clear(m.conflictAt)
	}
	m.conflictAt[key] = now
	detail := "a record by " + r.AddedBy + " gives " + r.Name + " another CA than the one listed here: refused, the first one stays"
	m.audit(r.AddedBy, "member-conflict", http.StatusConflict, detail)
	log.Printf("node: %s", detail)
}

// errTooNew: a record written further ahead than any clock may be.
var errTooNew = errors.New("the record is dated further ahead than any clock may be")

// errNotItsWriter: a record that neither the member itself nor the machine
// that introduced it here wrote.
var errNotItsWriter = errors.New("written by neither the member nor the machine that introduced it")

// mayWrite says whether a record arriving in another machine's list is one
// this machine takes: written by the member itself, by this machine, or by
// a machine that introduced the member here. A removal is taken from any
// writer with admin scope here (takeRemoval).
func (m *Manager) mayWrite(r workspace.Member) bool {
	if r.Self() || r.AddedBy == m.Name || r.Removed { // a removal has its own rule (takeRemoval)
		return true
	}
	if r.Name == m.Name {
		return false
	}
	return slices.Contains(m.introducerOf(r.Name), r.AddedBy)
}

// errUnknownWriter: a record signed by a machine this one isn't linked
// with (yet): skipped, not refused.
var errUnknownWriter = errors.New("written by a machine this one isn't linked with")

// dropMember takes a machine's record out of the list here (it is
// forgotten here). A removal stays: it keeps older records out.
func (m *Manager) dropMember(name string) {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	list := m.loadMembers()
	if r, ok := list[name]; !ok || r.Removed {
		return
	}
	delete(list, name)
	delete(m.sent, name)
	_ = m.saveMembers()
}

// clearMembers empties the list (this machine left the workspace). Only this machine's own removal stays, to answer
// the members that ask (ServeRemoved).
func (m *Manager) clearMembers() {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	self, removed := m.loadMembers()[m.Name]
	if m.members == nil {
		return // can't be read now: left as it is (leaving tries again)
	}
	m.members, m.sent, m.notes = map[string]workspace.Member{}, nil, map[string]MemberNote{}
	if removed && self.Removed {
		m.members[m.Name] = self
		if err := m.saveMembers(); err == nil {
			return
		}
	}
	_ = os.Remove(filepath.Join(m.stateDir(), membersFile))
}

// wipeMembers empties the list whole: this machine joins a workspace with
// a code, and starts from that workspace's list.
func (m *Manager) wipeMembers() {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	m.forgetLeftCAs()
	m.members, m.sent, m.notes = map[string]workspace.Member{}, nil, map[string]MemberNote{}
	_ = os.Remove(filepath.Join(m.stateDir(), membersFile))
}

// dropOwnRemoval forgets this machine's own removal and left.json: it
// starts a workspace again by taking a machine in. Other records stay.
func (m *Manager) dropOwnRemoval() {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	m.forgetLeftCAs()
	list := m.loadMembers()
	if r, ok := list[m.Name]; ok && r.Removed {
		delete(list, m.Name)
		_ = m.saveMembers()
	}
}

type membersPush struct {
	Members []workspace.Member `json:"members"`
	Digest  string             `json:"digest"`
}

// ServeMembers: POST /node/v1/members from a node: its member list. Every
// record this machine can check is merged; the answer is this machine's
// digest after it.
func (m *Manager) ServeMembers(w http.ResponseWriter, r *http.Request, from devices.Device) {
	if from.Scope != access.Admin {
		// Not audited: a machine narrowed to act or view sends its list
		// like any other (it can't tell), once a minute at most.
		writeErr(w, http.StatusForbidden, from.Name+" may not change the member list on "+m.Name+": that needs admin, it has "+string(from.Scope))
		return
	}
	var in membersPush
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil || len(in.Members) > 2*(workspace.MaxMembers+workspace.MaxRemoved) {
		writeErr(w, http.StatusBadRequest, "bad json")
		return
	}
	taken := 0
	for _, rec := range in.Members {
		if !m.mayWrite(rec) {
			continue // not refused loudly: a machine introduced by others sends their records too
		}
		changed, err := m.takeMember(rec)
		switch {
		case changed:
			taken++
		case err != nil && !errors.Is(err, errUnknownWriter):
			log.Printf("node: %s sent a member record for %s that isn't taken: %v", from.Name, rec.Name, err)
		}
	}
	if taken > 0 {
		log.Printf("node: %s sent %d new member records", from.Name, taken)
	}
	m.wmu.Lock()
	d := workspace.Digest(m.loadMembers())
	m.wmu.Unlock()
	writeJSON(w, http.StatusOK, map[string]string{"digest": d})
}

// pushMembers sends the list to a machine when it changed since it last
// went there, or now and then while the machine's copy differs. A machine
// from before (404) gets it again after MembersResendEvery, like any
// failure: the link doesn't hurry for it.
func (m *Manager) pushMembers(ctx context.Context, name string) (ok bool) {
	now := m.clock()
	m.wmu.Lock()
	list := workspace.Sorted(m.loadMembers())
	d := workspace.Digest(m.members)
	s := m.sent[name]
	m.wmu.Unlock()
	if len(list) == 0 || s.answered == d || (s.digest == d && now.Sub(s.at) < MembersResendEvery) {
		return true
	}
	c, x, err := m.linkClient(name)
	if err != nil {
		return true
	}
	m.lmu.Lock()
	timeout := m.tm.away / 2 // as long as a heartbeat may take: a small body
	m.lmu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var ans struct {
		Digest string `json:"digest"`
	}
	resp, err := post(cctx, c, "https://"+x.Address+"/node/v1/members", membersPush{Members: list, Digest: d}, &ans)
	if resp == nil {
		// No answer (the machine went, and the link may still count it
		// reachable for a moment): nothing is noted, so the next sync,
		// after the next heartbeat that gets through, sends it again. An
		// answer, a refusal too, waits MembersResendEvery as before.
		return false
	}
	m.wmu.Lock()
	if m.sent == nil {
		m.sent = map[string]membersSent{}
	}
	m.sent[name] = membersSent{digest: d, answered: ans.Digest, at: now}
	m.wmu.Unlock()
	return err == nil
}
