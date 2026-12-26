package admin

import (
	"log"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	cpuguardrule "github.com/brushknight/agents-deck/backend/internal/domain/cpuguard"
)

// DropCPUOverride takes an override that is over out of config.json
// (cpuguard.Guard.Ended), unless another one replaced it since.
func (a *Admin) DropCPUOverride(o cpuguardrule.Override) {
	err := a.editConfig(func(cfg map[string]any) error {
		g := cpuguardrule.FromConfig(cfg["cpuGuard"])
		if g.Override != nil && g.Override.Until.Equal(o.Until) && g.Override.Limit == o.Limit {
			g.Override = nil
			cfg["cpuGuard"] = g
		}
		return nil
	})
	if err != nil {
		log.Printf("cpu guard: can't drop the limit that is over from config.json: %v", err)
	}
}

// ---- settings -------------------------------------------------------------------

// The settings are the settings service's (services/settings, settings.go
// here): the routes send its query and commands.

// later runs fn a moment after the answer went out: it may restart or stop
// this service.
func (a *Admin) later(fn func() error) {
	go func() {
		time.Sleep(400 * time.Millisecond)
		if err := fn(); err != nil {
			log.Printf("settings: %v", err)
		}
	}()
}

// sendDefaultToUSB gives the default network to every board on USB or Bluetooth that
// follows it (not one given its own network). It returns the board names.
func (a *Admin) sendDefaultToUSB() []string {
	sent := []string{}
	if a.SendDefault == nil || a.Links == nil {
		return sent
	}
	for _, l := range a.Links() {
		if (l.Transport != boardlink.OverSerial && l.Transport != boardlink.OverBLE) || !l.Approved { // in hand: never over Wi-Fi
			continue
		}
		if d, ok := a.Devices.Get(l.Board); ok && d.WifiOwn {
			continue
		}
		if code, _ := a.SendDefault(l.Board); code < 300 {
			sent = append(sent, l.Board)
		}
	}
	return sent
}
