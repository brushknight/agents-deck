package node

// Where another machine is reached.
//
// A machine's address changes: a laptop moves between home Wi-Fi, the
// office and a VPN, and DHCP hands out new addresses. So this machine keeps,
// for each other machine (machines.json):
//
//   - Address: its host name, when it has one (the address you gave when
//     joining, such as attic.lan:7341, or a name it answered at); else
//     where it answered last. Every call goes there first. A name stays
//     Address when the machine answers at an IP address: the IP is kept
//     beside it in Known, never in its place, since DHCP may hand that IP
//     to another computer while the name follows the machine (and a deck
//     from before reads Address only).
//   - Known: where it answered before, the latest first, Address among them
//     (at most keepKnown; the name is never pushed out).
//   - Announced: where it says it listens, from its last hello (at most
//     maxAnnounced). Each machine puts its own listener's addresses in its
//     hello: the addresses it listens on, or its LAN addresses and .local
//     name when it listens on all of them (app.announceAddrs).
//
// Protocol decisions:
//
//   - While the machine is reachable, the heartbeat goes to Address alone,
//     on the connection kept open. When it isn't, or that heartbeat fails,
//     every address is dialled at once (dialAll): Address, then Known, then
//     where it was found on the LAN lately (lan.go), then Announced, each
//     with the same timeout. The first hello that answers wins, the others
//     are cancelled, and the winner becomes the first of Known (and
//     Address, unless the machine has a name). So a machine that moved is
//     found in one round, not one timeout per old address.
//   - Every dial is pinned to the machine's CA, as before (Pinned): a host
//     that isn't that machine fails the TLS handshake, whatever address led
//     there. In TLS 1.3 the client checks the server's certificate before it
//     sends its own, so this machine's node certificate doesn't go to a
//     wrong host either. An announced address can't widen trust: at worst it
//     is a dial that fails.
//   - Only the machine itself announces its addresses, in its own hello over
//     the pinned link. They are checked (cleanAddresses) before they are
//     kept: host:port, a port number, no unspecified or multicast host, a
//     length and count limit. The addresses an introduction carries
//     (introduce.go) go through the same check, and are dialled pinned to
//     the CA the introducer pins.
//   - machines.json is written only when one of the three changes, not on
//     every heartbeat.
//
// Migration: a machines.json from before this kept only Address. Reading it
// takes Address as the first known address (migrated), and Run saves that
// once, so the file carries the new fields from then on. A deck from before
// ignores the new fields and keeps using Address, which stays the address
// that answered last.

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"slices"
	"strconv"
	"time"
)

const (
	keepKnown    = 4  // known addresses kept per machine
	maxAnnounced = 8  // announced addresses taken from a hello
	maxDial      = 12 // addresses dialled at once
)

// dialable is every address to try for x, in order: Address, Known, the
// addresses it was found at on the LAN lately (lan.go), Announced; no
// repeats, at most maxDial.
func (x Machine) dialable(found ...string) []string {
	var out []string
	for _, a := range slices.Concat([]string{x.Address}, x.Known, found, x.Announced) {
		if a != "" && !slices.Contains(out, a) && len(out) < maxDial {
			out = append(out, a)
		}
	}
	return out
}

// answeredAt is x after it answered at addr: addr goes first in Known. It
// becomes Address unless x has a host name (hostName): the name stays
// Address, and second in Known when addr isn't it.
func answeredAt(x Machine, addr string) Machine {
	name := ""
	if hostName(addr) {
		name = addr
	} else {
		for _, a := range slices.Concat([]string{x.Address}, x.Known) {
			if hostName(a) {
				name = a
				break
			}
		}
	}
	known := []string{addr}
	x.Address = addr
	if name != "" {
		x.Address = name
		if name != addr {
			known = append(known, name)
		}
	}
	for _, a := range x.Known {
		if !slices.Contains(known, a) && len(known) < keepKnown {
			known = append(known, a)
		}
	}
	x.Known = known
	return x
}

