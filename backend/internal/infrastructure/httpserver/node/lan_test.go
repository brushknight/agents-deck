package node

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/pem"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/workspace"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// machineServer is a machine's device listener on loopback: a CA, a server
// certificate from it, and a hello that answers with name.
func machineServer(t *testing.T, name string) (ca *pki.CA, addr string) {
	t.Helper()
	dir := t.TempDir()
	ca, err := pki.LoadOrCreateCA(filepath.Join(dir, "ca.pem"), pki.FileKeystore{Dir: filepath.Join(dir, "keys")}, name)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := ca.ServerCert(filepath.Join(dir, "server-cert.pem"), filepath.Join(dir, "server-key.pem"), []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Hello{Name: name, Fingerprint: ca.Fingerprint()})
	}))
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return ca, strings.TrimPrefix(ts.URL, "https://")
}

// deadAddr is a loopback address nothing listens on.
func deadAddr(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	a := l.Addr().String()
	l.Close()
	return a
}

// studioWith is this machine, with attic as a member last seen at old.
func studioWith(t *testing.T, atticCA *pki.CA, old string) *Manager {
	t.Helper()
	m := &Manager{Name: "studio", Path: filepath.Join(t.TempDir(), "machines.json")}
	m.tm = current() // the link's timings, as Run sets them
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: atticCA.Cert.Raw})
	// studio's certificate at attic, as a join leaves it (the link dials
	// only a machine whose join finished).
	dir := t.TempDir()
	if _, err := atticCA.ServerCert(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"), []string{"127.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	cert, err := os.ReadFile(filepath.Join(dir, "cert.pem"))
	if err != nil {
		t.Fatal(err)
	}
	key, err := os.ReadFile(filepath.Join(dir, "key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.put(Machine{Name: "attic", Address: old, Known: []string{old}, CA: string(caPEM),
		CAFingerprint: atticCA.Fingerprint(), Cert: string(cert), Key: string(key), Joined: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	return m
}

// logs captures the log while a test runs.
func logs(t *testing.T) func() string {
	var mu sync.Mutex
	var b bytes.Buffer
	log.SetOutput(writerFunc(func(p []byte) (int, error) { mu.Lock(); defer mu.Unlock(); return b.Write(p) }))
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return func() string { mu.Lock(); defer mu.Unlock(); return b.String() }
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// A member that came back with a new address announces it on the LAN: the
// address goes into its address set, the next dial reaches it there, and
// it becomes its address in machines.json.
func TestLANFoundMemberAddressJoinsItsSet(t *testing.T) {
	logs(t)
	atticCA, live := machineServer(t, "attic")
	old := deadAddr(t)
	m := studioWith(t, atticCA, old)
	ctx := context.Background()
	if err := m.beat(ctx, "attic"); err == nil {
		t.Fatal("reached attic at an address nothing listens on")
	}

	m.LANFound("attic", atticCA.Fingerprint(), []string{live}, "", false)
	if got := m.lanFor("attic"); !slices.Equal(got, []string{live}) {
		t.Fatalf("found addresses = %v", got)
	}
	x, _ := m.Get("attic")
	if d := x.dialable(m.lanFor("attic")...); !slices.Equal(d, []string{old, live}) {
		t.Fatalf("dialable = %v", d)
	}
	if err := m.beat(ctx, "attic"); err != nil {
		t.Fatalf("not reached at the address found on the LAN: %v", err)
	}
	x, _ = m.Get("attic")
	if x.Address != live || x.Known[0] != live {
		t.Fatalf("kept %+v", x)
	}

	// A goodbye takes the found address out; time takes it out too.
	m.LANFound("attic", atticCA.Fingerprint(), []string{live}, "", true)
	if got := m.lanFor("attic"); len(got) != 0 {
		t.Fatalf("after the goodbye: %v", got)
	}
	now := time.Now()
	m.SetClock(func() time.Time { return now })
	m.LANFound("attic", atticCA.Fingerprint(), []string{"192.0.2.5:7341"}, "", false)
	m.SetClock(func() time.Time { return now.Add(lanKeep) })
	if got := m.lanFor("attic"); len(got) != 0 {
		t.Fatalf("kept past lanKeep: %v", got)
	}
}

// A deck that announces a member's name with another CA is ignored and
// logged; a deck that copies the member's CA fingerprint into its TXT gets
// its address dialled, and the dial fails the pin: finding grants nothing.
func TestLANStrangerWithAMembersNameIsIgnored(t *testing.T) {
	out := logs(t)
	atticCA, atticAddr := machineServer(t, "attic")
	impostorCA, impostorAddr := machineServer(t, "attic") // calls itself attic, its own CA
	m := studioWith(t, atticCA, atticAddr)

	m.LANFound("attic", impostorCA.Fingerprint(), []string{impostorAddr}, "", false)
	m.LANFound("attic", impostorCA.Fingerprint(), []string{impostorAddr}, "", false)
	if got := m.lanFor("attic"); len(got) != 0 {
		t.Fatalf("a stranger's address joined attic's: %v", got)
	}
	if seen := m.SeenOnLAN(); len(seen) != 0 {
		t.Fatalf("a stranger with a member's name is seen as a deck to invite: %+v", seen)
	}
	if n := strings.Count(out(), "calls itself attic"); n != 1 {
		t.Fatalf("logged %d times, want once:\n%s", n, out())
	}

	// It lies about the CA too: the address is tried, the TLS pin refuses it.
	m2 := studioWith(t, atticCA, deadAddr(t))
	m2.LANFound("attic", atticCA.Fingerprint(), []string{impostorAddr}, "", false)
	err := m2.beat(context.Background(), "attic")
	if err == nil {
		t.Fatal("the impostor passed for attic")
	}
	if x, _ := m2.Get("attic"); x.Address == impostorAddr || slices.Contains(x.Known, impostorAddr) {
		t.Fatalf("the impostor's address was kept: %+v", x)
	}
}

// Decks that aren't members are only seen: listed, never added, never
// dialled; one that joins, says goodbye or goes quiet leaves the list.
func TestLANNonMembersAreOnlySeen(t *testing.T) {
	logs(t)
	atticCA, atticAddr := machineServer(t, "attic")
	renderCA, _ := machineServer(t, "renderer")
	m := studioWith(t, atticCA, atticAddr)
	now := time.Now()
	m.SetClock(func() time.Time { return now })

	m.LANFound("renderer", renderCA.Fingerprint(), []string{"192.0.2.7:7341"}, "", false)
	m.LANFound("studio", "sha256:00", []string{"192.0.2.8:7341"}, "", false)              // this machine's name, not its CA: a stranger
	m.LANFound("attic-old", atticCA.Fingerprint(), []string{"192.0.2.9:7341"}, "", false) // attic, renamed
	seen := m.SeenOnLAN()
	if len(seen) != 2 || seen[0].Name != "renderer" || seen[1].Name != "studio" ||
		!slices.Equal(seen[0].Addresses, []string{"192.0.2.7:7341"}) || seen[0].CA != renderCA.Fingerprint() {
		t.Fatalf("seen = %+v", seen)
	}
	if _, ok := m.Get("renderer"); ok {
		t.Fatal("a seen deck became a member")
	}
	if got := m.lanFor("renderer"); len(got) != 0 {
		t.Fatalf("a seen deck has found addresses: %v", got)
	}

	m.LANFound("studio", "sha256:00", nil, "", true) // goodbye
	if seen := m.SeenOnLAN(); len(seen) != 1 {
		t.Fatalf("after a goodbye: %+v", seen)
	}
	m.SetClock(func() time.Time { return now.Add(lanKeep) })
	if seen := m.SeenOnLAN(); len(seen) != 0 {
		t.Fatalf("kept past lanKeep: %+v", seen)
	}

	// Many decks: the list stays bounded.
	m.SetClock(nil)
	for i := range maxSeen + 10 {
		m.LANFound("deck-"+strings.Repeat("x", i%5)+string(rune('a'+i%26)), "sha256:"+strings.Repeat("0", i+1), nil, "", false)
	}
	if n := len(m.SeenOnLAN()); n > maxSeen {
		t.Fatalf("%d seen, want at most %d", n, maxSeen)
	}
}

// This machine's own announcement, heard on another interface, is nothing.
func TestLANSelfIgnored(t *testing.T) {
	logs(t)
	dir := t.TempDir()
	ca, err := pki.LoadOrCreateCA(filepath.Join(dir, "ca.pem"), pki.FileKeystore{Dir: filepath.Join(dir, "keys")}, "studio")
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{Name: "studio", CA: ca, Path: filepath.Join(dir, "machines.json")}
	m.LANFound("studio", ca.Fingerprint(), []string{"192.0.2.5:7341"}, "", false)
	if seen := m.SeenOnLAN(); len(seen) != 0 {
		t.Fatalf("seen itself: %+v", seen)
	}
}

// A member this machine isn't linked with yet (introduced by another
// member) is in the workspace: agentctl machines lists it as a member, so
// it isn't also "seen, not in this workspace". A removed one is.
func TestLANUnlinkedMembersAreNotSeen(t *testing.T) {
	logs(t)
	atticCA, atticAddr := machineServer(t, "attic")
	m := studioWith(t, atticCA, atticAddr)
	m.members = map[string]workspace.Member{
		"renderer": {Name: "renderer", CAFingerprint: "sha256:01", AddedBy: "attic"},
		"laptop":   {Name: "laptop", CAFingerprint: "sha256:02", AddedBy: "attic", Removed: true},
	}
	m.LANFound("renderer", "sha256:01", []string{"192.0.2.7:7341"}, "", false)
	m.LANFound("laptop", "sha256:02", []string{"192.0.2.8:7341"}, "", false)
	if seen := m.SeenOnLAN(); len(seen) != 1 || seen[0].Name != "laptop" {
		t.Fatalf("seen = %+v, want only the removed laptop", seen)
	}
}
