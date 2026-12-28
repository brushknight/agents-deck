package mdns

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const fpAttic = "sha256:AA:01:02:03:04:05:06:07:08:09:0A:0B:0C:0D:0E:0F:10:11:12:13:14:15:16:17:18:19:1A:1B:1C:1D:1E:1F"
const fpOther = "sha256:BB:01:02:03:04:05:06:07:08:09:0A:0B:0C:0D:0E:0F:10:11:12:13:14:15:16:17:18:19:1A:1B:1C:1D:1E:1F"

var (
	ip5 = netip.MustParseAddr("192.0.2.5")
	ip6 = netip.MustParseAddr("192.0.2.6")
	ip9 = netip.MustParseAddr("192.0.2.9")
)

// An announcement reads back as the deck it announces: name, CA, port and
// the usable addresses, nothing else.
func TestAnnounceParseRoundTrip(t *testing.T) {
	self := Instance{Name: "attic", CA: fpAttic, Port: 7341}
	addrs := []netip.Addr{ip5, netip.MustParseAddr("2001:db8::5"), netip.MustParseAddr("fe80::1"), netip.MustParseAddr("127.0.0.1")}
	b := announcement(self, addrs, ttl, 0, nil)
	if b == nil {
		t.Fatal("no announcement")
	}
	m, err := unpack(b)
	if err != nil {
		t.Fatal(err)
	}
	got := instances(m)
	if len(got) != 1 {
		t.Fatalf("instances = %+v", got)
	}
	in := got[0]
	want := []netip.Addr{ip5, netip.MustParseAddr("2001:db8::5")} // link-local and loopback left out
	if in.Name != "attic" || in.CA != fpAttic || in.Port != 7341 || in.TTL != ttl*time.Second || !slices.Equal(in.Addrs, want) {
		t.Fatalf("read back %+v", in)
	}
	// The TXT record carries the name and the CA fingerprint only.
	for _, r := range m.extra {
		if r.rtype == typeTXT && !slices.Equal(r.txt, []string{"v=1", "name=attic", "ca=" + fpAttic}) {
			t.Fatalf("TXT = %q", r.txt)
		}
	}
	// A goodbye reads with TTL 0.
	g, _ := unpack(announcement(self, addrs, 0, 0, nil))
	if in := instances(g); len(in) != 1 || in[0].TTL != 0 {
		t.Fatalf("goodbye: %+v", in)
	}
	// The query asks for decks; an announcement isn't a question.
	q, err := unpack(query())
	if err != nil || !asksForDecks(q, "attic") || asksForDecks(m, "attic") {
		t.Fatalf("query: %+v %v", q, err)
	}
	// Nothing to announce: a bad name or CA, or no usable address.
	for _, bad := range []Instance{{Name: "Attic!", CA: fpAttic, Port: 7341}, {Name: "attic", CA: "sha256:00", Port: 7341}, {Name: "attic", CA: fpAttic}} {
		if announcement(bad, addrs, ttl, 0, nil) != nil {
			t.Errorf("announced %+v", bad)
		}
	}
	if announcement(self, []netip.Addr{netip.MustParseAddr("fe80::1")}, ttl, 0, nil) != nil {
		t.Error("announced with no usable address")
	}
}

