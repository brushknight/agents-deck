package admin

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/serialports"
	hatsrule "github.com/brushknight/agents-deck/backend/internal/domain/hats"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/accounts"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/configfile"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/hats"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
)

// Every writer of config.json in the service edits it at once: the settings
// page, ports, ignored ports, hats, accounts. No edit undoes another, and
// keys none of them know survive. Run it with -race.
func TestConfigWritersAtOnce(t *testing.T) {
	r := newRig(t)
	t.Setenv("AGENTSTERM_HOME", r.dir)
	r.a.Config = paths.Config()
	if err := os.MkdirAll(filepath.Dir(r.a.Config), 0o700); err != nil {
		t.Fatal(err)
	}
	work := t.TempDir() // account folders must be full paths, on Windows too
	seed, _ := json.Marshal(map[string]any{"someday": map[string]any{"kept": true},
		"accounts": []map[string]any{{"name": "work", "dir": filepath.Join(work, "work"), "color": "sky"}}})
	if err := os.WriteFile(r.a.Config, seed, 0o600); err != nil {
		t.Fatal(err)
	}
	book := &hats.Book{Path: r.a.Config}
	const n = 8
	var listed []serialports.Info // made-up USB ports to register and to forget
	for i := range n {
		listed = append(listed, serialports.Info{Path: fmt.Sprintf("/dev/cu.made-up-%d", i), VID: "303a", PID: "1001", Likely: "esp32-usb"},
			serialports.Info{Path: fmt.Sprintf("/dev/cu.ignored-%d", i), VID: "1a86", PID: "55d3", Likely: "ch340"})
	}
	r.a.ListPorts = func() ([]serialports.Info, error) { return listed, nil }
	var wg sync.WaitGroup
	run := func(f func(i int) error) {
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := f(i); err != nil {
					t.Error(err)
				}
			}()
		}
	}
	run(func(i int) error { // the settings page
		if code, out := r.do(t, "PATCH", "/admin/v1/settings", `{"sound": true}`); code != 200 {
			return fmt.Errorf("settings: %d %v", code, out)
		}
		return nil
	})
	run(func(i int) error { // ports registered from the page
		if code, out := r.do(t, "POST", fmt.Sprintf("/admin/v1/ports/cu.made-up-%d/register", i), ""); code != 200 {
			return fmt.Errorf("register: %d %v", code, out)
		}
		return nil
	})
	run(func(i int) error { // new ports forgotten from the page: not mine
		if code, out := r.do(t, "POST", fmt.Sprintf("/admin/v1/ports/cu.ignored-%d/forget", i), ""); code != 204 {
			return fmt.Errorf("forget: %d %v", code, out)
		}
		return nil
	})
	run(func(i int) error { // hats
		return book.Set(filepath.Join(work, fmt.Sprintf("project-%d", i)), hatsrule.Shapes[0], hatsrule.Colors[0], false)
	})
	run(func(i int) error { // accounts, as agentctl account add does
		return accounts.Edit(func(list []accounts.Account, def string) ([]accounts.Account, string, error) {
			return append(list, accounts.Account{Name: fmt.Sprintf("acct%d", i), Dir: filepath.Join(work, fmt.Sprintf("acct%d", i)), Color: "ink"}), def, nil
		})
	})
	run(func(i int) error { // the account page
		if code, out := r.do(t, "POST", "/admin/v1/accounts/work/color", `{"color": "yellow"}`); code != 204 {
			return fmt.Errorf("color: %d %v", code, out)
		}
		return nil
	})
	wg.Wait()

	cfg := configfile.At(r.a.Config).Read()
	if cfg["sound"] != true {
		t.Errorf("sound lost: %v", cfg["sound"])
	}
	ports := r.a.registeredPorts()
	ignored := r.a.ignored()
	over := book.Overrides()
	list := accounts.Configured()
	if len(ports) != n || len(ignored) != n || len(over) != n || len(list) != n+1 {
		t.Fatalf("lost edits: %d ports, %d ignored, %d hats, %d accounts", len(ports), len(ignored), len(over), len(list))
	}
	if list[0].Name != "work" || list[0].Color != "yellow" {
		t.Errorf("account colour lost: %+v", list[0])
	}
	var some struct{ Kept bool }
	configfile.Decode(cfg, "someday", &some)
	if !some.Kept {
		t.Errorf("an unknown key was lost: %v", cfg)
	}
}
