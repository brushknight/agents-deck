package devices

import (
	"bytes"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// The names the deck calls itself are refused, in any case, and so is any
// mcp: name; names that only start like them are fine.
func TestReservedNames(t *testing.T) {
	for _, n := range []string{"local", "web", "telegram", "LOCAL", "Web", "Telegram", " local", "mcp:ci-bot", "MCP:x"} {
		if err := ValidName(n); !errors.Is(err, ErrReservedName) {
			t.Errorf("ValidName(%q) = %v, want ErrReservedName", n, err)
		}
	}
	for _, n := range []string{"localhost", "local-2", "webcam", "telegram-panel", "mcp-board", "desk-panel"} {
		if err := ValidName(n); err != nil {
			t.Errorf("ValidName(%q) = %v", n, err)
		}
	}
	r := &Registry{Path: filepath.Join(t.TempDir(), "devices.json"), Files: filestore.JSON{}}
	if err := r.AddNetwork("web", access.Act, "01", "ab"); !errors.Is(err, ErrReservedName) {
		t.Errorf("AddNetwork(web): %v", err)
	}
	if err := r.AddNode("telegram", access.Admin, "02", "cd", ""); !errors.Is(err, ErrReservedName) {
		t.Errorf("AddNode(telegram): %v", err)
	}
	if err := r.NewPairingCode("local", access.View, "c0de"); !errors.Is(err, ErrReservedName) {
		t.Errorf("NewPairingCode(local): %v", err)
	}
	if !strings.Contains(ErrReservedName.Error(), "pick another name") {
		t.Errorf("the error doesn't say what to do: %v", ErrReservedName)
	}
}

// A device or machine saved under a reserved name before it was kept still
// works, and loading it logs a line to pair it again under another name.
func TestReservedNameAlreadySaved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "devices.json")
	saved := `[{"name": "local", "kind": "network", "scope": "act", "created": "2026-11-01T10:00:00Z", "certSerial": "0a1b", "certFingerprint": "ff"},
 {"name": "web", "kind": "node", "scope": "admin", "created": "2026-11-01T10:00:00Z", "certSerial": "0c2d", "certFingerprint": "ee"}]`
	if err := os.WriteFile(path, []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	r := &Registry{Path: path, Files: filestore.JSON{}}
	if d, ok := r.ByCertSerial("0a1b"); !ok || d.Name != "local" || d.Scope != access.Act {
		t.Fatalf("the device named local no longer connects: %+v %v", d, ok)
	}
	if d, ok := r.Get("web"); !ok || !d.Active() || d.Kind != Node {
		t.Fatalf("the machine named web: %+v %v", d, ok)
	}
	// Joining again keeps it refused: it is told to take another name.
	if err := r.AddNode("web", access.Admin, "0e3f", "dd", ""); !errors.Is(err, ErrReservedName) {
		t.Errorf("AddNode(web) again: %v", err)
	}
	out := logs.String()
	for _, n := range []string{`"local"`, `"web"`} {
		if !strings.Contains(out, n+" is a name kept for the deck itself: it still works") {
			t.Errorf("no warning for %s in the log:\n%s", n, out)
		}
	}
	if strings.Count(out, "kept for the deck") != 2 {
		t.Errorf("warned more than once a name:\n%s", out)
	}
}

// A board names itself in Deck Link Hello (its type and id). It can't take a
// name the deck keeps: it gets "board-" in front.
func TestBoardCantTakeReservedName(t *testing.T) {
	for _, typ := range []string{"local", "web", "telegram", "LOCAL", "l.o.c.a.l", "local_", "Telegram"} {
		for _, id := range []string{":", "_", "-", "::"} {
			r := &Registry{Path: filepath.Join(t.TempDir(), "devices.json"), Files: filestore.JSON{}}
			d, err := r.Board(id, typ, "1.0.0")
			if err != nil {
				t.Fatalf("Board(%q, %q): %v", id, typ, err)
			}
			if Reserved(d.Name) || ValidName(d.Name) != nil {
				t.Errorf("Board(%q, %q) is called %q", id, typ, d.Name)
			}
		}
	}
	r := &Registry{Path: filepath.Join(t.TempDir(), "devices.json"), Files: filestore.JSON{}}
	if d, _ := r.Board(":", "local", "1.0.0"); d.Name != "board-local" {
		t.Errorf("type local: %q, want board-local", d.Name)
	}
	if d, _ := r.Board("aa:bb:cc:3f:a9:c1", "round", "1.0.0"); d.Name != "round-3fa9c1" {
		t.Errorf("an ordinary board: %q", d.Name)
	}
}

// A node keeps its place: a machine of the same name with another CA can't
// replace it; the same machine joining again can, and keeps its scope.
func TestAddNodeKeepsALinkedMachine(t *testing.T) {
	r := &Registry{Path: filepath.Join(t.TempDir(), "devices.json"), Files: filestore.JSON{}}
	if err := r.AddNode("garage", access.Admin, "01", "aa", "ca-one"); err != nil {
		t.Fatal(err)
	}
	if err := r.SetScope("garage", access.Act); err != nil {
		t.Fatal(err)
	}
	if err := r.AddNode("garage", access.Admin, "02", "bb", "ca-two"); !errors.Is(err, ErrOtherNode) {
		t.Fatalf("another CA under the same name: %v", err)
	}
	if d, _ := r.Get("garage"); d.CertSerial != "01" {
		t.Fatalf("replaced: %+v", d)
	}
	if err := r.AddNode("garage", access.Admin, "03", "cc", "ca-one"); err != nil {
		t.Fatalf("the same machine again: %v", err)
	}
	if d, _ := r.Get("garage"); d.CertSerial != "03" || d.Scope != access.Act {
		t.Fatalf("after joining again: %+v", d)
	}
}

// A node from before CAs were kept: joining again keeps its narrowed
// scope, and BackfillNodeCA fills its CA in, once.
func TestNodeFromBeforeCAsKeepsItsScope(t *testing.T) {
	r := &Registry{Path: filepath.Join(t.TempDir(), "devices.json"), Files: filestore.JSON{}}
	if err := r.AddNode("garage", access.Admin, "01", "aa", ""); err != nil {
		t.Fatal(err)
	}
	if err := r.SetScope("garage", access.Act); err != nil {
		t.Fatal(err)
	}
	if err := r.AddNode("garage", access.Admin, "02", "bb", ""); err != nil {
		t.Fatal(err)
	}
	if d, _ := r.Get("garage"); d.Scope != access.Act {
		t.Fatalf("scope widened on joining again: %+v", d)
	}
	if ch, err := r.BackfillNodeCA("garage", "ca-one"); !ch || err != nil {
		t.Fatalf("backfill: %v %v", ch, err)
	}
	if ch, _ := r.BackfillNodeCA("garage", "ca-two"); ch {
		t.Fatal("backfill replaced a kept CA")
	}
	if ch, err := r.BackfillNodeCA("nobody", "ca-one"); ch || err != nil {
		t.Fatalf("backfill of an unknown device: %v %v", ch, err)
	}
	if err := r.AddNode("garage", access.Admin, "03", "cc", "ca-two"); !errors.Is(err, ErrOtherNode) {
		t.Fatalf("another CA after the backfill: %v", err)
	}
}