// FallbackDialTimeout bounds each dial of a machine's address, and of each
// known address after it (dialFallback), so a name that is down costs a
// call a few seconds, not one long timeout per address.
var FallbackDialTimeout = 2 * time.Second

// dialFallback is the link client's dial for machine name: a call goes to
// the machine's Address (its host name, when it has one), and when that
// dial fails (the name doesn't resolve, the connection is refused or times
// out) to each of its known addresses in turn, as the heartbeat does. So a
// single call (a live call, the outbox, the feed, the member list) still
// goes through while the name is down and the machine answers at an IP
// address. The connection is kept under the call's address, so the next
// calls reuse it. Every connection is still pinned to the machine's CA
// (Pinned): a known address that leads elsewhere only fails. The
// heartbeat's dialAll doesn't go through it: it dials every address at once
// itself, each with its own timeout (link.go keeps the dial from before the
// wrap for it).
func (m *Manager) dialFallback(name string, next func(ctx context.Context, network, addr string) (net.Conn, error)) func(ctx context.Context, network, addr string) (net.Conn, error) {
	if next == nil {
		next = (&net.Dialer{}).DialContext
	}
	try := func(ctx context.Context, network, addr string) (net.Conn, error) {
		cctx, cancel := context.WithTimeout(ctx, FallbackDialTimeout)
		defer cancel() // an established connection outlives its dial's context
		return next(cctx, network, addr)
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := try(ctx, network, addr)
		if err == nil || ctx.Err() != nil {
			return conn, err
		}
		x, ok := m.Get(name)
		if !ok || addr != x.Address {
			return nil, err
		}
		for _, a := range x.Known {
			if a == addr {
				continue
			}
			if c, e := try(ctx, network, a); e == nil {
				return c, nil
			}
			if ctx.Err() != nil {
				break
			}
		}
		return nil, err
	}
}

// hostName: addr is "host:port" with a name for host (attic.lan,
// studio.local), not an IP address.
func hostName(addr string) bool {
	h, _, err := net.SplitHostPort(addr)
	return err == nil && h != "" && net.ParseIP(h) == nil
}

// migrated is x as this version keeps it: an entry from before has only
// Address, which becomes its first known address. changed: x was such an
// entry.
func migrated(x Machine) (Machine, bool) {
	if len(x.Known) > 0 || x.Address == "" {
		return x, false
	}
	x.Known = []string{x.Address}
	return x, true
}

