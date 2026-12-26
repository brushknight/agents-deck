package node

// Machines found on the LAN (infrastructure/mdns): each deck announces its
// machine name and CA fingerprint, and this machine hears the others.
//
//   - A member that announces itself with the CA this machine pinned for it
//     at the join: its addresses join the ones the next dial tries
//     (dialable, after Address and Known), for lanKeep, and its loop wakes
//     when it is out of reach. So a machine that came back with another
//     address from DHCP is found within seconds. Once a dial to one of them
//     answers, it is the machine's Address and first known address, and
//     machines.json keeps it (addresses.go).
//   - A deck that announces a member's name with another CA is not that
//     machine: it is ignored, and the log says so (once an hour per name
//     and CA).
//   - Any other deck is only "seen": `agentctl machines` lists it, to make
//     a join easier to start. Nothing joins by itself.
//
// Finding never grants anything: every dial still pins the machine's CA and
// wants a server certificate (Pinned), so a wrong address is a dial that
// fails. Nothing here is written to disk.

import (
	"log"
	"slices"
	"sort"
	"sync"
	"time"
)

const (
	lanKeep     = 10 * time.Minute // a found address or seen deck is kept this long after it was last heard
	maxLANAddrs = 4                // found addresses kept per member
	maxSeen     = 32               // seen decks kept
	strangerLog = time.Hour        // a stranger with a member's name is logged once per this
)

// SeenDeck is a deck on the LAN that isn't a member of this workspace.
type SeenDeck struct {
	Name      string    `json:"name"`
	CA        string    `json:"ca"` // its CA fingerprint
	Addresses []string  `json:"addresses"`
	At        time.Time `json:"at"` // last heard
}

type lanState struct {
	lanMu     sync.Mutex
	lanAddrs  map[string]map[string]time.Time // member → found address → last heard
	seen      map[string]SeenDeck             // name + " " + CA → that deck
	strangers map[string]time.Time            // name + " " + CA → last logged
}

// LANFound is what a deck on the LAN announced: its name, CA fingerprint
// and addresses ("host:port"); gone: it said goodbye.
func (m *Manager) LANFound(name, ca string, addrs []string, gone bool) {
	if name == m.Name && m.CA != nil && ca == m.CA.Fingerprint() {
		return // this machine
	}
	addrs = cleanAddresses(addrs)
	x, member := m.Get(name)
	now := m.clock()
	key := name + " " + ca
	m.lanMu.Lock()
	switch {
	case member && x.CAFingerprint == ca:
		if m.lanAddrs == nil {
			m.lanAddrs = map[string]map[string]time.Time{}
		}
		found := m.lanAddrs[name]
		if found == nil {
			found = map[string]time.Time{}
			m.lanAddrs[name] = found
		}
		var added []string
		for _, a := range addrs {
			if gone {
				delete(found, a)
				continue
			}
			if _, ok := found[a]; !ok {
				added = append(added, a)
			}
			found[a] = now
		}
		for len(found) > maxLANAddrs { // the least recently heard go
			oldest := ""
			for a, at := range found {
				if oldest == "" || at.Before(found[oldest]) {
					oldest = a
				}
			}
			delete(found, oldest)
		}
		m.lanMu.Unlock()
		if len(added) > 0 && !slices.Contains(x.dialable(), added[0]) {
			log.Printf("node: %s is on the LAN at %v", name, added)
		}
		if len(added) > 0 && !m.reachable(name) {
			m.Wake(name) // dial now, not after the backoff
		}
		return
	case member:
		if last, ok := m.strangers[key]; !ok || now.Sub(last) >= strangerLog {
			if m.strangers == nil {
				m.strangers = map[string]time.Time{}
			}
			m.strangers[key] = now
			log.Printf("node: a deck on the LAN calls itself %s, but its CA is %s, not the one %s joined with (%s): ignored",
				name, ca, name, x.CAFingerprint)
		}
	default:
		if m.seen == nil {
			m.seen = map[string]SeenDeck{}
		}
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
