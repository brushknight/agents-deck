package devices

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

func TestRegistry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "devices.json")
	r := &Registry{Path: path, Files: filestore.JSON{}}
	if err := r.AddNetwork("Desk Panel", access.Act, "ab", "sha256:00"); err == nil {
		t.Error("bad name accepted")
	}
	if err := r.AddNetwork("desk-panel", access.Act, "ab", "sha256:00"); err != nil {
		t.Fatal(err)
	}
	if d, ok := r.ByCertSerial("ab"); !ok || d.Name != "desk-panel" || d.Scope != access.Act {
		t.Fatalf("by serial: %+v %v", d, ok)
	}
	// Persisted.
	r2 := &Registry{Path: path, Files: filestore.JSON{}}
	if _, ok := r2.ByCertSerial("ab"); !ok {
		t.Fatal("not saved")
	}
	if err := r2.Revoke("desk-panel"); err != nil {
		t.Fatal(err)
	}
	if _, ok := r2.ByCertSerial("ab"); ok {
		t.Error("revoked device still active")
	}
	// Re-pairing the name replaces the certificate and un-revokes.
	_ = r2.AddNetwork("desk-panel", access.Act, "cd", "sha256:01")
	if _, ok := r2.ByCertSerial("ab"); ok {
		t.Error("old certificate still works after re-pairing")
	}
	if _, ok := r2.ByCertSerial("cd"); !ok {
		t.Error("new certificate rejected")
	}
}

