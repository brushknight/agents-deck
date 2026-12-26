package mdns

import (
	"net/netip"
	"slices"
	"sync"
)

// Port is the mDNS port.
const Port = 5353

// Packet is one datagram that arrived: what, from where, the usable
// addresses of the interface it came in on (what an answer announces), and
// that interface's prefixes (what is on its link).
type Packet struct {
	Data     []byte
	From     netip.AddrPort
	Local    []netip.Addr
	Prefixes []netip.Prefix
}

// Transport carries mDNS packets: UDP multicast on every LAN interface
// (ListenUDP), or memory in tests (MemNet).
type Transport interface {
	// Packets is every datagram that arrives; closed by Close.
	Packets() <-chan Packet
	// Multicast sends to the mDNS group on every interface; build makes the
	// packet for one interface from its addresses (nil: nothing to send there).
	Multicast(build func(local []netip.Addr) []byte)
	// Changed says the interfaces or their addresses changed.
	Changed() <-chan struct{}
	Close() error
}

// MemNet is a LAN in memory: every MemPort on it hears the others'
// multicasts. For tests; the fence around them may block real multicast.
type MemNet struct {
	mu    sync.Mutex
	ports []*MemPort
}

// NewMemNet is an empty LAN.
func NewMemNet() *MemNet { return &MemNet{} }

// Join adds a machine with the given interface addresses, each on a /24
// (IPv4) or /64 (IPv6).
func (n *MemNet) Join(addrs ...netip.Addr) *MemPort {
	p := &MemPort{net: n, prefixes: prefixesOf(addrs), ch: make(chan Packet, 64), changed: make(chan struct{}, 1)}
	n.mu.Lock()
	n.ports = append(n.ports, p)
	n.mu.Unlock()
	return p
}

// Send puts a raw datagram on the LAN from from, for every port to hear
// (a test's made-up responder).
func (n *MemNet) Send(b []byte, from netip.AddrPort) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, q := range n.ports {
		q.deliver(q.packet(b, from))
	}
}

func prefixesOf(addrs []netip.Addr) []netip.Prefix {
	var out []netip.Prefix
	for _, a := range addrs {
		bits := 24
		if !a.Is4() {
			bits = 64
		}
		out = append(out, netip.PrefixFrom(a, bits))
	}
	return out
}

// MemPort is one machine on a MemNet.
type MemPort struct {
	net      *MemNet
	prefixes []netip.Prefix // n.mu
	ch       chan Packet
	changed  chan struct{}
	closed   bool // n.mu
	sent     int  // n.mu: multicasts sent
}

func (p *MemPort) Packets() <-chan Packet   { return p.ch }
func (p *MemPort) Changed() <-chan struct{} { return p.changed }

// local is the port's usable addresses. n.mu held.
func (p *MemPort) local() []netip.Addr {
	var out []netip.Addr
	for _, pf := range p.prefixes {
		if usable(pf.Addr()) {
			out = append(out, pf.Addr())
		}
	}
	return out
}

func (p *MemPort) from() netip.AddrPort {
	if len(p.prefixes) == 0 {
		return netip.AddrPortFrom(netip.IPv4Unspecified(), Port)
	}
	return netip.AddrPortFrom(p.prefixes[0].Addr(), Port)
}

// packet is b as p receives it. n.mu held.
func (p *MemPort) packet(b []byte, from netip.AddrPort) Packet {
	return Packet{Data: slices.Clone(b), From: from, Local: p.local(), Prefixes: slices.Clone(p.prefixes)}
}

// deliver: n.mu held. A full queue drops, as UDP does.
func (p *MemPort) deliver(pk Packet) {
	if p.closed {
		return
	}
	select {
	case p.ch <- pk:
	default:
	}
}

func (p *MemPort) Multicast(build func(local []netip.Addr) []byte) {
	p.net.mu.Lock()
	defer p.net.mu.Unlock()
	local := p.local()
	if p.closed || len(local) == 0 { // no interface with a usable address: nowhere to send
		return
	}
	b := build(local)
	if b == nil {
		return
	}
	p.sent++
	for _, q := range p.net.ports {
		if q != p {
			q.deliver(q.packet(b, p.from()))
		}
	}
}

// Sent is how many multicasts this port sent.
func (p *MemPort) Sent() int {
	p.net.mu.Lock()
	defer p.net.mu.Unlock()
	return p.sent
}

// SetAddrs changes the machine's interfaces (none: every interface gone).
func (p *MemPort) SetAddrs(addrs ...netip.Addr) {
	p.net.mu.Lock()
	p.prefixes = prefixesOf(addrs)
	p.net.mu.Unlock()
	select {
	case p.changed <- struct{}{}:
	default:
	}
}

func (p *MemPort) Close() error {
	p.net.mu.Lock()
	defer p.net.mu.Unlock()
	if !p.closed {
		p.closed = true
		close(p.ch)
	}
	return nil
}
