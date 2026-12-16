package devices

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// A broken devices.json or devices-settings.json never widens access: the
// deck starts with USB auto-approve off, and keeps it off after a restart,
// so a revoked board the list no longer remembers isn't approved again.
func TestBrokenFileTurnsAutoApproveOff(t *testing.T) {
	for _, broken := range []string{"devices.json", "devices-settings.json"} {
		t.Run(broken, func(t *testing.T) {
			dir := t.TempDir()
			r := &Registry{Path: filepath.Join(dir, "devices.json"), Files: filestore.JSON{}}
			d, _ := r.Board("AA:01", "round", "1")
			if _, ok, _ := r.AutoApproveUSB(d.Name); !ok {
				t.Fatal("not approved")
			}
			_ = r.Revoke(d.Name)
			if err := r.SetAutoApprove(true, access.Act); err != nil {
				t.Fatal(err)
			}
			// One field of the wrong type sets the whole file aside.
			bad := `[{"name": 7}]`
			if broken == "devices-settings.json" {
				bad = `{"autoApprove": {"usb": "yes"}}`
			}
			if err := os.WriteFile(filepath.Join(dir, broken), []byte(bad), 0o600); err != nil {
				t.Fatal(err)
			}

			r2 := &Registry{Path: r.Path, Files: filestore.JSON{}}
			if s := r2.Settings().AutoApprove; s.USB {
				t.Fatalf("auto-approve after a broken %s: %+v", broken, s)
			}
			d2, _ := r2.Board("AA:01", "round", "1")
			if _, ok, _ := r2.AutoApproveUSB(d2.Name); ok {
				t.Fatal("approved after a broken file")
			}
			if aside, _ := filepath.Glob(filepath.Join(dir, broken+".bad-*")); len(aside) != 1 {
				t.Errorf("not kept: %v", aside)
			}
			r3 := &Registry{Path: r.Path, Files: filestore.JSON{}} // a restart
			if s := r3.Settings().AutoApprove; s.USB {
				t.Fatalf("auto-approve back on after a restart: %+v", s)
			}
		})
	}
}