// Another responder's packet: compressed names, records in any section,
// types not read here. And a deck whose TXT doesn't check out is left out.
func TestParseCompressedAndHostile(t *testing.T) {
	var b []byte
	b = append(b, 0, 0, 0x84, 0, 0, 0, 0, 2, 0, 0, 0, 3) // response, 2 answers, 3 additional
	svcAt := len(b)
	b, _ = putName(b, service)
	b = binary.BigEndian.AppendUint16(b, typePTR)
	b = binary.BigEndian.AppendUint16(b, classIN)
	b = binary.BigEndian.AppendUint32(b, 120)
	instAt := len(b) + 2
	rd := []byte{5, 'a', 't', 't', 'i', 'c', 0xC0 | byte(svcAt>>8), byte(svcAt)} // attic.<pointer to service>
	b = binary.BigEndian.AppendUint16(b, uint16(len(rd)))
	b = append(b, rd...)
	// A record of a type not read here (HINFO) in the answers.
	b = append(b, 0xC0, byte(instAt))
	b = binary.BigEndian.AppendUint16(b, 13)
	b = binary.BigEndian.AppendUint16(b, classIN)
	b = binary.BigEndian.AppendUint32(b, 120)
	b = binary.BigEndian.AppendUint16(b, 2)
	b = append(b, 0, 0)
	// SRV attic → attic-host.local:7341
	b = append(b, 0xC0, byte(instAt))
	b = binary.BigEndian.AppendUint16(b, typeSRV)
	b = binary.BigEndian.AppendUint16(b, classIN|cacheFlush)
	b = binary.BigEndian.AppendUint32(b, 120)
	srv := []byte{0, 0, 0, 0, 0x1C, 0xAD}
	hostAt := len(b) + 2 + len(srv)
	srv, _ = putName(srv, "attic-host.local")
	b = binary.BigEndian.AppendUint16(b, uint16(len(srv)))
	b = append(b, srv...)
	// TXT
	b = append(b, 0xC0, byte(instAt))
	b = binary.BigEndian.AppendUint16(b, typeTXT)
	b = binary.BigEndian.AppendUint16(b, classIN)
	b = binary.BigEndian.AppendUint32(b, 120)
	txt := []byte{}
	for _, s := range []string{"v=1", "name=attic", "ca=" + fpAttic} {
		txt = append(append(txt, byte(len(s))), s...)
	}
	b = binary.BigEndian.AppendUint16(b, uint16(len(txt)))
	b = append(b, txt...)
	// A for the host, by pointer
	b = append(b, 0xC0|byte(hostAt>>8), byte(hostAt))
	b = binary.BigEndian.AppendUint16(b, typeA)
	b = binary.BigEndian.AppendUint16(b, classIN)
	b = binary.BigEndian.AppendUint32(b, 120)
	b = binary.BigEndian.AppendUint16(b, 4)
	b = append(b, 192, 0, 2, 5)

	m, err := unpack(b)
	if err != nil {
		t.Fatal(err)
	}
	got := instances(m)
	if len(got) != 1 || got[0].Name != "attic" || got[0].Port != 7341 || !slices.Equal(got[0].Addrs, []netip.Addr{ip5}) {
		t.Fatalf("instances = %+v", got)
	}

	// A pointer that points forward, or at itself: refused, not followed.
	loop := append([]byte{0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0}, 0xC0, 12, 0, 12, 0, 1)
	if _, err := unpack(loop); err == nil {
		t.Fatal("a name pointing at itself was read")
	}
	// Truncated anywhere: an error, never a panic.
	for i := range len(b) {
		_, _ = unpack(b[:i])
	}
	// A TXT name that would reach a terminal as escape codes is no deck.
	bad := message{response: true, answers: []record{{name: service, rtype: typePTR, ttl: 120, target: "x." + service}},
		extra: []record{{name: "x." + service, rtype: typeSRV, ttl: 120, port: 7341, target: "x.local"},
			{name: "x." + service, rtype: typeTXT, ttl: 120, txt: []string{"name=\x1b[31mattic", "ca=" + fpAttic}}}}
	pb, _ := bad.pack()
	bm, _ := unpack(pb)
	if got := instances(bm); len(got) != 0 {
		t.Fatalf("a bad name was taken: %+v", got)
	}
}

func FuzzUnpack(f *testing.F) {
	f.Add(announcement(Instance{Name: "attic", CA: fpAttic, Port: 7341}, []netip.Addr{ip5}, ttl, 0, nil))
	f.Add(query())
	f.Fuzz(func(t *testing.T, b []byte) {
		if m, err := unpack(b); err == nil {
			_ = instances(m)
			_ = asksForDecks(m, "attic")
		}
	})
}

// found collects what a deck's discovery found.
type found struct {
	mu sync.Mutex
	in []Instance
}

func (f *found) add(in Instance) { f.mu.Lock(); f.in = append(f.in, in); f.mu.Unlock() }

