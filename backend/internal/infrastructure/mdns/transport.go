package mdns

import (
	"net/netip"
	"slices"
	"sync"
)

// Port is the mDNS port.
const Port = 5353

// Packet is one datagram that arrived: what, from where, and the addresses
// of the interface it came in on (what an answer to it announces).
type Packet struct {
	Data  []byte
	From  netip.AddrPort
	Local []netip.Addr
}

// Transport carries mDNS packets: UDP multicast on every LAN interface
// (ListenUDP), or memory in tests (MemNet).
type Transport interface {
	// Packets is every datagram that arrives; closed by Close.
	Packets() <-chan Packet
	// Multicast sends to the mDNS group on every interface; build makes the
	// packet for one interface from its addresses (nil: nothing to send there).
	Multicast(build func(local []netip.Addr) []byte)
	// Unicast sends b to one address (an answer to a legacy query).
	Unicast(b []byte, to netip.AddrPort)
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

// Join adds a machine with the given interface addresses.
func (n *MemNet) Join(addrs ...netip.Addr) *MemPort {
	p := &MemPort{net: n, local: addrs, ch: make(chan Packet, 64), changed: make(chan struct{}, 1)}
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
		q.deliver(Packet{Data: slices.Clone(b), From: from, Local: q.local})
	}
}

// MemPort is one machine on a MemNet.
type MemPort struct {
	net     *MemNet
	local   []netip.Addr // n.mu
	ch      chan Packet
	changed chan struct{}
	closed  bool // n.mu
	sent    int  // n.mu: multicasts sent
}

func (p *MemPort) Packets() <-chan Packet   { return p.ch }
func (p *MemPort) Changed() <-chan struct{} { return p.changed }

func (p *MemPort) from() netip.AddrPort {
	if len(p.local) == 0 {
		return netip.AddrPortFrom(netip.IPv4Unspecified(), Port)
	}
	return netip.AddrPortFrom(p.local[0], Port)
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
	if p.closed || len(p.local) == 0 { // no interface: nowhere to send
		return
	}
	b := build(slices.Clone(p.local))
	if b == nil {
		return
	}
	p.sent++
	for _, q := range p.net.ports {
		if q != p {
			q.deliver(Packet{Data: slices.Clone(b), From: p.from(), Local: slices.Clone(q.local)})
		}
	}
}

func (p *MemPort) Unicast(b []byte, to netip.AddrPort) {
	p.net.mu.Lock()
	defer p.net.mu.Unlock()
	for _, q := range p.net.ports {
		if q != p && slices.Contains(q.local, to.Addr()) {
			q.deliver(Packet{Data: slices.Clone(b), From: p.from(), Local: slices.Clone(q.local)})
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
	p.local = addrs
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
