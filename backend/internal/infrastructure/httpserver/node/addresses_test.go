package node

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

func TestDialableOrder(t *testing.T) {
	x := Machine{Address: "192.0.2.1:7341",
		Known:     []string{"192.0.2.1:7341", "192.0.2.2:7341"},
		Announced: []string{"192.0.2.2:7341", "192.0.2.3:7341", "attic.local:7341"}}
	want := []string{"192.0.2.1:7341", "192.0.2.2:7341", "192.0.2.3:7341", "attic.local:7341"}
	if got := x.dialable(); !slices.Equal(got, want) {
		t.Fatalf("dialable = %v, want %v", got, want)
	}
	for i := range 20 {
		x.Announced = append(x.Announced, fmt.Sprintf("192.0.2.100:%d", 10000+i))
	}
	if n := len(x.dialable()); n != maxDial {
		t.Fatalf("dialable has %d, want at most %d", n, maxDial)
	}
}

func TestAnsweredAt(t *testing.T) {
	x := Machine{Address: "192.0.2.1:7341", Known: []string{"192.0.2.1:7341", "192.0.2.2:7341", "192.0.2.3:7341", "192.0.2.4:7341"}}
	y := answeredAt(x, "192.0.2.3:7341")
	if y.Address != "192.0.2.3:7341" || !slices.Equal(y.Known, []string{"192.0.2.3:7341", "192.0.2.1:7341", "192.0.2.2:7341", "192.0.2.4:7341"}) {
		t.Fatalf("moved to a known one: %+v", y)
	}
	z := answeredAt(y, "192.0.2.9:7341")
	if !slices.Equal(z.Known, []string{"192.0.2.9:7341", "192.0.2.3:7341", "192.0.2.1:7341", "192.0.2.2:7341"}) {
		t.Fatalf("a new one, the oldest goes: %v", z.Known)
	}
	if len(x.Known) != 4 || x.Known[0] != "192.0.2.1:7341" {
		t.Fatalf("answeredAt changed its argument: %v", x.Known)
	}
}

// The host name given when joining stays Address when the machine answers
// at an IP address: the IP goes beside it, and however many times DHCP
// moves the machine, the name is never pushed out of Known.
func TestAnsweredAtKeepsTheHostName(t *testing.T) {
	x := Machine{Address: "attic.lan:7341", Known: []string{"attic.lan:7341"}}
	y := answeredAt(x, "192.0.2.128:7341")
	if y.Address != "attic.lan:7341" || !slices.Equal(y.Known, []string{"192.0.2.128:7341", "attic.lan:7341"}) {
		t.Fatalf("answered at an IP: %+v", y)
	}
	for i := range 6 {
		y = answeredAt(y, fmt.Sprintf("192.0.2.%d:7341", 10+i))
	}
	if y.Address != "attic.lan:7341" || len(y.Known) != keepKnown || y.Known[0] != "192.0.2.15:7341" || y.Known[1] != "attic.lan:7341" {
		t.Fatalf("after six moves: %+v", y)
	}
	if d := y.dialable(); d[0] != "attic.lan:7341" {
		t.Fatalf("the name isn't dialled first: %v", d)
	}
	// Answering at its name again: the name first everywhere.
	z := answeredAt(y, "attic.lan:7341")
	if z.Address != "attic.lan:7341" || z.Known[0] != "attic.lan:7341" || len(z.Known) != keepKnown {
		t.Fatalf("at its name: %+v", z)
	}
	// A machine given by IP has no name: Address follows the answers.
	if w := answeredAt(Machine{Address: "192.0.2.1:7341", Known: []string{"192.0.2.1:7341"}}, "192.0.2.2:7341"); w.Address != "192.0.2.2:7341" {
		t.Fatalf("given by IP: %+v", w)
	}
}

func TestCleanAddresses(t *testing.T) {
	in := []string{
		"192.0.2.5:7341", "attic.local:7341", "[2001:db8::5]:7341",
		"192.0.2.5:7341",                                                      // twice
		"192.0.2.6", "192.0.2.6:0", "192.0.2.6:x", "192.0.2.6:70000", ":7341", // no port, bad ports, no host
		"0.0.0.0:7341", "[::]:7341", "224.0.0.251:7341", // unspecified, multicast
		strings.Repeat("a", 250) + ".lan:7341", // too long
	}
	want := []string{"192.0.2.5:7341", "attic.local:7341", "[2001:db8::5]:7341"}
	if got := cleanAddresses(in); !slices.Equal(got, want) {
		t.Fatalf("cleanAddresses = %v, want %v", got, want)
	}
	var many []string
	for i := range 20 {
		many = append(many, fmt.Sprintf("192.0.2.7:%d", 10000+i))
	}
	if n := len(cleanAddresses(many)); n != maxAnnounced {
		t.Fatalf("kept %d, want at most %d", n, maxAnnounced)
	}
}

