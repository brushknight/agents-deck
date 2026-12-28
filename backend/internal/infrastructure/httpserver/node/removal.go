package node

// Removal and leaving reach every member.
//
// `agentctl machines remove X` on any member W writes a removal: a record
// in the member list (domain/workspace, Removed set) naming X and the CA it
// had, signed by W. It travels with the list like any record, and wins over
// every older record for X, so a member that hasn't heard yet can't bring X
// back with its copy.
//
// Protocol decisions:
//
//   - A member takes a removal only from a writer it can check (linked
//     here, CA pinned) that holds admin scope on it, or from X itself (X
//     left). A machine whose scope here was narrowed to act may remove a
//     machine from its own side of the pair, never from this one.
//   - Each member applies a removal it holds itself (applyRemovals, every
//     WatchEvery from Run, so also after a restart): it tells X (the
//     removal, then POST /node/v1/leave) when it can reach it, then drops
//     X's device (its certificate for X stops working at once), its entry
//     in machines.json, its agents, its outbox keys and its introductions.
//     A member out of reach gets the removal with the list when it is back.
//   - The removed machine takes its own removal like any record and then
//     leaves cleanly: it tells every machine it is still linked with,
//     forgets them all, and keeps only its own removal in members.json.
//   - A removed machine that was out of reach finds every member refusing
//     its certificate when it comes back. It then asks them, without a
//     certificate, whether it was removed: POST /node/v1/removed with its
//     name, its CA, the time and its CA's signature over them (pki.Sign,
//     purpose removed-ask/v1, good for RemovedAskSkew). A member that holds
//     a removal for that name and CA answers with it; so does a machine
//     that left (its own removal), for the members that hadn't heard. The
//     asker checks the record like any other before it acts.
//   - `agentctl machines leave` writes this machine's own removal, sends it
//     to every machine it is linked with, and forgets them. The members
//     pass it on with the list, so a member that was out of reach hears it
//     from the others.
//   - A removed name comes back only with a fresh join: a join with a code
//     (ServeJoin, Join) writes a new record, newer than the removal. A
//     machine's own record never undoes its removal, introduction tokens
//     for a removed machine are dropped, and a join with one is refused.
//   - Removals are kept for RemovedTTL (and at most workspace.MaxRemoved):
//     a member away longer than that misses it, and is told when it tries
//     to reach the removed machine only while that one still answers.
//   - Leaving or being removed ends with the shared feed starting over
//     (once per leaving: POST /node/v1/leave doesn't reset it again, since
//     the removal record that comes first already did). Leaving is two
//     steps on disk (left.json marked leaving, then done), so a stop in
//     between is finished at the next start (removedHere).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/workspace"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// Tunable.
var (
	// RemovedTTL is how long a removal stays in the member list.
	RemovedTTL = 90 * 24 * time.Hour
	// AskRemovedEvery is how often a machine whose certificate a member
	// refuses asks that member whether it was removed.
	AskRemovedEvery = 5 * time.Minute
	// RemovedAskSkew is how far the time in a POST /node/v1/removed may be
	// from this machine's clock.
	RemovedAskSkew = 5 * time.Minute
	// tellTimeout bounds each call that tells a machine it was removed.
	tellTimeout = 3 * time.Second
)

const removedPath = "/node/v1/removed"

// removal writes and signs a removal of a machine, by this machine.
func (m *Manager) removal(name, fp string) (workspace.Member, error) {
	r := workspace.Member{Name: name, CAFingerprint: fp, Removed: true, AddedBy: m.Name, Added: m.HLC().Now()}
	var err error
	r.Sig, err = m.CA.Sign(pki.PurposeMember, r.Signed())
	return r, err
}

// listed is the record kept for name, if any.
func (m *Manager) listed(name string) (workspace.Member, bool) {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	r, ok := m.loadMembers()[name]
	return r, ok
}