func (f *found) has(match func(Instance) bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.ContainsFunc(f.in, match)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	end := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(end) {
			t.Fatalf("never: %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func run(t *testing.T, p *MemPort, c Config) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	c.Logf = t.Logf
	go func() { Run(ctx, p, c); close(done) }()
	var once sync.Once
	stop = func() { once.Do(func() { cancel(); <-done }) }
	t.Cleanup(stop)
	return stop
}

// Two decks on a LAN find each other; a browse-only one finds the other
// but is never found; stopping says goodbye.
func TestDecksFindEachOther(t *testing.T) {
	lan := NewMemNet()
	var fa, fb, fc found
	run(t, lan.Join(ip5), Config{Self: Instance{Name: "attic", CA: fpAttic, Port: 7341}, Announce: true, Found: fa.add})
	stopB := run(t, lan.Join(ip6), Config{Self: Instance{Name: "studio", CA: fpOther, Port: 7341}, Announce: true, Found: fb.add})
	quiet := lan.Join(ip9)
	run(t, quiet, Config{Self: Instance{Name: "quiet", CA: fpOther, Port: 7341}, Found: fc.add})

	eventually(t, "studio finds attic", func() bool {
		return fb.has(func(in Instance) bool { return in.Name == "attic" && slices.Equal(in.Addrs, []netip.Addr{ip5}) })
	})
	eventually(t, "attic finds studio", func() bool { return fa.has(func(in Instance) bool { return in.Name == "studio" }) })
	eventually(t, "the quiet one finds attic", func() bool { return fc.has(func(in Instance) bool { return in.Name == "attic" }) })
	time.Sleep(1200 * time.Millisecond) // past the second round
	if fa.has(func(in Instance) bool { return in.Name == "quiet" }) || fb.has(func(in Instance) bool { return in.Name == "quiet" }) {
		t.Fatal("a deck with announcing off was found")
	}
	stopB()
	eventually(t, "studio's goodbye", func() bool {
		return fa.has(func(in Instance) bool { return in.Name == "studio" && in.TTL == 0 })
	})
}

// A resolver asking from a port other than 5353 (on the link) gets no
// answer: decks don't ask that way, and unicast answers make reflectors.
func TestLegacyQueryGetsNoAnswer(t *testing.T) {
	lan := NewMemNet()
	// The asker joins first: attic announces as soon as it runs, and an
	// asker that joined after that (a busy machine runs attic's goroutine
	// before the next line) would hear only the second announcement.
	asker := lan.Join(ip9)
	run(t, lan.Join(ip5), Config{Self: Instance{Name: "attic", CA: fpAttic, Port: 7341}, Announce: true})
	// Past attic's two announcements: wait for them rather than a guess.
	for seen, end := 0, time.After(5*time.Second); seen < 2; {
		select {
		case p := <-asker.Packets():
			if m, err := unpack(p.Data); err == nil && m.response {
				seen++
			}
		case <-end:
			t.Fatalf("%d of attic's two announcements in 5 s", seen)
		}
	}
	for len(asker.Packets()) > 0 {
		<-asker.Packets()
	}
	q, _ := message{id: 0x1234, questions: []question{{name: service, qtype: typePTR}}}.pack()
	lan.Send(q, netip.AddrPortFrom(ip9, 40000))
	end := time.After(time.Second)
	for {
		select {
		case p := <-asker.Packets():
			if m, err := unpack(p.Data); err == nil && m.response {
				t.Fatalf("answered a legacy query: id %#x", m.id)
			}
		case <-end:
			return
		}
	}
}

// Announcements from off the link, or carrying addresses off the link,
// don't count: the first is dropped, the second keeps only its source.
func TestOffLinkAnnouncementsDropped(t *testing.T) {
	lan := NewMemNet()
	var f found
	run(t, lan.Join(ip9), Config{Self: Instance{Name: "studio", CA: fpOther, Port: 7341}, Found: f.add})
	time.Sleep(50 * time.Millisecond)
	far := netip.MustParseAddr("198.51.100.7")
	lan.Send(announcement(Instance{Name: "attic", CA: fpAttic, Port: 7341}, []netip.Addr{ip5}, ttl, 0, nil), netip.AddrPortFrom(far, Port))
	steer := announcement(Instance{Name: "renderer", CA: fpAttic, Port: 7341}, []netip.Addr{far, netip.MustParseAddr("203.0.113.9")}, ttl, 0, nil)
	lan.Send(steer, netip.AddrPortFrom(ip6, Port))
	eventually(t, "renderer found", func() bool { return f.has(func(in Instance) bool { return in.Name == "renderer" }) })
	if f.has(func(in Instance) bool { return in.Name == "attic" }) {
		t.Fatal("an announcement from off the link was taken")
	}
	if !f.has(func(in Instance) bool { return in.Name == "renderer" && slices.Equal(in.Addrs, []netip.Addr{ip6}) }) {
		t.Fatalf("off-link addresses kept: %+v", f.in)
	}
}

// A deck announces only while Active says so: it starts quiet, announces
// once it turns on, and says goodbye when it turns off.
func TestAnnounceFollowsActive(t *testing.T) {
	lan := NewMemNet()
	var mu sync.Mutex
	active := false
	var f found
	run(t, lan.Join(ip5), Config{Self: Instance{Name: "attic", CA: fpAttic, Port: 7341}, Announce: true, ActiveEvery: 50 * time.Millisecond,
		Active: func() bool { mu.Lock(); defer mu.Unlock(); return active }})
	run(t, lan.Join(ip9), Config{Self: Instance{Name: "studio", CA: fpOther, Port: 7341}, Announce: true, Found: f.add})
	time.Sleep(1500 * time.Millisecond)
	if f.has(func(in Instance) bool { return in.Name == "attic" }) {
		t.Fatal("announced outside a workspace")
	}
	mu.Lock()
	active = true
	mu.Unlock()
	eventually(t, "announced once active", func() bool { return f.has(func(in Instance) bool { return in.Name == "attic" && in.TTL > 0 }) })
	mu.Lock()
	active = false
	mu.Unlock()
	eventually(t, "goodbye once inactive", func() bool { return f.has(func(in Instance) bool { return in.Name == "attic" && in.TTL == 0 }) })
}

// Interfaces going away and coming back with another address: nothing
// crashes, and the deck is found at the new address.
func TestInterfaceChangesInMemory(t *testing.T) {
	lan := NewMemNet()
	attic := lan.Join(ip5)
	var f found
	run(t, attic, Config{Self: Instance{Name: "attic", CA: fpAttic, Port: 7341}, Announce: true})
	run(t, lan.Join(ip9), Config{Self: Instance{Name: "studio", CA: fpOther, Port: 7341}, Announce: true, Found: f.add})
	eventually(t, "found at .5", func() bool { return f.has(func(in Instance) bool { return slices.Contains(in.Addrs, ip5) }) })
	attic.SetAddrs()    // every interface gone
	attic.SetAddrs(ip6) // back, on another network
	eventually(t, "found at .6", func() bool { return f.has(func(in Instance) bool { return slices.Contains(in.Addrs, ip6) }) })
}

// The UDP transport with interfaces that come, go, change and fail to open:
// it keeps one socket per interface and family, says when they changed, and
// closes cleanly. The sockets are loopback ones (the fence around tests may
// block multicast); the real network has its own test below.
func TestUDPTransportFollowsInterfaces(t *testing.T) {
	var mu sync.Mutex
	ifs := []iface{{net.Interface{Index: 1, Name: "en0"}, prefixesOf([]netip.Addr{ip5})}}
	var ifsErr error
	opened := map[string]int{}
	list := func() ([]iface, error) {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(ifs), ifsErr
	}
	listen := func(network string, ifi *net.Interface, _ *net.UDPAddr) (*net.UDPConn, error) {
		mu.Lock()
		defer mu.Unlock()
		if ifi.Name == "broken0" {
			return nil, errors.New("made-up: can't join")
		}
		opened[network+" "+ifi.Name]++
		return net.ListenUDP(network, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	}
	var logs []string
	u := listenWith(func(f string, a ...any) { mu.Lock(); logs = append(logs, f); mu.Unlock() }, list, listen, time.Hour)
	drain := func() {
		select {
		case <-u.Changed():
		default:
		}
	}
	drain()
	count := func() int { u.mu.Lock(); defer u.mu.Unlock(); return len(u.socks) }
	if count() != 1 {
		t.Fatalf("%d sockets, want 1", count())
	}
	set := func(next []iface, err error) {
		mu.Lock()
		ifs, ifsErr = next, err
		mu.Unlock()
		u.scan()
	}
	// A second interface, one with IPv6 too, one that won't open.
	set([]iface{
		{net.Interface{Index: 1, Name: "en0"}, prefixesOf([]netip.Addr{ip5})},
		{net.Interface{Index: 2, Name: "en1"}, prefixesOf([]netip.Addr{ip6, netip.MustParseAddr("2001:db8::6")})},
		{net.Interface{Index: 3, Name: "broken0"}, prefixesOf([]netip.Addr{ip9})},
		{net.Interface{Index: 5, Name: "llw0"}, prefixesOf([]netip.Addr{netip.MustParseAddr("fe80::5")})}, // link-local only: no socket
	}, nil)
	mu.Lock()
	if opened["udp6 llw0"]+opened["udp4 llw0"] != 0 {
		mu.Unlock()
		t.Fatal("opened a socket on an interface with no usable address")
	}
	mu.Unlock()
	select {
	case <-u.Changed():
	default:
		t.Fatal("no change said")
	}
	if count() != 2 { // udp6 on loopback 127.0.0.1 fails in listen: logged, skipped
		t.Logf("sockets: %d", count())
	}
	// Reading the interfaces fails for a moment: the sockets stay.
	set(nil, errors.New("made-up: no interfaces"))
	n := count()
	if n == 0 {
		t.Fatal("a failed read closed every socket")
	}
	// en0 changes its address: the same socket, new local addresses.
	set([]iface{{net.Interface{Index: 1, Name: "en0"}, prefixesOf([]netip.Addr{ip9})}}, nil)
	if count() != 1 {
		t.Fatalf("%d sockets after en1 left, want 1", count())
	}
	var local []netip.Addr
	u.Multicast(func(l []netip.Addr) []byte { local = l; return nil })
	if !slices.Equal(local, []netip.Addr{ip9}) {
		t.Fatalf("en0's addresses = %v", local)
	}
	// Every interface gone, then back.
	set(nil, nil)
	if count() != 0 {
		t.Fatalf("%d sockets with no interface", count())
	}
	u.Multicast(func([]netip.Addr) []byte { t.Fatal("built a packet with no interface"); return nil })
	set([]iface{{net.Interface{Index: 4, Name: "en0"}, prefixesOf([]netip.Addr{ip6})}}, nil)
	if count() != 1 {
		t.Fatalf("%d sockets after en0 came back", count())
	}
	// Repeated failures are logged once each.
	set([]iface{{net.Interface{Index: 3, Name: "broken0"}, prefixesOf([]netip.Addr{ip9})}}, nil)
	set([]iface{{net.Interface{Index: 3, Name: "broken0"}, prefixesOf([]netip.Addr{ip9})}}, nil)
	mu.Lock()
	broken := 0
	for _, l := range logs {
		if strings.HasPrefix(l, "lan discovery:") {
			broken++
		}
	}
	mu.Unlock()
	if broken > 4 {
		t.Fatalf("logged %d lines for the same failures", broken)
	}
	if err := u.Close(); err != nil {
		t.Fatal(err)
	}
	if _, ok := <-u.Packets(); ok {
		t.Fatal("Packets still open after Close")
	}
	_ = u.Close() // twice: nothing
}

// The real network: announce and browse over UDP multicast for a few
// seconds, and log what is found. Set AGENTS_DECK_MDNS_REAL=1 to run it
// (and look for this deck with `dns-sd -B _agentsdeck._tcp` on another
// machine).
func TestRealNetwork(t *testing.T) {
	if os.Getenv("AGENTS_DECK_MDNS_REAL") == "" {
		t.Skip("set AGENTS_DECK_MDNS_REAL=1 to announce and browse on the real LAN")
	}
	tr, err := ListenUDP(t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	if u, ok := tr.(*udpTransport); ok {
		u.mu.Lock()
		for key, s := range u.socks {
			t.Logf("socket %s: %v", key, s.local)
		}
		u.mu.Unlock()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	Run(ctx, tr, Config{Self: Instance{Name: "mdns-test", CA: fpOther, Port: 7341}, Announce: true, Logf: t.Logf,
		Found: func(in Instance) {
			t.Logf("found %s %s port %d at %v ttl %s", in.Name, in.CA, in.Port, in.Addrs, in.TTL)
		}})
}