// A machines.json from before known addresses: each address becomes the
// first known one, in memory at once and on disk once Run starts.
func TestMigrateMachinesJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "machines.json")
	old := `{"attic": {"name": "attic", "address": "192.0.2.5:7341", "caFingerprint": "sha256:00", "ca": "", "cert": "", "key": "", "joined": "2026-12-01T10:00:00Z"}}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &Manager{Name: "studio", Path: path}
	x, ok := m.Get("attic")
	if !ok || x.Address != "192.0.2.5:7341" || !slices.Equal(x.Known, []string{"192.0.2.5:7341"}) {
		t.Fatalf("read: %+v", x)
	}
	m.migrateFile()
	var onDisk map[string]Machine
	b, _ := os.ReadFile(path)
	if err := json.Unmarshal(b, &onDisk); err != nil {
		t.Fatal(err)
	}
	if got := onDisk["attic"]; got.Address != "192.0.2.5:7341" || !slices.Equal(got.Known, []string{"192.0.2.5:7341"}) || got.Joined.IsZero() {
		t.Fatalf("on disk: %+v", got)
	}
	// Nothing more to migrate: the file isn't written again.
	st, _ := os.Stat(path)
	time.Sleep(10 * time.Millisecond)
	m.migrateFile()
	if st2, _ := os.Stat(path); !st2.ModTime().Equal(st.ModTime()) {
		t.Fatal("migrated twice")
	}
}

// dialAll returns the first address that answers, without waiting for one
// that never does.
func TestDialAllTakesTheFirstAnswer(t *testing.T) {
	silent, err := net.Listen("tcp", "127.0.0.1:0") // accepts, never answers
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	go func() {
		for {
			c, err := silent.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()
	live := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Hello{Name: "attic", Addresses: []string{"192.0.2.5:7341"}})
	}))
	defer live.Close()
	closed, _ := net.Listen("tcp", "127.0.0.1:0")
	closedAddr := closed.Addr().String()
	closed.Close() // refused

	m := &Manager{Name: "studio"}
	c := live.Client() // trusts the test server only
	liveAddr := strings.TrimPrefix(live.URL, "https://")
	start := time.Now()
	a, err := m.dialAll(context.Background(), c, nil, []string{silent.Addr().String(), closedAddr, liveAddr}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if a.addr != liveAddr || a.hello.Name != "attic" {
		t.Fatalf("answer: %+v", a)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("took %s: waited for the silent address", d)
	}
	if _, err := m.dialAll(context.Background(), c, nil, []string{closedAddr}, time.Second); err == nil {
		t.Fatal("nothing answers, yet no error")
	}
}

// The heartbeat's dials skip dialFallback: on a link client (its dial
// wrapped), each address is dialled once, as it is, not walked through
// the machine's known addresses as well.
func TestDialAllDialsEachAddressAsItIs(t *testing.T) {
	live := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Hello{Name: "attic"})
	}))
	defer live.Close()
	liveAddr := strings.TrimPrefix(live.URL, "https://")
	m := &Manager{Name: "studio", Path: filepath.Join(t.TempDir(), "machines.json")}
	if err := m.put(Machine{Name: "attic", Address: "attic.invalid:7341", Known: []string{liveAddr}}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	dialled := map[string]int{}
	direct := func(ctx context.Context, network, addr string) (net.Conn, error) {
		mu.Lock()
		dialled[addr]++
		mu.Unlock()
		if addr != liveAddr {
			return nil, errors.New("no such host")
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	c := live.Client()
	tr := c.Transport.(*http.Transport)
	tr.DialContext = m.dialFallback("attic", direct) // as linkClient does
	if _, err := m.dialAll(context.Background(), c, direct, []string{"attic.invalid:7341", liveAddr}, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if dialled["attic.invalid:7341"] != 1 || dialled[liveAddr] != 1 {
		t.Fatalf("dials: %v, want each address once", dialled)
	}
}

// Every address answers: no dial's connection is left open, the losers'
// nor the winner's (the calls after it open their own on the client).
func TestDialAllLeavesNoLoserOpen(t *testing.T) {
	var mu sync.Mutex
	open := 0
	newLive := func() *httptest.Server {
		ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(Hello{Name: "attic"})
		}))
		ts.Config.ConnState = func(_ net.Conn, s http.ConnState) {
			mu.Lock()
			defer mu.Unlock()
			switch s {
			case http.StateNew:
				open++
			case http.StateClosed, http.StateHijacked:
				open--
			}
		}
		ts.StartTLS()
		t.Cleanup(ts.Close)
		return ts
	}
	a, b := newLive(), newLive()
	pool := x509.NewCertPool()
	pool.AddCert(a.Certificate())
	pool.AddCert(b.Certificate())
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	m := &Manager{Name: "studio"}
	addrs := []string{strings.TrimPrefix(a.URL, "https://"), strings.TrimPrefix(b.URL, "https://")}
	for range 5 {
		if _, err := m.dialAll(context.Background(), c, nil, addrs, 5*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	end := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		n := open
		mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("%d connections still open after the dials", n)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The pinned client closes connections nobody uses, after longer than the
// heartbeat that keeps the link's own one in use.
func TestPinnedClosesIdleConnections(t *testing.T) {
	tr := Pinned(nil, nil).Transport.(*http.Transport)
	if tr.IdleConnTimeout <= HeartbeatEvery {
		t.Fatalf("IdleConnTimeout %s, want more than the heartbeat %s", tr.IdleConnTimeout, HeartbeatEvery)
	}
}

// At start, a node device written before CAs were kept gets the CA this
// machine pins for it, so another machine of that name can't take its place.
func TestStartBackfillsNodeCAs(t *testing.T) {
	dir := t.TempDir()
	reg := &devices.Registry{Path: filepath.Join(dir, "devices.json"), Files: filestore.JSON{}}
	if err := reg.AddNode("attic", access.Act, "01", "aa", ""); err != nil {
		t.Fatal(err)
	}
	m := &Manager{Name: "studio", Path: filepath.Join(dir, "machines.json"), Devices: reg}
	if err := m.put(Machine{Name: "attic", Address: "192.0.2.5:7341", CAFingerprint: "ca-attic"}); err != nil {
		t.Fatal(err)
	}
	m.migrateFile()
	if d, _ := reg.Get("attic"); d.NodeCA != "ca-attic" || d.Scope != access.Act {
		t.Fatalf("after start: %+v", d)
	}
	if err := reg.AddNode("attic", access.Admin, "02", "bb", "ca-other"); !errors.Is(err, devices.ErrOtherNode) {
		t.Fatalf("another machine called attic: %v", err)
	}
}

// While the machine's host name is down (it doesn't resolve), a single call
// still goes through: the dial falls back to its known IP address, each
// try bounded, and the connection is kept for the next call. The machine
// keeps its name as its address.
func TestSingleCallFallsBackWhileTheNameIsDown(t *testing.T) {
	dir := t.TempDir()
	ca, err := pki.LoadOrCreateCA(filepath.Join(dir, "ca.pem"), pki.FileKeystore{Dir: filepath.Join(dir, "keys")}, "attic")
	if err != nil {
		t.Fatal(err)
	}
	server, err := ca.ServerCert(filepath.Join(dir, "server-cert.pem"), filepath.Join(dir, "server-key.pem"), []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int64
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeJSON(w, http.StatusOK, map[string]any{"key": "k1", "code": http.StatusAccepted})
	}))
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{server}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	ip := ts.Listener.Addr().String()

	m := &Manager{Name: "studio", Path: filepath.Join(t.TempDir(), "machines.json")}
	name := "attic.invalid:7341" // .invalid never resolves
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Cert.Raw})
	// studio's certificate at attic, as a join leaves it.
	if _, err := ca.ServerCert(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"), []string{"127.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	cert, _ := os.ReadFile(filepath.Join(dir, "cert.pem"))
	key, _ := os.ReadFile(filepath.Join(dir, "key.pem"))
	if err := m.put(Machine{Name: "attic", Address: name, Known: []string{name, ip}, CA: string(caPEM), CAFingerprint: ca.Fingerprint(),
		Cert: string(cert), Key: string(key)}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		c, x, err := m.linkClient("attic")
		if err != nil {
			t.Fatal(err)
		}
		if x.Address != name {
			t.Fatalf("the call goes to %s, want the name", x.Address)
		}
		start := time.Now()
		var a struct{ Code int }
		if _, err := post(context.Background(), c, "https://"+x.Address+"/node/v1/act", map[string]string{"key": "k1"}, &a); err != nil || a.Code != http.StatusAccepted {
			t.Fatalf("a single call while the name is down: %v %+v", err, a)
		}
		if d := time.Since(start); d > 2*FallbackDialTimeout {
			t.Errorf("the call took %v", d)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("attic got %d calls, want 2", calls.Load())
	}
	if x, _ := m.Get("attic"); x.Address != name {
		t.Fatalf("attic's address became %s", x.Address)
	}
}