// removedHorizon is the oldest removal still kept.
func (m *Manager) removedHorizon() clock.Timestamp {
	return clock.Timestamp{Wall: m.clock().Add(-RemovedTTL).UnixMilli()}
}

// Remove takes a machine out of the workspace: a removal goes into the
// member list and on to every member, the machine is told when it can be
// reached, and it is forgotten here. told: the machine itself heard.
func (m *Manager) Remove(ctx context.Context, name string) (told bool, err error) {
	if name == m.Name {
		return false, errorf("%q is this machine: agentctl machines leave takes it out", name)
	}
	m.removing.Lock() // applyRemovals waits: it would tell and forget the machine a second time
	defer m.removing.Unlock()
	x, linked := m.Get(name)
	fp := x.CAFingerprint
	if !linked {
		r, ok := m.listed(name)
		if !ok || r.Removed {
			return false, errorf("no machine called %q: agentctl machines lists them", name)
		}
		fp = r.CAFingerprint
	}
	r, err := m.removal(name, fp)
	if err != nil {
		return false, err
	}
	if _, err := m.takeMember(r); err != nil {
		return false, err
	}
	m.audit(name, "remove", http.StatusOK, "removed from the workspace here; every member is told")
	m.undispute(name) // an admin here removed it: that settles a dispute too
	if linked {
		told = m.tell(ctx, x, []workspace.Member{r}, leaveRemoved)
		if err := m.forget(name, "removed here"); err != nil {
			return told, err
		}
	}
	m.dropNode(name)
	m.holdIntroducedBy(name)
	return told, nil
}

// Leave takes this machine out of the workspace: its own removal goes to
// every machine it is linked with, and each one is forgotten here. names:
// the machines it was linked with.
func (m *Manager) Leave(ctx context.Context) (names []string, err error) {
	m.removing.Lock() // applyRemovals waits: it would see this machine's removal and leave too
	defer m.removing.Unlock()
	list := m.List()
	if len(list) == 0 {
		m.clearMembers()
		m.clearIntros()
		m.clearRemovedBy()
		return nil, nil
	}
	r, err := m.removal(m.Name, m.CA.Fingerprint())
	if err != nil {
		return nil, err
	}
	// The removal is kept first: from then on a stop anywhere is finished
	// at the next start (applyRemovals finds it), the same way as being
	// removed by another machine.
	if _, err := m.takeMember(r); err != nil {
		return nil, err
	}
	if m.stopAt("removal kept") {
		return nil, nil
	}
	return m.removedHere(ctx, r)
}

// The reasons POST /node/v1/leave carries (a machine from before sends {}).
const (
	leaveRemoved = "removed" // the caller removed this machine
	leaveLeft    = "left"    // the caller left the workspace
)

// tell sends a machine records (a removal) and then POST /node/v1/leave,
// for a machine from before removals. told: either got through.
func (m *Manager) tell(ctx context.Context, x Machine, recs []workspace.Member, why string) (told bool) {
	c, err := m.Client(x)
	if err != nil {
		return false
	}
	c.Timeout = tellTimeout
	defer c.CloseIdleConnections()
	base := "https://" + x.Address + "/node/v1"
	if _, err := post(ctx, c, base+"/members", membersPush{Members: recs}, nil); err == nil {
		told = true
	}
	if _, err := post(ctx, c, base+"/leave", map[string]string{"why": why}, nil); err == nil {
		told = true
	}
	return told
}