// cleanAddresses keeps the addresses a machine announced that are worth a
// dial: "host:port" with a port number, a host that isn't empty,
// unspecified (0.0.0.0, ::) or multicast, at most 255 bytes; no repeats; at
// most maxAnnounced.
func cleanAddresses(in []string) []string {
	var out []string
	for _, a := range in {
		if len(out) == maxAnnounced {
			break
		}
		host, port, err := net.SplitHostPort(a)
		if err != nil || len(a) > 255 || host == "" || shortText(a, 255) != a {
			continue
		}
		if p, err := strconv.Atoi(port); err != nil || p < 1 || p > 65535 {
			continue
		}
		if ip := net.ParseIP(host); ip != nil && (ip.IsUnspecified() || ip.IsMulticast()) {
			continue
		}
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// helloAnswer is one hello that answered: where, what it said, and this
// machine's wall clock around it.
type helloAnswer struct {
	addr           string
	hello          Hello
	sent, received time.Time
	rtt            time.Duration
}

// dialResult is one of dialAll's dials: the address's place, its answer.
type dialResult struct {
	i   int
	a   helloAnswer
	err error
}

// helloAt sends one hello to addr.
func (m *Manager) helloAt(ctx context.Context, c *http.Client, addr string, timeout time.Duration) (helloAnswer, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	a := helloAnswer{addr: addr}
	start := time.Now()
	a.sent = m.clock()
	if _, err := get(cctx, c, "https://"+addr+"/node/v1/hello", &a.hello); err != nil {
		return a, err
	}
	cleanHello(&a.hello)
	a.received, a.rtt = m.clock(), time.Since(start)
	return a, nil
}

// dialAll sends a hello to every address at once and returns the first that
// answers; the others are cancelled. The dials go over a copy of c's
// transport that closes each connection after its hello: a cancelled dial
// can still finish its TLS handshake after the winner is picked, and in c's
// pool that connection would stay open to an address nobody uses. The calls
// after it open one connection on c, to the winner. The copy dials with
// direct, c's dial before dialFallback wrapped it (nil: the default), so
// each address is dialled as it is, within timeout, without falling back
// to the others. All failing: the first address's error, unless one
// refused this machine's certificate.
func (m *Manager) dialAll(ctx context.Context, c *http.Client, direct func(ctx context.Context, network, addr string) (net.Conn, error), addrs []string, timeout time.Duration) (helloAnswer, error) {
	if len(addrs) == 0 {
		return helloAnswer{}, errors.New("no address to dial")
	}
	probe := c
	if tr, ok := c.Transport.(*http.Transport); ok {
		once := tr.Clone() // the same TLS config: the CA pin and this machine's certificate
		once.DisableKeepAlives = true
		once.DialContext = direct
		defer once.CloseIdleConnections()
		probe = &http.Client{Transport: once}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel() // the losers stop here
	results := make(chan dialResult, len(addrs))
	for i, addr := range addrs {
		go func() {
			a, err := m.helloAt(ctx, probe, addr, timeout)
			results <- dialResult{i, a, err}
		}()
	}
	errs := make([]error, len(addrs))
	for range addrs {
		r := <-results
		if r.err == nil {
			return r.a, nil
		}
		errs[r.i] = r.err
	}
	for _, err := range errs {
		if certRefused(err) { // the machine answered and refused this one's certificate (removal.go)
			return helloAnswer{}, err
		}
	}
	return helloAnswer{}, errs[0]
}

// noteAddresses keeps where name answered and what it announced, writing
// machines.json only when either changed.
func (m *Manager) noteAddresses(name, addr string, announced []string) {
	announced = cleanAddresses(announced)
	m.mu.Lock()
	defer m.mu.Unlock()
	ms, err := m.load()
	if err != nil {
		return // can't be read now: kept as it is, the next heartbeat tries again
	}
	x, ok := ms[name]
	if !ok {
		return // removed meanwhile
	}
	y := answeredAt(x, addr)
	if len(announced) > 0 { // a hello without addresses (a machine from before) keeps what it announced last
		y.Announced = announced
	}
	if y.Address == x.Address && slices.Equal(y.Known, x.Known) && slices.Equal(y.Announced, x.Announced) {
		return
	}
	ms[name] = y
	if err := m.save(ms); err != nil {
		log.Printf("node: %s's addresses not kept: %v", name, briefErr(err))
		return
	}
	if y.Address != x.Address {
		log.Printf("node: %s answered at %s (was %s)", name, y.Address, x.Address)
	}
}

// backfillNodeCAs gives each node device written before CAs were kept the
// CA this machine pins for it in machines.json, so another machine of the
// same name can't replace it (devices.AddNode).
func (m *Manager) backfillNodeCAs() {
	if m.Devices == nil {
		return
	}
	for _, x := range m.List() {
		if ch, err := m.Devices.BackfillNodeCA(x.Name, x.CAFingerprint); err != nil {
			log.Printf("node: %s's CA not kept with its device: %v", x.Name, briefErr(err))
		} else if ch {
			log.Printf("node: %s's CA kept with its device", x.Name)
		}
	}
}

// migrateFile saves machines.json once in this version's shape (migrated),
// when an entry needed it.
func (m *Manager) migrateFile() {
	m.backfillNodeCAs()
	m.mu.Lock()
	defer m.mu.Unlock()
	ms, err := m.load() // load migrates every entry in memory
	if err != nil || !m.migratedOnLoad {
		return
	}
	if err := m.save(ms); err != nil {
		log.Printf("node: machines.json: not saved with known addresses yet: %v", briefErr(err))
		return
	}
	log.Printf("node: machines.json: each machine's address kept as its first known address")
}
