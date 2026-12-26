package node

// Machines found on the LAN (infrastructure/mdns): each deck announces its
// machine name and CA fingerprint, and this machine hears the others.
//
//   - A member that announces itself with the CA this machine pinned for it
//     at the join: its addresses join the ones the next dial tries
//     (dialable, after Address and Known), for lanKeep, and its loop wakes
//     when it is out of reach (at most once per lanWakeEvery). So a machine
//     that came back with another address from DHCP is found within
//     seconds. Once a dial to one of them answers, it is the machine's
//     Address and first known address, and machines.json keeps it
//     (addresses.go).
//   - A deck that announces a member's name with another CA is not that
//     machine: it is ignored, and the log says so (once an hour per name).
//   - Any other deck is only "seen": `agentctl machines` lists it, to make
//     a join easier to start. Nothing joins by itself.
//
// The CA fingerprint is public (every announcement carries it), so anyone
// on the link can copy a member's. Such a copycat can add addresses to the
// member's dial set (only addresses on the link: mdns.Run drops the rest)
// and make it dial now rather than after the backoff, within the limits
// here: a handful of addresses, one wake per lanWakeEvery. By announcing
// enough addresses from those addresses it can crowd out a moved member's
// new one: that denies discovery, nothing more. It never gets trust: every
// dial still pins the machine's CA and wants a server certificate
// (Pinned), so a wrong address is a dial that fails. Nothing here is
// written to disk.

import (
	"log"
	"net"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	lanKeep      = 10 * time.Minute // a found address or seen deck is kept this long after it was last heard
	maxLANAddrs  = 4                // found addresses kept per member
	maxSeen      = 32               // seen decks kept
	maxStrangers = 32               // names whose impostors were logged lately
	strangerLog  = time.Hour        // an impostor of a member is logged once per this, per name
	lanFoundLog  = 10 * time.Minute // "is on the LAN" is logged once per this, per member
	lanWakeEvery = 30 * time.Second // a LAN announcement wakes a member's loop at most this often
	lanRepeat    = 5 * time.Second  // the same announcement again within this is ignored
	lanIndexAge  = 5 * time.Second  // the members' names and CAs are read again after this
)

// SeenDeck is a deck on the LAN that isn't a member of this workspace.
type SeenDeck struct {
	Name      string    `json:"name"`
	CA        string    `json:"ca"` // its CA fingerprint
	Addresses []string  `json:"addresses"`
	At        time.Time `json:"at"` // last heard
}

type lanMember struct{ ca, address string }

type lanState struct {
	lanMu     sync.Mutex
	lanAddrs  map[string]map[string]time.Time // member → found address → last heard
	lanOwn    map[string]map[string]bool      // member → found addresses announced from that same IP
	seen      map[string]SeenDeck             // name + " " + CA → that deck
	strangers map[string]time.Time            // member name → impostor last logged
	lanLogged map[string]time.Time            // member → "is on the LAN" last logged
	lanWoke   map[string]time.Time            // member → last woken by the LAN
	lanRecent map[string]time.Time            // announcement (name, CA, addresses) → last taken
	lanIndex  map[string]lanMember            // the members as last read, by name
	lanRead   time.Time                       // when lanIndex was read (zero: read again)
}

// lanStale has the next announcement read the members again (machines.json
// changed). m.mu may be held: lanMu is never held while taking m.mu.
func (m *Manager) lanStale() {
	m.lanMu.Lock()
	m.lanRead = time.Time{}
	m.lanMu.Unlock()
}

// lanMembers is every member's CA and address, from memory, read again
// from machines.json after lanIndexAge or a change.
func (m *Manager) lanMembers(now time.Time) map[string]lanMember {
	m.lanMu.Lock()
	idx, read := m.lanIndex, m.lanRead
	m.lanMu.Unlock()
	if idx != nil && !read.IsZero() && now.Sub(read) < lanIndexAge && now.Sub(read) >= 0 {
		return idx
	}
	idx = map[string]lanMember{}
	for _, x := range m.List() {
		idx[x.Name] = lanMember{x.CAFingerprint, x.Address}
	}
	m.lanMu.Lock()
	m.lanIndex, m.lanRead = idx, now
	m.lanMu.Unlock()
	return idx
}