// applyRemovals acts on the removals in the list: one of this machine
// means it was removed, and it leaves; one of a machine it is still linked
// with means that machine is told and forgotten. Old removals are pruned.
// A removal replaced after the list was read (a fresh join's record, or
// an introduction's) is skipped, before the tell, after it, and in the
// forget itself, under wmu (forgetRemoved); joins wait while this runs
// (ServeJoin). Run calls it every WatchEvery; it does nothing while it
// runs already.
func (m *Manager) applyRemovals(ctx context.Context) {
	if !m.removing.TryLock() {
		return
	}
	defer m.removing.Unlock()
	m.wmu.Lock()
	list := m.loadMembers()
	if workspace.Prune(list, m.removedHorizon()) {
		_ = m.saveMembers()
	}
	var mine *workspace.Member
	var others []workspace.Member
	for _, r := range list {
		switch {
		case !r.Removed:
		case r.Name == m.Name:
			r := r
			mine = &r
		default:
			others = append(others, r)
		}
	}
	m.wmu.Unlock()
	if m.stopAt("removals read") {
		return
	}
	if mine != nil {
		if m.leaving() || !m.hasLeft() { // left.json says it left already, unless it didn't finish
			if _, err := m.removedHere(ctx, *mine); err != nil {
				log.Printf("node: leaving the workspace didn't finish, tried again soon: %v", briefErr(err))
			}
		}
		return
	}
	m.heldAgain()
	for _, r := range others {
		if !m.stillRemoved(r) {
			continue // replaced since the list was read: a fresh join's record, taken in meanwhile
		}
		x, ok := m.Get(r.Name)
		if !ok {
			m.dropNode(r.Name) // a join that never finished
			m.holdIntroducedBy(r.Name)
			continue
		}
		why := "removed from the workspace by " + r.AddedBy
		if r.AddedBy == r.Name {
			why = "left the workspace"
		}
		m.tell(ctx, x, []workspace.Member{r}, leaveRemoved)
		if !m.stillRemoved(r) {
			continue // replaced during the tell (up to tellTimeout)
		}
		if forgot, _ := m.forgetRemoved(r, why); forgot {
			m.holdIntroducedBy(r.Name)
			m.wakeAll() // the members hear sooner
		}
	}
}

// removedHere: this machine's own removal is in its list (it left, or
// another machine removed it). It tells every machine it is still linked
// with and forgets them all (the one that told it may be forgotten
// already); the list keeps only the removal (to answer machines that ask,
// ServeRemoved); the shared feed starts over. Leaving is two steps on disk:
// left.json is marked leaving before the work and done after it, so a stop
// anywhere in between is finished at the next start, or the next turn of
// the link loop (applyRemovals), and a failed step is tried again there.
// The feed is emptied once, however often this runs (resetForLeaving). names: the machines forgotten.
func (m *Manager) removedHere(ctx context.Context, r workspace.Member) (names []string, err error) {
	list := m.List()
	why := "removed from the workspace by " + r.AddedBy
	reason := feed.ResetRemoved
	if r.AddedBy == m.Name {
		why, reason = "left the workspace", feed.ResetLeft
	}
	m.beginLeaving(list, r)
	for i, x := range list {
		if i == 1 && m.stopAt("first forgotten") {
			return names, nil
		}
		m.tell(ctx, x, []workspace.Member{r}, leaveLeft)
		if ferr := m.forget(x.Name, "forgotten: this machine was "+why); ferr != nil {
			err = errors.Join(err, ferr) // tried again on the next turn
			continue
		}
		names = append(names, x.Name)
	}
	if err != nil {
		return names, err
	}
	m.clearMembers()
	m.clearIntros()
	if m.stopAt("before the reset") {
		return names, nil
	}
	if err := m.resetForLeaving(reason, why); err != nil {
		return names, err // left.json stays leaving: the next turn tries again
	}
	m.doneLeaving()
	m.audit(r.AddedBy, "removed", http.StatusOK, "this machine was "+why)
	log.Printf("node: this machine was %s; it left", why)
	if m.OnLeft != nil {
		m.OnLeft(why)
	}
	return names, nil
}

