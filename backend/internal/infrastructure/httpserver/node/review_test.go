package node

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// fingerprint is a made-up CA fingerprint, one per i.
func fingerprint(i int) string {
	h := fmt.Sprintf("%064X", i)
	var parts []string
	for j := 0; j < 64; j += 2 {
		parts = append(parts, h[j:j+2])
	}
	return "sha256:" + strings.Join(parts, ":")
}

// From the P12 review: a LAN host announcing a member's name with ever-new
// CA fingerprints neither grows the impostors' map nor floods the log.
func TestLANImpostorFloodStaysBounded(t *testing.T) {
	out := logs(t)
	atticCA, addr := machineServer(t, "attic")
	m := studioWith(t, atticCA, addr)
	for i := range 5000 {
		m.LANFound("attic", fingerprint(i), []string{"192.0.2.9:7341"}, "", false)
	}
	if n := len(m.strangers); n > maxStrangers {
		t.Errorf("impostors' map has %d entries, want at most %d", n, maxStrangers)
	}
	if n := strings.Count(out(), "calls itself attic"); n != 1 {
		t.Errorf("logged %d lines for one name, want 1", n)
	}
}

// From the P12 review: anyone can copy a member's CA fingerprint (every
// announcement carries it). Rotating addresses under it never pushes out
// the address the member last answered a pinned dial at, logs once, and
// wakes the member's loop at most once per lanWakeEvery.
func TestLANCopycatCantEvictTheAnsweredAddress(t *testing.T) {
	out := logs(t)
	atticCA, live := machineServer(t, "attic")
	m := studioWith(t, atticCA, deadAddr(t))
	m.LANFound("attic", atticCA.Fingerprint(), []string{live}, "", false)
	if err := m.beat(t.Context(), "attic"); err != nil {
		t.Fatal(err)
	}
	if x, _ := m.Get("attic"); x.Address != live {
		t.Fatalf("attic answered at %s, want %s", x.Address, live)
	}
	for i := range 1000 {
		m.LANFound("attic", atticCA.Fingerprint(), []string{fmt.Sprintf("192.0.2.%d:%d", 1+i%250, 1000+i)}, "", false)
	}
	got := m.lanFor("attic")
	if !slices.Contains(got, live) || len(got) > maxLANAddrs {
		t.Errorf("found now: %v; want %s kept, at most %d", got, live, maxLANAddrs)
	}
	if n := strings.Count(out(), "is on the LAN at"); n > 1 {
		t.Errorf("logged 'is on the LAN' %d times, want once", n)
	}

	// Out of reach: the flood wakes its loop once, not once per packet.
	m2 := studioWith(t, atticCA, deadAddr(t))
	m2.lmu.Lock()
	wake := m2.peer("attic").wake
	m2.lmu.Unlock()
	woken := 0
	for i := range 200 {
		m2.LANFound("attic", atticCA.Fingerprint(), []string{fmt.Sprintf("192.0.2.%d:7341", 1+i)}, "", false)
		select {
		case <-wake:
			woken++
		default:
		}
	}
	if woken != 1 {
		t.Errorf("woken %d times, want 1 per %s", woken, lanWakeEvery)
	}
}

// Announcements don't read machines.json each time: the members come from
// memory (read again after lanIndexAge or a save), and the same
// announcement again within lanRepeat is dropped.
func TestLANMembersFromMemory(t *testing.T) {
	logs(t)
	atticCA, addr := machineServer(t, "attic")
	m := studioWith(t, atticCA, addr)
	now := time.Now()
	m.SetClock(func() time.Time { return now })
	m.LANFound("attic", atticCA.Fingerprint(), []string{"192.0.2.5:7341"}, "", false)
	if err := os.Remove(m.Path); err != nil { // read now, attic would be gone
		t.Fatal(err)
	}
	m.LANFound("attic", atticCA.Fingerprint(), []string{"192.0.2.6:7341"}, "", false)
	if got := m.lanFor("attic"); !slices.Contains(got, "192.0.2.6:7341") {
		t.Fatalf("machines.json was read again for an announcement: %v", got)
	}
	m.SetClock(func() time.Time { return now.Add(lanIndexAge) })
	m.LANFound("attic", atticCA.Fingerprint(), []string{"192.0.2.7:7341"}, "", false)
	if got := m.lanFor("attic"); slices.Contains(got, "192.0.2.7:7341") {
		t.Fatalf("the members weren't read again after %s: %v", lanIndexAge, got)
	}
	if seen := m.SeenOnLAN(); len(seen) != 1 || seen[0].Name != "attic" {
		t.Fatalf("attic, no longer a member, isn't seen: %+v", seen)
	}

	// The same announcement twice within lanRepeat counts once.
	m.LANFound("renderer", fingerprint(1), []string{"192.0.2.8:7341"}, "", false)
	m.LANFound("renderer", fingerprint(1), nil, "", true)
	m.LANFound("renderer", fingerprint(1), []string{"192.0.2.8:7341"}, "", false) // a repeat: dropped
	for _, d := range m.SeenOnLAN() {
		if d.Name == "renderer" {
			t.Fatal("a repeat within lanRepeat brought it back")
		}
	}
}

// InWorkspace: other members, or a join code that still works.
func TestInWorkspace(t *testing.T) {
	logs(t)
	atticCA, addr := machineServer(t, "attic")
	m := studioWith(t, atticCA, addr)
	if !m.InWorkspace() {
		t.Fatal("with a member: not in a workspace")
	}
	alone := &Manager{Name: "solo", CA: atticCA, Path: m.Path + ".none"}
	if alone.InWorkspace() {
		t.Fatal("alone, no code: in a workspace")
	}
	if _, _, err := alone.Invite(); err != nil {
		t.Fatal(err)
	}
	if !alone.InWorkspace() {
		t.Fatal("with a code out: not announcing")
	}
	alone.SetClock(func() time.Time { return time.Now().Add(JoinCodeTTL + time.Minute) })
	if alone.InWorkspace() {
		t.Fatal("the code expired: still in a workspace")
	}
}

// From the P12 recheck: the case discovery exists for. Attic moved, so the
// address machines.json protects is dead. A copycat spends the wake, then
// announces other addresses; attic's new address, announced from that same
// IP, stays, and the next dial reaches it.
func TestLANMovedMemberKeepsItsOwnAnnouncement(t *testing.T) {
	logs(t)
	atticCA, live := machineServer(t, "attic")
	m := studioWith(t, atticCA, deadAddr(t))
	liveIP, _, _ := strings.Cut(live, ":")
	m.LANFound("attic", atticCA.Fingerprint(), []string{"192.0.2.200:7341"}, "192.0.2.99", false) // the copycat spends the wake
	m.LANFound("attic", atticCA.Fingerprint(), []string{live}, liveIP, false)                     // attic, from its new address
	for i := range 4 {
		m.LANFound("attic", atticCA.Fingerprint(), []string{fmt.Sprintf("192.0.2.%d:7341", 10+i)}, "192.0.2.99", false)
	}
	got := m.lanFor("attic")
	if !slices.Contains(got, live) || len(got) > maxLANAddrs {
		t.Fatalf("found: %v; want %s kept, at most %d", got, live, maxLANAddrs)
	}
	if err := m.beat(t.Context(), "attic"); err != nil {
		t.Fatalf("the moved member wasn't reached: %v", err)
	}
	if x, _ := m.Get("attic"); x.Address != live {
		t.Fatalf("attic answered at %s, want %s", x.Address, live)
	}
}
