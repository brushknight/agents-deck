package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/workspace"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

// trio links studio, attic and garage: attic joins studio, garage joins
// attic and is introduced to studio. All three run their links.
func trio(t *testing.T) (a, b, c *deck) {
	t.Helper()
	ds := decks(t, "studio", "attic", "garage")
	a, b, c = ds[0], ds[1], ds[2]
	join(t, a, b, a.addr)
	for _, d := range ds {
		d.run(t)
	}
	join(t, b, c, b.addr)
	waitFor(t, "all three linked", 10*time.Second, func() bool { return linked(t, a, c) && linked(t, b, c) && linked(t, a, b) })
	waitFor(t, "the same member list everywhere", 10*time.Second, func() bool {
		return memberNames(a) == "attic,garage,studio" && memberNames(b) == memberNames(a) && memberNames(c) == memberNames(a)
	})
	return a, b, c
}

// leftLog records what OnLeft was called with.
type leftLog struct {
	mu   sync.Mutex
	whys []string
}

func watchLeft(d *deck) *leftLog {
	l := &leftLog{}
	d.s.Node.OnLeft = func(why string) { l.mu.Lock(); l.whys = append(l.whys, why); l.mu.Unlock() }
	return l
}

func (l *leftLog) said() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.whys, "; ")
}