// resetForLeaving empties the shared feed for leaving, unless it is the
// copy this leaving's reset made already (left.json's Reset): once,
// however often leaving runs, and again for a copy that came back some
// other way (a backup restored while leaving). The copy it made is noted
// at once; a stop in that moment empties it once more, which loses
// nothing: the reset keeps this machine's own records.
func (m *Manager) resetForLeaving(why feed.ResetReason, detail string) error {
	if m.Feed == nil {
		return nil
	}
	m.wmu.Lock()
	done := m.loadLeft().Reset
	m.wmu.Unlock()
	if done != "" && m.Feed.Epoch() == done {
		return nil
	}
	if err := m.ResetFeed(why, detail); err != nil {
		return err
	}
	m.wmu.Lock()
	st := m.loadLeft()
	st.Reset = m.Feed.Epoch()
	m.saveLeft(st)
	m.wmu.Unlock()
	return nil
}

// stopAt is a test's way to stop leaving at a step, as a crash would: true
// stops there. nil in a deck.
func (m *Manager) stopAt(step string) bool { return m.leaveStop != nil && m.leaveStop(step) }

// dropNode drops a node device of that name, linked or not (a join that
// never finished leaves one), so a machine of that name with another CA
// can join afresh later (devices.AddNode refuses it while one is kept).
func (m *Manager) dropNode(name string) {
	if d, ok := m.Devices.Get(name); ok && d.Kind == devices.Node {
		_ = m.Devices.Remove(name)
	}
}

// revive writes a fresh record for a machine that joined with a code while
// the list holds its removal: newer, and Fresh, so it wins everywhere.
func (m *Manager) revive(name, caPEM string, addresses []string) error {
	if r, ok := m.listed(name); !ok || !r.Removed {
		return nil
	}
	if _, err := m.addMember(name, caPEM, addresses, true); err != nil {
		return fmt.Errorf("%s was removed, and its new member record can't be kept now: %w", name, err)
	}
	if m.isRemoved(name) {
		return fmt.Errorf("%s was removed, and its new member record didn't replace the removal", name)
	}
	log.Printf("node: %s joined again after it was removed", name)
	return nil
}

// stillRemoved: r, a removal read from the list, is still the record for
// its name.
func (m *Manager) stillRemoved(r workspace.Member) bool {
	cur, ok := m.listed(r.Name)
	return ok && cur.Removed && cur.Added == r.Added
}

// isRemoved: the list holds a removal of name.
func (m *Manager) isRemoved(name string) bool {
	r, ok := m.listed(name)
	return ok && r.Removed
}

// ---- asking whether this machine was removed ---------------------------------------------------

// removedAsk is POST /node/v1/removed: a machine asks whether it was
// removed, proving it holds its CA's key.
type removedAsk struct {
	Name  string `json:"name"`
	CA    string `json:"ca"`
	At    int64  `json:"at"` // Unix milliseconds
	Proof []byte `json:"proof"`
}

func removedStatement(name, to string, at int64) []byte {
	b, _ := json.Marshal([]any{name, to, at})
	return b
}

// certRefused: a pinned machine refused this machine's certificate at the
// handshake (its device there is gone).
func certRefused(err error) bool {
	return err != nil && strings.Contains(err.Error(), "remote error: tls:")
}

// askRemoved asks a machine that refuses this one's certificate whether
// this machine was removed (at most once per AskRemovedEvery). A removal
// it answers with is taken like any record; applyRemovals acts on it.
func (m *Manager) askRemoved(ctx context.Context, name string) {
	now := m.clock()
	m.lmu.Lock()
	p := m.peer(name)
	if !p.askedRemoved.IsZero() && now.Sub(p.askedRemoved) < AskRemovedEvery {
		m.lmu.Unlock()
		return
	}
	p.askedRemoved = now
	m.lmu.Unlock()
	x, ok := m.Get(name)
	if !ok {
		return
	}
	theirCA, err := parseCert([]byte(x.CA))
	if err != nil {
		return
	}
	at := now.UnixMilli()
	proof, err := m.CA.Sign(pki.PurposeRemovedAsk, removedStatement(m.Name, x.Name, at))
	if err != nil {
		return
	}
	probe := Pinned(theirCA, nil)
	probe.Timeout = tellTimeout
	for _, addr := range x.dialable() {
		if _, _, err := net.SplitHostPort(addr); err != nil {
			continue
		}
		var ans struct {
			Removal *workspace.Member `json:"removal"`
		}
		if _, err := post(ctx, probe, "https://"+addr+removedPath, removedAsk{Name: m.Name, CA: string(m.CA.PEM), At: at, Proof: proof}, &ans); err != nil || ans.Removal == nil {
			continue
		}
		changed, err := m.takeMember(*ans.Removal)
		if err != nil {
			log.Printf("node: %s says %s was removed, but its record isn't taken: %v", name, ans.Removal.Name, briefErr(err))
		} else if changed {
			log.Printf("node: %s says %s was removed (by %s)", name, ans.Removal.Name, ans.Removal.AddedBy)
		}
		return
	}
}

