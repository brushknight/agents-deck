package mdns

// The real transport: UDP multicast, 224.0.0.251 and ff02::fb on port 5353,
// one socket per interface and address family.
//
// The system's responder (mDNSResponder on a Mac, Avahi on Linux) owns port
// 5353 too. net.ListenMulticastUDP shares the port: it sets SO_REUSEADDR,
// and SO_REUSEPORT on macOS and the BSDs, as those responders do. It also
// sets the socket's outgoing interface (IP_MULTICAST_IF) to the one it
// joins on, and turns multicast loopback off, so a deck never hears itself
// and each interface's announcement carries that interface's addresses.
// Questions go out with the QU bit off, so answers come back by multicast,
// which every socket on the port gets (a unicast answer would reach only
// one of them). On Linux a socket bound to the port also gets the groups
// other sockets joined on other interfaces unless IP_MULTICAST_ALL is off,
// so it is turned off there (multicast_linux.go): each socket hears its own
// interface only, as on macOS.
//
// Each packet comes with the receiving interface's prefixes, so Run can
// drop anything whose source isn't on that link (unicast to 5353 from
// elsewhere included).
//
// Interfaces come and go (Wi-Fi joins another network, a cable is pulled,
// a VPN comes up): they are read again every scanEvery, sockets for new
// ones opened, for gone ones closed, and Changed fires.

import (
	"errors"
	"log"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	group4 = netip.MustParseAddrPort("224.0.0.251:5353")
	group6 = netip.MustParseAddrPort("[ff02::fb]:5353")
)

const scanEvery = 10 * time.Second

// iface is a LAN interface and its prefixes (address and mask).
type iface struct {
	ifi      net.Interface
	prefixes []netip.Prefix
}

type udpSock struct {
	conn     *net.UDPConn
	v6       bool
	local    []netip.Addr   // u.mu: the interface's usable addresses
	prefixes []netip.Prefix // u.mu: the interface's prefixes, what is on its link
}

type udpTransport struct {
	mu      sync.Mutex
	socks   map[string]*udpSock // "4/en0#5", "6/en0#5"
	failed  map[string]string   // key → the error last logged for it
	closed  bool
	wg      sync.WaitGroup
	out     chan Packet
	changed chan struct{}
	done    chan struct{}
	logf    func(string, ...any)

	interfaces func() ([]iface, error)
	listen     func(network string, ifi *net.Interface, group *net.UDPAddr) (*net.UDPConn, error)
}

// ListenUDP opens the mDNS sockets on every LAN interface there is now,
// and keeps them in step with the interfaces until Close. No interface is
// not an error (a laptop with Wi-Fi off): sockets open when one comes.
func ListenUDP(logf func(string, ...any)) (Transport, error) {
	return listenWith(logf, lanInterfaces, net.ListenMulticastUDP, scanEvery), nil
}

func listenWith(logf func(string, ...any), ifs func() ([]iface, error),
	listen func(string, *net.Interface, *net.UDPAddr) (*net.UDPConn, error), every time.Duration) *udpTransport {
	if logf == nil {
		logf = log.Printf
	}
	u := &udpTransport{socks: map[string]*udpSock{}, failed: map[string]string{}, out: make(chan Packet, 64),
		changed: make(chan struct{}, 1), done: make(chan struct{}), logf: logf, interfaces: ifs, listen: listen}
	u.scan()
	u.wg.Add(1)
	go func() {
		defer u.wg.Done()
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-u.done:
				return
			case <-t.C:
				u.scan()
			}
		}
	}()
	return u
}

// lanInterfaces: up, multicast, not loopback or point-to-point (a VPN
// tunnel is one), with an address.
func lanInterfaces() ([]iface, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []iface
	for _, ifi := range ifs {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagMulticast == 0 ||
			ifi.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		as, err := ifi.Addrs()
		if err != nil {
			continue
		}
		var prefixes []netip.Prefix
		for _, a := range as {
			if p, err := netip.ParsePrefix(a.String()); err == nil && !p.Addr().IsLoopback() {
				prefixes = append(prefixes, netip.PrefixFrom(p.Addr().Unmap(), p.Bits()))
			}
		}
		if len(prefixes) > 0 {
			out = append(out, iface{ifi, prefixes})
		}
	}
	return out, nil
}

