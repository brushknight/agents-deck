package node

import (
	"net/http"
	"sort"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/deckfacts"
)

// noteJoinErr keeps why joining a member introduced here failed last
// (nil: it worked, and the note goes).
func (m *Manager) noteJoinErr(name string, err error) {
	m.lmu.Lock()
	defer m.lmu.Unlock()
	if err == nil {
		delete(m.joinErrs, name)
		return
	}
	if m.joinErrs == nil {
		m.joinErrs = map[string]joinErr{}
	}
	m.joinErrs[name] = joinErr{at: m.clock(), why: briefErr(err).Error()}
}

// WorkspaceFacts is what can keep the machines of this workspace from
// seeing the same state (GET /admin/v1/system "workspaceProblems", agentctl
// doctor): each machine that refuses this machine's shared feed or whose
// join didn't finish, members never linked here, names in dispute, no feed
// key, a leave that didn't finish. diagnostics words them.
func (m *Manager) WorkspaceFacts() deckfacts.WorkspaceFacts {
	f := deckfacts.WorkspaceFacts{Now: m.clock(), Version: m.Version, Port: m.DevicePort}
	if f.Port == "" {
		f.Port = DefaultPort
	}
	if m.Views != nil {
		st := m.Views.Status()
		f.View.Reset, f.View.ResetBy = st.Reset, st.ResetBy
		f.View.First, f.View.FirstBy = st.First, st.FirstBy
		g := m.Views.Guard()
		f.View.LockedUntil, f.View.Unreadable, f.View.WrongDay = g.LockedUntil, g.Unreadable, g.WrongDay
	}
	list := m.List()
	linked := map[string]bool{m.Name: true}
	for _, x := range list {
		linked[x.Name] = true
	}
	f.Leaving = len(list) > 0 && m.hasLeft()
	f.NoFeedKey = len(list) > 0 && m.Feed != nil && m.FeedSealer == nil

	// Members first (wmu), then the link's view (lmu): never both at once.
	members := map[string]deckfacts.PendingMember{}
	for _, r := range m.Members() {
		if linked[r.Name] {
			continue
		}
		pm := deckfacts.PendingMember{Machine: r.Name, State: "member", By: r.AddedBy}
		if r.Added.Wall > 0 {
			pm.Since = time.UnixMilli(r.Added.Wall).UTC()
		}
		members[r.Name] = pm
	}
	joining, expecting := m.Introductions()
	for _, e := range expecting {
		if !linked[e.Name] {
			pm := members[e.Name]
			pm.Machine, pm.State, pm.By = e.Name, "expected", e.By
			members[e.Name] = pm
		}
	}
	for _, j := range joining {
		if !linked[j.Name] {
			pm := members[j.Name]
			pm.Machine, pm.State, pm.By = j.Name, "joining", j.By
			members[j.Name] = pm
		}
	}
	for name, n := range m.Notes() {
		if n.Disputed != nil && !linked[name] {
			f.Disputed = append(f.Disputed, name)
		}
	}
	sort.Strings(f.Disputed)

	m.lmu.Lock()
	for _, x := range list {
		p := m.peer(x.Name)
		pw := deckfacts.PeerWorkspace{Machine: x.Name, Version: p.version, FeedRefused: p.feedRefusedAt,
			FeedNone: !p.feedRefusedAt.IsZero() && p.feedRefusedCode == http.StatusNotFound, FeedRefusedWhy: p.feedRefusedWhy, FeedPaused: p.feedPausedAt, Joined: x.Joined}
		if x.Cert == "" {
			pw.HalfJoined = true
		}
		if x.Held != nil {
			pw.HeldBecause, pw.HeldSince = x.Held.Because, x.Held.Since
		}
		f.Peers = append(f.Peers, pw)
	}
	if m.seenUnlinked == nil {
		m.seenUnlinked = map[string]time.Time{}
	}
	for name := range m.seenUnlinked {
		if _, ok := members[name]; !ok {
			delete(m.seenUnlinked, name) // linked or gone: a new wait starts afresh
		}
	}
	for name, pm := range members {
		if _, ok := m.seenUnlinked[name]; !ok {
			m.seenUnlinked[name] = f.Now
		}
		pm.Seen = m.seenUnlinked[name]
		if e, ok := m.joinErrs[name]; ok {
			pm.LastError, pm.LastErrorAt = e.why, e.at
		}
		f.Members = append(f.Members, pm)
	}
	m.lmu.Unlock()
	sort.Slice(f.Peers, func(i, j int) bool { return f.Peers[i].Machine < f.Peers[j].Machine })
	sort.Slice(f.Members, func(i, j int) bool { return f.Members[i].Machine < f.Members[j].Machine })
	return f
}