// InWorkspace: this machine has other members, or a join code that still
// works. Only then does it announce itself on the LAN.
func (m *Manager) InWorkspace() bool {
	now := m.clock()
	m.mu.Lock()
	for _, exp := range m.codes {
		if now.Before(exp) {
			m.mu.Unlock()
			return true
		}
	}
	m.mu.Unlock()
	return len(m.lanMembers(now)) > 0
}

// LANFound is what a deck on the LAN announced: its name, CA fingerprint
// and addresses ("host:port"), and the IP the packet came from (source, ""
// unknown); gone: it said goodbye.
func (m *Manager) LANFound(name, ca string, addrs []string, source string, gone bool) {
	if name == m.Name && m.CA != nil && ca == m.CA.Fingerprint() {
		return // this machine
	}
	addrs = cleanAddresses(addrs)
	now := m.clock()
	if m.lanRepeated(name, ca, addrs, gone, now) {
		return
	}
	x, member := m.lanMembers(now)[name]
	m.lanMu.Lock()
	switch {
	case member && x.ca == ca:
		added := m.lanAdd(name, x.address, source, addrs, gone, now)
		logIt := len(added) > 0 && m.lanEvery(&m.lanLogged, name, lanFoundLog, now)
		wake := len(added) > 0 && m.lanEvery(&m.lanWoke, name, lanWakeEvery, now)
		m.lanMu.Unlock()
		if logIt {
			log.Printf("node: %s is on the LAN at %v", name, added)
		}
		if wake && !m.reachable(name) {
			m.Wake(name) // dial now, not after the backoff
		}
		return
	case member:
		for n, at := range m.strangers {
			if now.Sub(at) >= strangerLog {
				delete(m.strangers, n)
			}
		}
		if _, logged := m.strangers[name]; !logged && len(m.strangers) < maxStrangers {
			if m.strangers == nil {
				m.strangers = map[string]time.Time{}
			}
			m.strangers[name] = now
			log.Printf("node: a deck on the LAN calls itself %s, but its CA is %s, not the one %s joined with (%s): ignored",
				name, ca, name, x.ca)
		}
	default:
		if m.seen == nil {
			m.seen = map[string]SeenDeck{}
		}
		key := name + " " + ca
		if gone {
			delete(m.seen, key)
			break
		}
		m.seen[key] = SeenDeck{Name: name, CA: ca, Addresses: addrs, At: now}
		for len(m.seen) > maxSeen {
			oldest := ""
			for k, d := range m.seen {
				if oldest == "" || d.At.Before(m.seen[oldest].At) {
					oldest = k
				}
			}
			delete(m.seen, oldest)
		}
	}
	m.lanMu.Unlock()
}

// lanRepeated: the same announcement was taken within lanRepeat (decks
// answer every question, and each interface hears its own copy).
func (m *Manager) lanRepeated(name, ca string, addrs []string, gone bool, now time.Time) bool {
	key := name + " " + ca + " " + strings.Join(addrs, ",")
	if gone {
		key += " gone"
	}
	m.lanMu.Lock()
	defer m.lanMu.Unlock()
	if at, ok := m.lanRecent[key]; ok && now.Sub(at) < lanRepeat && now.Sub(at) >= 0 {
		return true
	}
	if m.lanRecent == nil || len(m.lanRecent) >= 256 {
		old := m.lanRecent
		m.lanRecent = map[string]time.Time{}
		for k, at := range old {
			if now.Sub(at) < lanRepeat && len(m.lanRecent) < 128 {
				m.lanRecent[k] = at
			}
		}
	}
	m.lanRecent[key] = now
	return false
}

