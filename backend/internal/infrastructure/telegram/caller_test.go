package telegram

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	chatrule "github.com/brushknight/agents-deck/backend/internal/domain/chat"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// No device can be the Telegram caller: its name is one the deck keeps for
// itself, in any case and with spaces around it, so no pairing code, network
// device or machine is ever issued a certificate under it.
func TestNoDeviceIsTheTelegramCaller(t *testing.T) {
	c := chatrule.Caller()
	if c.Name != chatrule.CallerName || c.Kind != access.KindDevice || c.Scope != access.Act || c.Via != access.Network {
		t.Fatalf("caller %+v", c)
	}
	for _, n := range []string{chatrule.CallerName, strings.ToUpper(chatrule.CallerName), " Telegram "} {
		if !devices.Reserved(n) || !errors.Is(devices.ValidName(n), devices.ErrReservedName) {
			t.Errorf("%q is not kept for the deck", n)
		}
	}
	r := &devices.Registry{Path: filepath.Join(t.TempDir(), "devices.json"), Files: filestore.JSON{}}
	if err := r.NewPairingCode(chatrule.CallerName, access.Act, "c0de"); !errors.Is(err, devices.ErrReservedName) {
		t.Errorf("pairing code: %v", err)
	}
	if err := r.AddNetwork(chatrule.CallerName, access.Act, "01", "ab"); !errors.Is(err, devices.ErrReservedName) {
		t.Errorf("network device: %v", err)
	}
	if err := r.AddNode(chatrule.CallerName, access.Admin, "02", "cd", ""); !errors.Is(err, devices.ErrReservedName) {
		t.Errorf("machine: %v", err)
	}

	// Each chat gets its own value: widening one widens no other.
	c.Scope = access.Admin
	if chatrule.Caller().Scope != access.Act {
		t.Error("a changed caller leaked into the next one")
	}
}

// An older build wrote telegram.json through telegram.json.tmp; one a crash
// left behind goes when the file is read, and telegram.json is untouched.
func TestLeftoverTempFileGoes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "telegram.json")
	must(t, os.WriteFile(path, []byte(`{"v":3,"bridges":[]}`+"\n"), 0o600))
	must(t, os.WriteFile(path+".tmp", []byte(`{"v":3,"bri`), 0o600))
	s := &Service{Path: path, Dir: filepath.Join(dir, "telegram"), Logf: t.Logf}
	must(t, s.load())
	if _, err := os.Stat(path + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("telegram.json.tmp still there: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != `{"v":3,"bridges":[]}`+"\n" {
		t.Errorf("telegram.json now %q", b)
	}
}
