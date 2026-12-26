// Package mdns finds other decks on the LAN: each deck announces itself
// over multicast DNS as a DNS-SD service, _agentsdeck._tcp, on its device
// port, and browses for the others (RFC 6762, RFC 6763). Standard library
// only.
//
// What a deck says on the LAN is what anyone there may read, so it says
// only what another machine needs to recognise it: its machine name and its
// CA fingerprint (TXT), its port (SRV) and the addresses of the interface
// the packet goes out on (A, AAAA). No secret, no agent, no version.
//
// Nothing found here is trusted. A deck that announces a name is not that
// machine: the caller only dials the addresses, and the dial pins the
// machine's CA (node.Pinned).
package mdns

import (
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
)

// ServiceType is the DNS-SD service decks announce.
const ServiceType = "_agentsdeck._tcp"

const (
	service = ServiceType + ".local"
	ttl     = 120 // seconds, every record (RFC 6762 §10: host records; short, so a deck that left is forgotten soon)
	txtVer  = "v=1"
)

// Instance is one deck as an announcement says it: who (Name, CA), its
// device port and addresses. TTL 0 is a goodbye: the deck stopped
// announcing.
type Instance struct {
	Name  string // machine name: lowercase letters, digits and dashes, at most 32
	CA    string // its CA fingerprint, "sha256:AB:CD:…"
	Port  int
	Addrs []netip.Addr
	TTL   time.Duration
	From  netip.Addr // the packet's source (set by Run)
}

var (
	validName = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)
	validCA   = regexp.MustCompile(`^sha256:([0-9A-F]{2}:){31}[0-9A-F]{2}$`)
)

func instanceName(name string) string { return name + "." + service }

// hostName is the name the SRV record points at: the machine's own, not
// the computer's .local name, which the system's responder owns.
func hostName(name string) string { return name + "-agentsdeck.local" }

// announcement is the answer for self, with addrs (the interface's): PTR,
// then SRV, TXT, A and AAAA. ttl 0: a goodbye. nil when there is nothing
// to say (a name or CA that can't be announced, no address).
func announcement(self Instance, addrs []netip.Addr, ttlSec uint32, id uint16, q []question) []byte {
	if !validName.MatchString(self.Name) || !validCA.MatchString(self.CA) || self.Port < 1 || self.Port > 65535 {
		return nil
	}
	inst, host := instanceName(self.Name), hostName(self.Name)
	m := message{id: id, response: true, questions: q,
		answers: []record{{name: service, rtype: typePTR, ttl: ttlSec, target: inst}},
		extra: []record{
			{name: inst, rtype: typeSRV, flush: true, ttl: ttlSec, port: uint16(self.Port), target: host},
			{name: inst, rtype: typeTXT, flush: true, ttl: ttlSec, txt: []string{txtVer, "name=" + self.Name, "ca=" + self.CA}},
		}}
	n := 0
	for _, a := range addrs {
		if !usable(a) || n == maxAddrs {
			continue
		}
		n++
		r := record{name: host, rtype: typeA, flush: true, ttl: ttlSec, ip: a.Unmap()}
		if !r.ip.Is4() {
			r.rtype = typeAAAA
		}
		m.extra = append(m.extra, r)
	}
	if n == 0 {
		return nil
	}
	b, err := m.pack()
	if err != nil {
		return nil
	}
	return b
}

// query asks for every deck on the LAN.
func query() []byte {
	b, _ := message{questions: []question{{name: service, qtype: typePTR}}}.pack()
	return b
}

const maxAddrs = 8 // addresses taken from, or put in, one announcement

// usable: an address worth a dial from another machine on the LAN; not
// loopback, unspecified, multicast or link-local (a link-local address
// needs the interface, which differs on every machine).
func usable(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsValid() && !a.IsLoopback() && !a.IsUnspecified() && !a.IsMulticast() &&
		!a.IsLinkLocalUnicast() && !a.IsInterfaceLocalMulticast()
}

// asksForDecks: m is a query this deck answers (decks, or this deck's own
// records).
func asksForDecks(m message, self string) bool {
	if m.response {
		return false
	}
	for _, q := range m.questions {
		switch {
		case q.name == service && (q.qtype == typePTR || q.qtype == typeANY):
			return true
		case q.name == instanceName(self) && (q.qtype == typeSRV || q.qtype == typeTXT || q.qtype == typeANY):
			return true
		}
	}
	return false
}

// instances reads the decks a response announces. One without a valid
// name, CA or port is left out; its addresses are the A and AAAA records
// for its SRV target, usable ones only.
func instances(m message) []Instance {
	if !m.response {
		return nil
	}
	all := slices.Concat(m.answers, m.extra)
	names := []string{}
	for _, r := range all {
		var n string
		switch {
		case r.rtype == typePTR && r.name == service:
			n = r.target
		case (r.rtype == typeSRV || r.rtype == typeTXT) && strings.HasSuffix(r.name, "."+service):
			n = r.name
		}
		if n != "" && !slices.Contains(names, n) && len(names) < 16 {
			names = append(names, n)
		}
	}
	var out []Instance
	for _, n := range names {
		var in Instance
		var target string
		haveTTL := false
		for _, r := range all {
			if r.name == service && r.rtype == typePTR && r.target == n {
				in.TTL, haveTTL = time.Duration(r.ttl)*time.Second, true
			}
			if r.name != n {
				continue
			}
			switch r.rtype {
			case typeSRV:
				in.Port, target = int(r.port), r.target
				if !haveTTL {
					in.TTL = time.Duration(r.ttl) * time.Second
				}
			case typeTXT:
				for _, kv := range r.txt {
					k, v, _ := strings.Cut(kv, "=")
					switch strings.ToLower(k) {
					case "name":
						in.Name = v
					case "ca":
						in.CA = v
					}
				}
			}
		}
		if !validName.MatchString(in.Name) || !validCA.MatchString(in.CA) || in.Port < 1 || target == "" {
			continue
		}
		for _, r := range all {
			if r.name == target && (r.rtype == typeA || r.rtype == typeAAAA) && usable(r.ip) &&
				!slices.Contains(in.Addrs, r.ip.Unmap()) && len(in.Addrs) < maxAddrs {
				in.Addrs = append(in.Addrs, r.ip.Unmap())
			}
		}
		out = append(out, in)
	}
	return out
}