// lanAdd keeps addrs as where name was found (or drops them, gone), and
// returns the new ones. An address announced from its own IP (source) is
// marked so. When more than maxLANAddrs are kept, the least recently heard
// go: first those announced from elsewhere, then those announced from their
// own IP; answered, the address the member last answered a pinned dial at,
// never. So a member that moved, announcing its new address itself, isn't
// pushed out by a copycat announcing other addresses, unless the copycat
// sends from those addresses too. lanMu held.
func (m *Manager) lanAdd(name, answered, source string, addrs []string, gone bool, now time.Time) []string {
	if m.lanAddrs == nil {
		m.lanAddrs, m.lanOwn = map[string]map[string]time.Time{}, map[string]map[string]bool{}
	}
	found, own := m.lanAddrs[name], m.lanOwn[name]
	if found == nil {
		found, own = map[string]time.Time{}, map[string]bool{}
		m.lanAddrs[name], m.lanOwn[name] = found, own
	}
	var added []string
	for _, a := range addrs {
		if gone {
			delete(found, a)
			delete(own, a)
			continue
		}
		if _, ok := found[a]; !ok {
			added = append(added, a)
		}
		found[a] = now
		if host, _, err := net.SplitHostPort(a); err == nil && source != "" && host == source {
			own[a] = true
		}
	}
	for len(found) > maxLANAddrs {
		oldest := ""
		for _, ownToo := range []bool{false, true} {
			for a, at := range found {
				if a != answered && own[a] == ownToo && (oldest == "" || at.Before(found[oldest])) {
					oldest = a
				}
			}
			if oldest != "" {
				break
			}
		}
		if oldest == "" {
			break
		}
		delete(found, oldest)
		delete(own, oldest)
	}
	return slices.DeleteFunc(added, func(a string) bool { _, ok := found[a]; return !ok })
}

// lanEvery: true at most once per every for key, noting it in *seen (whose
// keys are members, so it stays small). lanMu held.
func (m *Manager) lanEvery(seen *map[string]time.Time, key string, every time.Duration, now time.Time) bool {
	if *seen == nil {
		*seen = map[string]time.Time{}
	}
	if at, ok := (*seen)[key]; ok && now.Sub(at) < every && now.Sub(at) >= 0 {
		return false
	}
	(*seen)[key] = now
	return true
}

// lanFor is where name was found on the LAN lately, the latest first.
func (m *Manager) lanFor(name string) []string {
	now := m.clock()
	m.lanMu.Lock()
	defer m.lanMu.Unlock()
	found := m.lanAddrs[name]
	var out []string
	for a, at := range found {
		if now.Sub(at) >= lanKeep {
			delete(found, a)
			delete(m.lanOwn[name], a)
			continue
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		if !found[out[i]].Equal(found[out[j]]) {
			return found[out[i]].After(found[out[j]])
		}
		return out[i] < out[j]
	})
	return out
}

// SeenOnLAN is the decks heard on the LAN lately that aren't members of
// this workspace, by name. A deck with a member's CA under another name is
// left out: it is that member, renamed, not a machine to invite.
func (m *Manager) SeenOnLAN() []SeenDeck {
	members := map[string]bool{}
	cas := map[string]bool{}
	for _, x := range m.List() {
		members[x.Name] = true
		cas[x.CAFingerprint] = true
	}
	// Members this machine isn't linked with yet (introduced, members.go)
	// are in the workspace too: agentctl machines lists them already.
	m.wmu.Lock()
	for _, r := range m.loadMembers() {
		if !r.Removed {
			members[r.Name] = true
			cas[r.CAFingerprint] = true
		}
	}
	m.wmu.Unlock()
	now := m.clock()
	m.lanMu.Lock()
	defer m.lanMu.Unlock()
	out := []SeenDeck{}
	for k, d := range m.seen {
		if now.Sub(d.At) >= lanKeep {
			delete(m.seen, k)
			continue
		}
		if members[d.Name] || cas[d.CA] {
			continue
		}
		d.Addresses = slices.Clone(d.Addresses)
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].CA < out[j].CA
	})
	return out
}