// scan opens and closes sockets to match the interfaces.
func (u *udpTransport) scan() {
	ifs, err := u.interfaces()
	if err != nil {
		u.logOnce("interfaces", err)
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed {
		return
	}
	want := map[string]bool{}
	changed := false
	for _, it := range ifs {
		var local []netip.Addr
		for _, p := range it.prefixes {
			if usable(p.Addr()) {
				local = append(local, p.Addr())
			}
		}
		for _, v6 := range []bool{false, true} {
			// An interface without a usable address of the family (only
			// link-local, say) gets no socket: nothing to announce there,
			// and no questions go out on it either.
			if !hasFamily(local, v6) {
				continue
			}
			key := sockKey(it.ifi, v6)
			want[key] = true
			if s := u.socks[key]; s != nil {
				if !slices.Equal(s.local, local) || !slices.Equal(s.prefixes, it.prefixes) {
					s.local, s.prefixes, changed = local, slices.Clone(it.prefixes), true
				}
				continue
			}
			network, g := "udp4", group4
			if v6 {
				network, g = "udp6", group6
			}
			ifi := it.ifi
			conn, err := u.listen(network, &ifi, net.UDPAddrFromAddrPort(g))
			if err != nil {
				u.logOnceLocked(key, err)
				continue
			}
			if err := multicastOwnInterfaceOnly(conn, v6); err != nil {
				u.logOnceLocked(key, err) // kept: Run's on-link check drops what comes from another link
			}
			delete(u.failed, key)
			s := &udpSock{conn: conn, v6: v6, local: local, prefixes: slices.Clone(it.prefixes)}
			u.socks[key] = s
			changed = true
			u.wg.Add(1)
			go u.read(s)
		}
	}
	for key, s := range u.socks {
		if !want[key] {
			_ = s.conn.Close()
			delete(u.socks, key)
			changed = true
		}
	}
	if changed {
		select {
		case u.changed <- struct{}{}:
		default:
		}
	}
}

func sockKey(ifi net.Interface, v6 bool) string {
	f := "4/"
	if v6 {
		f = "6/"
	}
	return f + ifi.Name + "#" + strconv.Itoa(ifi.Index)
}

func hasFamily(addrs []netip.Addr, v6 bool) bool {
	return slices.ContainsFunc(addrs, func(a netip.Addr) bool { return a.Is4() != v6 && !a.IsLoopback() })
}

func (u *udpTransport) logOnce(key string, err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.logOnceLocked(key, err)
}

func (u *udpTransport) logOnceLocked(key string, err error) {
	if u.failed[key] == err.Error() {
		return
	}
	u.failed[key] = err.Error()
	u.logf("lan discovery: %s: %v", strings.TrimPrefix(strings.TrimPrefix(key, "4/"), "6/"), err)
}

// read hands s's datagrams on until s is closed.
func (u *udpTransport) read(s *udpSock) {
	defer u.wg.Done()
	buf := make([]byte, maxPacket)
	for {
		n, from, err := s.conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			if isClosed(err) {
				return
			}
			select { // a passing error (an interface going down): don't spin
			case <-u.done:
				return
			case <-time.After(100 * time.Millisecond):
			}
			continue
		}
		u.mu.Lock()
		local, prefixes := slices.Clone(s.local), slices.Clone(s.prefixes)
		u.mu.Unlock()
		p := Packet{Data: slices.Clone(buf[:n]), From: netip.AddrPortFrom(from.Addr().Unmap(), from.Port()), Local: local, Prefixes: prefixes}
		select {
		case u.out <- p:
		case <-u.done:
			return
		default: // nobody keeps up: dropped, as UDP does
		}
	}
}

func isClosed(err error) bool { return errors.Is(err, net.ErrClosed) }

func (u *udpTransport) Packets() <-chan Packet   { return u.out }
func (u *udpTransport) Changed() <-chan struct{} { return u.changed }

func (u *udpTransport) Multicast(build func(local []netip.Addr) []byte) {
	u.mu.Lock()
	socks := make([]*udpSock, 0, len(u.socks))
	locals := make([][]netip.Addr, 0, len(u.socks))
	for _, s := range u.socks {
		socks, locals = append(socks, s), append(locals, slices.Clone(s.local))
	}
	u.mu.Unlock()
	for i, s := range socks {
		b := build(locals[i])
		if b == nil {
			continue
		}
		g := group4
		if s.v6 {
			g = group6
		}
		_, _ = s.conn.WriteToUDPAddrPort(b, g) // a failure (interface going down) is mended by the next scan
	}
}

func (u *udpTransport) Close() error {
	u.mu.Lock()
	if u.closed {
		u.mu.Unlock()
		return nil
	}
	u.closed = true
	close(u.done)
	for key, s := range u.socks {
		_ = s.conn.Close()
		delete(u.socks, key)
	}
	u.mu.Unlock()
	u.wg.Wait()
	close(u.out)
	return nil
}