func TestBoards(t *testing.T) {
	r := &Registry{Path: filepath.Join(t.TempDir(), "devices.json"), Files: filestore.JSON{}}
	d, err := r.Board("24:6F:28:3F:A9:C1", "OLED Tile", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "oled-tile-3fa9c1" || d.Active() || d.Scope != access.View {
		t.Fatalf("new board: %+v", d)
	}
	if err := r.Approve(d.Name); err != nil {
		t.Fatal(err)
	}
	again, _ := r.Board("24:6F:28:3F:A9:C1", "OLED Tile", "1.1.0")
	if !again.Active() || again.Firmware != "1.1.0" || again.Name != d.Name {
		t.Fatalf("known board: %+v", again)
	}
	other, _ := r.Board("xx3fa9c1", "oled tile", "1")
	if other.Name == d.Name {
		t.Error("two boards share a name")
	}
	// Long types keep their model: two round boards don't both become "waveshare-touch-lcd--…".
	for typ, want := range map[string]string{
		"waveshare-touch-lcd-28c":   "waveshare-touch-lcd-28c-00280c",
		"waveshare-touch-amoled-18": "waveshare-touch-amoled-18-00280c",
		"-dash-":                    "dash-00280c",
	} {
		if got := boardName(typ, "AA:BB:CC:00:28:0C"); got != want {
			t.Errorf("boardName(%q) = %q, want %q", typ, got, want)
		}
	}
}

func TestPairingCodes(t *testing.T) {
	r := &Registry{Path: filepath.Join(t.TempDir(), "devices.json"), Files: filestore.JSON{}}
	eq := func(a, b string) bool { return a == b }
	if err := r.NewPairingCode("phone", access.Act, "c0de"); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := r.RedeemPairingCode("nope", eq); ok {
		t.Error("wrong code accepted")
	}
	name, scope, ok := r.RedeemPairingCode("c0de", eq)
	if !ok || name != "phone" || scope != access.Act {
		t.Fatalf("redeem: %s %s %v", name, scope, ok)
	}
	if _, _, ok := r.RedeemPairingCode("c0de", eq); ok {
		t.Error("code used twice")
	}
}

func TestScopes(t *testing.T) {
	if !access.Admin.Allows(access.Act) || !access.Act.Allows(access.View) || access.View.Allows(access.Act) || access.Act.Allows(access.Admin) || access.Scope("").Allows(access.View) {
		t.Error("scope order")
	}
}

// A board paired for Wi-Fi is the same entry: its certificate works while it
// is approved, and revoking it drops the certificate for good.
func TestBoardCert(t *testing.T) {
	r := &Registry{Path: filepath.Join(t.TempDir(), "devices.json"), Files: filestore.JSON{}}
	d, _ := r.Board("AA:BB:CC:00:00:01", "round", "1")
	if err := r.SetBoardCert(d.Name, "c1", "sha256:01"); err == nil {
		t.Fatal("an unapproved board got a certificate")
	}
	_ = r.Approve(d.Name)
	if err := r.SetBoardCert(d.Name, "c1", "sha256:01"); err != nil {
		t.Fatal(err)
	}
	if got, ok := r.ByCertSerial("c1"); !ok || got.Name != d.Name || got.Kind != Serial || got.BoardID != d.BoardID {
		t.Fatalf("by serial: %+v %v", got, ok)
	}
	// Pairing again replaces it.
	_ = r.SetBoardCert(d.Name, "c2", "sha256:02")
	if _, ok := r.ByCertSerial("c1"); ok {
		t.Error("the old certificate still works")
	}
	if err := r.Revoke(d.Name); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.ByCertSerial("c2"); ok {
		t.Error("a revoked board's certificate works")
	}
	_ = r.Approve(d.Name)
	if _, ok := r.ByCertSerial("c2"); ok {
		t.Error("approving again brought the old certificate back")
	}
	if _, ok := r.ByCertSerial(""); ok {
		t.Error("an empty serial matched")
	}
	if err := r.AddNetwork("panel", access.Act, "n1", "sha256:03"); err != nil {
		t.Fatal(err)
	}
	if err := r.SetBoardCert("panel", "x", "y"); err == nil {
		t.Error("a network device paired as a board")
	}
}

// Boards plugged in over USB: approved at once by default (scope act), never
// when revoked, never with the setting off; the setting persists.
func TestAutoApproveUSB(t *testing.T) {
	dir := t.TempDir()
	r := &Registry{Path: filepath.Join(dir, "devices.json"), Files: filestore.JSON{}}
	if s := r.Settings().AutoApprove; !s.USB || s.Scope != access.Act {
		t.Fatalf("default: %+v", s)
	}
	d, _ := r.Board("AA:01", "round", "1")
	got, ok, err := r.AutoApproveUSB(d.Name)
	if err != nil || !ok || !got.Approved || got.Scope != access.Act {
		t.Fatalf("new board: %+v %v %v", got, ok, err)
	}
	if _, ok, _ := r.AutoApproveUSB(d.Name); ok {
		t.Fatal("approved twice")
	}
	_ = r.Revoke(d.Name)
	if got, ok, _ := r.AutoApproveUSB(d.Name); ok || got.Active() {
		t.Fatal("a revoked board was approved again")
	}
	if err := r.SetAutoApprove(false, access.View); err != nil {
		t.Fatal(err)
	}
	d2, _ := r.Board("AA:02", "round", "1")
	if _, ok, _ := r.AutoApproveUSB(d2.Name); ok {
		t.Fatal("approved with the setting off")
	}
	if err := r.SetAutoApprove(true, access.Admin); err == nil {
		t.Fatal("admin")
	}
	r2 := &Registry{Path: r.Path, Files: filestore.JSON{}}
	if s := r2.Settings().AutoApprove; s.USB || s.Scope != access.View {
		t.Fatalf("reloaded: %+v", s)
	}
	if st, err := os.Stat(filepath.Join(dir, "devices-settings.json")); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("settings file: %v %v", st, err)
	}
	if _, _, err := r.AutoApproveUSB("nobody"); err != ErrUnknown {
		t.Fatalf("unknown: %v", err)
	}
	// A network device takes no Wi-Fi override.
	_ = r.AddNetwork("panel", access.Act, "01", "fp")
	if err := r.SetWifiOwn("panel", true); err == nil {
		t.Fatal("wifi override on a network device")
	}
	if err := r.SetWifiOwn(d2.Name, true); err != nil {
		t.Fatal(err)
	}
	if got, _ := (&Registry{Path: r.Path, Files: filestore.JSON{}}).Get(d2.Name); !got.WifiOwn {
		t.Fatal("override not saved")
	}
}