// certFor is the client certificate d holds on another machine.
func certFor(t *testing.T, d *deck, on string) tls.Certificate {
	t.Helper()
	x, ok := d.s.Node.Get(on)
	if !ok {
		t.Fatalf("%s isn't linked with %s", d.s.Node.Name, on)
	}
	c, err := tls.X509KeyPair([]byte(x.Cert), []byte(x.Key))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// gone: d isn't linked with name, has no device for it, and lists it as
// removed, not as a member.
func gone(d *deck, name string) bool {
	if _, ok := d.s.Node.Get(name); ok {
		return false
	}
	if _, ok := d.s.Devices.Get(name); ok {
		return false
	}
	if strings.Contains(","+memberNames(d)+",", ","+name+",") {
		return false
	}
	for _, r := range d.s.Node.Removals() {
		if r.Name == name {
			return true
		}
	}
	return false
}

// left: d is linked with nobody and lists no member.
func left(d *deck) bool { return len(d.s.Node.List()) == 0 && memberNames(d) == "" }

// cutOff puts y out of reach both ways: the others reach it, and it
// reaches them, only through relays, which go down now. back brings them
// up again on the same addresses.
//
// Every address one machine keeps for another must lead through a relay,
// or the heartbeat's fallback reaches the other anyway: its Address and
// Known (SetAddress), and also what it announced, which SetAddress keeps.
// garage holds studio's direct address as announced from its
// introduction, and studio's hellos carry none to replace it. So each
// machine announces its relay while the relays are up, and cutOff waits
// until every side holds only relay addresses before the relays go down,
// then until every side sees the other out of reach. A write under way
// that puts another address back (a hello that answered at the old one)
// is undone by setting the addresses again.
func cutOff(t *testing.T, y *deck, others ...*deck) (back func()) {
	t.Helper()
	in := newRelay(t, y.addr)
	var outs []*relay
	for _, o := range others {
		outs = append(outs, newRelay(t, o.addr))
	}
	inAddr := in.addr
	var outAddrs []string
	for _, r := range outs {
		outAddrs = append(outAddrs, r.addr)
	}
	announced := map[*deck]*[]string{y: y.announcing.Swap(&[]string{inAddr})}
	for i, o := range others {
		announced[o] = o.announcing.Swap(&[]string{outAddrs[i]})
	}
	set := func() {
		for i, o := range others {
			if err := o.s.Node.SetAddress(y.s.Node.Name, inAddr); err != nil {
				t.Fatal(err)
			}
			if err := y.s.Node.SetAddress(o.s.Node.Name, outAddrs[i]); err != nil {
				t.Fatal(err)
			}
		}
	}
	// only: d reaches name at addr alone, announced included.
	only := func(d *deck, name, addr string) bool {
		x, ok := d.s.Node.Get(name)
		return ok && x.Address == addr && len(x.Known) == 1 && x.Known[0] == addr &&
			(len(x.Announced) == 0 || len(x.Announced) == 1 && x.Announced[0] == addr)
	}
	allOnly := func() bool {
		ok := true
		for i, o := range others {
			if !only(o, y.s.Node.Name, inAddr) || !only(y, o.s.Node.Name, outAddrs[i]) {
				ok = false
			}
		}
		if !ok {
			set() // a write under way put another address back
		}
		return ok
	}
	set()
	waitFor(t, y.s.Node.Name+"'s links on relay addresses only", 10*time.Second, allOnly)
	in.down()
	for _, r := range outs {
		r.down()
	}
	waitFor(t, y.s.Node.Name+" cut off both ways", node.AwayAfter+10*time.Second, func() bool {
		if !allOnly() {
			return false
		}
		for _, o := range others {
			if reachable(o, y.s.Node.Name) || reachable(y, o.s.Node.Name) {
				return false
			}
		}
		return true
	})
	return func() {
		for d, a := range announced {
			d.announcing.Store(a)
		}
		in.up(t, inAddr)
		for i, r := range outs {
			r.up(t, outAddrs[i])
		}
	}
}

// pushTo sends records to d's /node/v1/members with from's certificate.
func pushTo(t *testing.T, from, to *deck, recs []workspace.Member) int {
	t.Helper()
	x, ok := from.s.Node.Get(to.s.Node.Name)
	if !ok {
		t.Fatalf("%s isn't linked with %s", from.s.Node.Name, to.s.Node.Name)
	}
	c, err := from.s.Node.Client(x)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"members": recs})
	resp, err := c.Post("https://"+to.addr+"/node/v1/members", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// A removal on one member reaches the third: every member forgets the
// machine and refuses its certificate, the machine itself is told and
// leaves, and a stale copy of its record can't bring it back.
func TestRemovalReachesEveryMember(t *testing.T) {
	fast(t)
	a, b, c := trio(t)
	gLeft := watchLeft(c)
	onStudio, onAttic := certFor(t, c, "studio"), certFor(t, c, "attic")
	var stale workspace.Member
	for _, m := range b.s.Node.Members() {
		if m.Name == "garage" {
			stale = m
		}
	}

	told, err := a.s.Node.Remove(context.Background(), "garage")
	if err != nil || !told {
		t.Fatalf("remove: told %v, %v", told, err)
	}
	waitFor(t, "attic forgetting garage", 10*time.Second, func() bool { return gone(b, "garage") })
	if !gone(a, "garage") {
		t.Fatal("studio still has garage")
	}
	waitFor(t, "garage leaving", 10*time.Second, func() bool {
		return left(c) && gLeft.said() == "removed from the workspace by studio"
	})
	if code := a.hello(t, nil, &onStudio); code != 0 {
		t.Errorf("studio let garage's certificate in: %d", code)
	}
	if code := b.hello(t, nil, &onAttic); code != 0 {
		t.Errorf("attic let garage's certificate in: %d", code)
	}
	if !linked(t, a, b) {
		t.Fatal("studio and attic lost their link")
	}

	// A stale copy of garage's record, from a member: refused.
	if code := pushTo(t, b, a, []workspace.Member{stale}); code != http.StatusOK {
		t.Fatalf("push: %d", code)
	}
	if !gone(a, "garage") {
		t.Fatal("a stale copy brought garage back on studio")
	}
	// forget drops garage first and writes the audit line last, so gone
	// can be true a moment before the line is there.
	waitFor(t, "attic's audit log saying who removed garage", 5*time.Second, func() bool {
		log, _ := os.ReadFile(b.s.Audit.Path)
		return strings.Contains(string(log), "removed from the workspace by studio")
	})
}

// A member out of reach when a machine is removed learns it from the list
// when it is back, not from the removed machine (which is gone by then).
func TestRemovalReachesAnAwayMember(t *testing.T) {
	fast(t)
	a, b, c := trio(t)
	back := cutOff(t, b, a, c) // attic is out of reach

	if _, err := a.s.Node.Remove(context.Background(), "garage"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "garage leaving", 10*time.Second, func() bool { return left(c) })
	c.ts.Close() // garage is gone for good: attic can't ask it
	time.Sleep(500 * time.Millisecond)
	if _, ok := b.s.Node.Get("garage"); !ok {
		t.Fatal("attic heard of the removal while it was out of reach")
	}

	back()
	waitFor(t, "attic forgetting garage once back", 15*time.Second, func() bool { return gone(b, "garage") })
	if !linked(t, a, b) {
		t.Fatal("studio and attic lost their link")
	}
}

// A machine out of reach when it is removed finds every member refusing it
// when it is back, asks, learns it was removed, and leaves.
func TestRemovedMachineLearnsOnReturn(t *testing.T) {
	fast(t)
	a, b, c := trio(t)
	gLeft := watchLeft(c)
	back := cutOff(t, c, a, b) // garage is out of reach

	told, err := a.s.Node.Remove(context.Background(), "garage")
	if err != nil || told {
		t.Fatalf("remove: told %v, %v", told, err)
	}
	waitFor(t, "attic forgetting garage", 10*time.Second, func() bool { return gone(b, "garage") })
	if left(c) {
		t.Fatal("garage heard while out of reach")
	}

	back()
	waitFor(t, "garage leaving once back", 15*time.Second, func() bool {
		return left(c) && strings.Contains(gLeft.said(), "removed from the workspace by studio")
	})
	la, _ := os.ReadFile(a.s.Audit.Path)
	lb, _ := os.ReadFile(b.s.Audit.Path)
	if !strings.Contains(string(la)+string(lb), `"action":"removed","status":200,"detail":"told it of the removal of garage`) {
		t.Errorf("no member's audit log says it told garage: %s\n%s", la, lb)
	}
}

// A machine without admin scope can remove a machine from its own side
// only: the other members keep it, and so does the machine itself.
func TestNonAdminCantRemove(t *testing.T) {
	fast(t)
	a, b, c := trio(t)
	for _, d := range []*deck{a, c} {
		if err := d.s.Devices.SetScope("attic", access.Act); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.s.Node.Remove(context.Background(), "garage"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	if !linked(t, a, c) {
		t.Fatal("studio dropped garage on an act machine's word")
	}
	if !strings.Contains(memberNames(a), "garage") || !strings.Contains(memberNames(c), "garage") {
		t.Fatalf("members: studio %s, garage %s", memberNames(a), memberNames(c))
	}
	for _, r := range a.s.Node.Removals() {
		t.Errorf("studio keeps a removal: %+v", r)
	}
}

// Leaving tells every member, including one out of reach when it left
// (it hears from the others), and a machine removed earlier can join again
// with a fresh code: its new record wins over the removal everywhere.
func TestLeaveReachesEveryMemberAndFreshJoin(t *testing.T) {
	fast(t)
	a, b, c := trio(t)
	gLeft := watchLeft(c)
	back := cutOff(t, b, a, c) // attic is out of reach

	names, err := c.s.Node.Leave(context.Background())
	if err != nil || len(names) != 2 {
		t.Fatalf("leave: %v %v", names, err)
	}
	if gLeft.said() != "left the workspace" {
		t.Errorf("garage's onLeft: %q", gLeft.said())
	}
	waitFor(t, "studio forgetting garage", 10*time.Second, func() bool { return gone(a, "garage") })
	back()
	waitFor(t, "attic forgetting garage once back", 15*time.Second, func() bool { return gone(b, "garage") })

	// Garage joins again, with a code from attic.
	join(t, b, c, b.addr)
	waitFor(t, "garage linked with studio again", 15*time.Second, func() bool { return linked(t, a, c) && linked(t, b, c) })
	waitFor(t, "garage a member everywhere", 10*time.Second, func() bool {
		return memberNames(a) == "attic,garage,studio" && memberNames(b) == memberNames(a) && memberNames(c) == memberNames(a)
	})
	for _, d := range []*deck{a, b, c} {
		if rs := d.s.Node.Removals(); len(rs) != 0 {
			t.Errorf("%s still keeps removals: %+v", d.s.Node.Name, rs)
		}
	}
}

// A machine whose clock is behind dates its own record after the member
// it joined has seen: it takes that member's clock from a hello before it
// writes it, so a removal the member holds can't be newer than it.
func TestJoinerDatesItsRecordAfterTheMembersClock(t *testing.T) {
	ds := decks(t, "studio", "garage")
	a, c := ds[0], ds[1]
	c.s.Node.SetClock(func() time.Time { return time.Now().Add(-time.Minute) })
	join(t, a, c, a.addr)
	before := a.s.Node.HLC().Now()
	var own workspace.Member
	for _, m := range c.s.Node.Members() {
		if m.Name == "garage" {
			own = m
		}
	}
	if own.AddedBy != "garage" {
		t.Fatalf("garage's own record: %+v", own)
	}
	if own.Added.Time().Before(before.Time().Add(-5 * time.Second)) {
		t.Fatalf("garage dated its own record %s, studio's clock is at %s", own.Added, before)
	}
}