// ServeRemoved: POST /node/v1/removed, without a certificate: a machine
// this one no longer lets in asks whether it was removed. The answer is the
// removal of that name and CA, or this machine's own (it left); else 404.
func (m *Manager) ServeRemoved(w http.ResponseWriter, r *http.Request) {
	var in removedAsk
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json")
		return
	}
	ca, err := parseCert([]byte(in.CA))
	now := m.clock()
	at := time.UnixMilli(in.At)
	if err != nil || !ca.IsCA || at.Before(now.Add(-RemovedAskSkew)) || at.After(now.Add(RemovedAskSkew)) ||
		pki.Verify(ca, pki.PurposeRemovedAsk, removedStatement(in.Name, m.Name, in.At), in.Proof) != nil {
		time.Sleep(300 * time.Millisecond)
		writeErr(w, http.StatusUnauthorized, "the question isn't signed by that machine's CA, or its time is off")
		return
	}
	fp := pki.Fingerprint(ca.Raw)
	m.wmu.Lock()
	list := m.loadMembers()
	rec, ok := list[in.Name]
	ok = ok && rec.Removed && rec.CAFingerprint == fp
	if !ok {
		// This machine left (or was removed): its own removal, only for a
		// machine it was linked with then. Not audited: those machines
		// ask until they hear it.
		self, left := list[m.Name]
		if left && self.Removed && m.leftCA(fp) {
			m.wmu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"removal": self})
			return
		}
	}
	m.wmu.Unlock()
	if !ok {
		time.Sleep(300 * time.Millisecond)
		writeErr(w, http.StatusNotFound, "no removal here for "+in.Name)
		return
	}
	m.audit(in.Name, "removed", http.StatusOK, "told it of the removal of "+rec.Name+" by "+rec.AddedBy)
	writeJSON(w, http.StatusOK, map[string]any{"removal": rec})
}

// leftFile keeps, once this machine left, the CAs of the machines it was
// linked with then: the only ones its own removal is told to.
const leftFile = "left.json"

// leftState is left.json: the CAs of the machines this machine was linked
// with when it left; while Leaving, the leaving hasn't finished, and Reset
// is the shared feed's copy the leaving's reset made ("" before it): a
// feed still on that copy isn't emptied again, any other (one restored
// from a backup too) is.
//
// RemovedBy and RemovedAt: the machine that removed this one and when, from
// the removal record this machine took (checked like every record: signed
// by a machine with admin scope here); empty when it left by itself. Gone
// with left.json when it joins a workspace again.
type leftState struct {
	CAs       []string  `json:"cas"`
	Leaving   bool      `json:"leaving,omitempty"`
	Reset     string    `json:"reset,omitempty"`
	RemovedBy string    `json:"removedBy,omitempty"`
	RemovedAt time.Time `json:"removedAt,omitzero"`
}

