package node

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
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
	a, err := m.dialAll(context.Background(), c, []string{silent.Addr().String(), closedAddr, liveAddr}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if a.addr != liveAddr || a.hello.Name != "attic" {
		t.Fatalf("answer: %+v", a)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("took %s: waited for the silent address", d)
	}
	if _, err := m.dialAll(context.Background(), c, []string{closedAddr}, time.Second); err == nil {
		t.Fatal("nothing answers, yet no error")
	}
}