// beginLeaving notes the CAs of the machines this machine is leaving, and
// that it is leaving, before any of the work, with who removed it and when
// (r, its own removal; none when it left by itself). A leaving that began
// already keeps what it did.
func (m *Manager) beginLeaving(list []Machine, r workspace.Member) {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	st := m.loadLeft()
	if r.AddedBy != "" && r.AddedBy != m.Name && st.RemovedBy == "" {
		st.RemovedBy, st.RemovedAt = r.AddedBy, m.clock().UTC()
		if r.Added.Wall > 0 {
			st.RemovedAt = time.UnixMilli(r.Added.Wall).UTC()
		}
	}
	for _, x := range list {
		if x.CAFingerprint != "" && !slices.Contains(st.CAs, x.CAFingerprint) {
			st.CAs = append(st.CAs, x.CAFingerprint)
		}
	}
	if len(st.CAs) > 2*workspace.MaxMembers { // the latest are the ones left last
		st.CAs = st.CAs[len(st.CAs)-2*workspace.MaxMembers:]
	}
	if !st.Leaving {
		st.Leaving, st.Reset = true, ""
	}
	m.saveLeft(st)
}

// doneLeaving marks left.json done: the leaving finished.
func (m *Manager) doneLeaving() {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	st := m.loadLeft()
	st.Leaving, st.Reset = false, ""
	m.saveLeft(st)
}

// RemovedBy is the machine that removed this one from its workspace, and
// when ("" when it wasn't removed, left by itself, or joined a workspace
// since). It comes only from a removal record this machine took, never
// from a machine's word alone.
func (m *Manager) RemovedBy() (by string, at time.Time) {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	st := m.loadLeft()
	return st.RemovedBy, st.RemovedAt
}

// clearRemovedBy forgets who removed this machine (leave on a machine
// linked with none): left.json keeps the rest, to answer the machines it
// left.
func (m *Manager) clearRemovedBy() {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	st := m.loadLeft()
	if st.RemovedBy == "" {
		return
	}
	st.RemovedBy, st.RemovedAt = "", time.Time{}
	m.saveLeft(st)
}

// leaving: a leaving began and hasn't finished (left.json).
func (m *Manager) leaving() bool {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	return m.loadLeft().Leaving
}

// saveLeft keeps st in memory and in left.json. wmu held.
func (m *Manager) saveLeft(st leftState) {
	m.leftSt, m.leftRead, m.leftDone = st, true, true
	if m.Path == "" {
		return
	}
	if err := os.MkdirAll(m.stateDir(), 0o700); err == nil {
		if err := writeJSONFile(filepath.Join(m.stateDir(), leftFile), st); err != nil {
			log.Printf("node: %s not saved: %v", leftFile, briefErr(err))
		}
	}
}

// loadLeft reads left.json once. wmu held.
func (m *Manager) loadLeft() leftState {
	if !m.leftRead {
		var f leftState
		_ = filestore.ReadJSONKeep(filepath.Join(m.stateDir(), leftFile), &f)
		m.leftSt, m.leftRead = f, true
	}
	st := m.leftSt
	st.CAs = slices.Clone(st.CAs)
	return st
}

// loadLeftCAs is the CAs in left.json. wmu held.
func (m *Manager) loadLeftCAs() []string { return m.loadLeft().CAs }

// hasLeft: this machine left its workspace (or was removed) and hasn't
// joined one since: left.json is there.
func (m *Manager) hasLeft() bool {
	m.wmu.Lock()
	done := m.leftDone
	m.wmu.Unlock()
	_, err := os.Stat(filepath.Join(m.stateDir(), leftFile))
	return done || err == nil
}

// leftCA: this machine was linked with a machine of that CA when it left.
// wmu held.
func (m *Manager) leftCA(fp string) bool { return slices.Contains(m.loadLeftCAs(), fp) }

// forgetLeftCAs: this machine joins a workspace again.
func (m *Manager) forgetLeftCAs() {
	m.leftSt, m.leftRead, m.leftDone = leftState{}, true, false
	_ = os.Remove(filepath.Join(m.stateDir(), leftFile))
}

// errNotAdmin: a removal written by a machine without admin scope here.
var errNotAdmin = errors.New("written by a machine without admin scope here")
