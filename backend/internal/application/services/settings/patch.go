package settings

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/settingspatch"
	"github.com/brushknight/agents-deck/backend/internal/domain/cpuguard"
	"github.com/brushknight/agents-deck/backend/internal/domain/device"
	"github.com/brushknight/agents-deck/backend/internal/domain/pets"
	"github.com/brushknight/agents-deck/backend/internal/domain/update"
)

// Patch is PATCH /admin/v1/settings: only the keys given change.
type Patch struct {
	StartAtLogin      *bool          `json:"startAtLogin"`
	Notifications     *string        `json:"notifications"`
	Sound             *bool          `json:"sound"`
	Restore           *string        `json:"restore"`
	Sessions          *string        `json:"sessions"`
	UsageEverySession *bool          `json:"usageEverySession"`
	Updates           *string        `json:"updates"`
	Pets              *bool          `json:"pets"`
	PetFirstLevel     *int64         `json:"petFirstLevel"`
	PetStep           *float64       `json:"petStep"`
	StuckAfterMinutes *int           `json:"stuckAfterMinutes"`
	CountMessages     *bool          `json:"countMessages"`
	Network           *bool          `json:"network"`
	OnAway            *string        `json:"onAway"`
	Magic             *devices.Magic `json:"magic"` // the whole setting
	// CPUGuard: the keys given change ({"hold": false}), the others stay.
	CPUGuard json.RawMessage `json:"cpuGuard"`
	Wifi     *struct {
		SSID     string `json:"ssid"`
		Password string `json:"password"`
		Forget   bool   `json:"forget"`
		// Send: also give it now to the boards on USB that follow the
		// default network.
		Send bool `json:"send"`
	} `json:"wifi"`
}

// Patch changes the settings the command's body names, in this order: the
// checks, the magic trick, config.json in one edit, what the running
// service keeps in memory, then usage reporting, the default Wi-Fi network,
// the tray app and start at login. It answers the settings after, with a
// message, the boards Wi-Fi went to and restartNeeded where they apply.
func (s *Service) Patch(_ context.Context, c settingspatch.SettingsPatchCommand) (map[string]any, error) {
	var p Patch
	if err := readJSON(c.Body, 16384, &p); err != nil {
		return nil, refuse(400, err.Error())
	}
	switch {
	case p.Notifications != nil && !oneOf(*p.Notifications, NotifyOff, NotifyAttention, NotifyFinished):
		return nil, refuse(400, `notifications must be "off", "attention" or "finished"`)
	case p.Restore != nil && !oneOf(*p.Restore, RestoreAsk, RestoreAuto):
		return nil, refuse(400, `restore must be "ask" or "auto"`)
	case p.Sessions != nil && !oneOf(*p.Sessions, SessionsPick, SessionsAuto):
		return nil, refuse(400, `sessions must be "pick" or "auto"`)
	case p.Updates != nil && !oneOf(*p.Updates, update.ModeNotify, update.ModeAuto, update.ModeOff):
		return nil, refuse(400, `updates must be "notify", "auto" or "off"`)
	case p.UsageEverySession != nil && !s.host.CanReportUsage():
		return nil, refuse(501, "reporting usage from every session is not available here")
	case p.StuckAfterMinutes != nil && !ValidStuckMinutes(*p.StuckAfterMinutes):
		return nil, refuse(400, fmt.Sprintf("stuckAfterMinutes is 0 (never) or %d to %d", MinStuckAfter, MaxStuckAfter))
	case p.StartAtLogin != nil && !s.machine.Login.Available():
		return nil, refuse(501, "starting at login is not available on this platform")
	case p.OnAway != nil && !oneOf(*p.OnAway, OnAwayAsk, OnAwayNothing):
		return nil, refuse(400, `onAway must be "ask" or "nothing"`)
	case p.OnAway != nil && s.Workspace == nil && s.WorkspaceOff != "":
		return nil, refuse(503, "onAway can't be changed now: "+s.WorkspaceOff)
	}
	petLevels := p.PetFirstLevel != nil || p.PetStep != nil
	if petLevels {
		c := pets.Defaults()
		if p.PetFirstLevel != nil {
			c.FirstLevel = *p.PetFirstLevel
		}
		if p.PetStep != nil {
			c.Step = *p.PetStep
		}
		if err := c.Check(); err != nil {
			return nil, refuse(400, err.Error())
		}
	}
	if p.Magic != nil {
		if !s.host.HasRegistry() {
			return nil, refuse(503, "no device registry here")
		}
		if err := s.host.SetMagic(*p.Magic); err != nil {
			return nil, refuse(400, err.Error())
		}
	}
	if p.Wifi != nil && !p.Wifi.Forget {
		if err := device.CheckWifi(p.Wifi.SSID, p.Wifi.Password); err != nil {
			return nil, refuse(400, err.Error())
		}
	}
	var badGuard error
	var guard *cpuguard.Setting
	err := s.config.Edit(func(cfg map[string]any) error {
		if len(p.CPUGuard) > 0 && string(p.CPUGuard) != "null" {
			// Patched from the file as it is now, under its lock.
			g, err := cpuguard.Patch(cpuguard.FromConfig(cfg["cpuGuard"]), p.CPUGuard, s.now())
			if err != nil {
				badGuard = err
				return err
			}
			cfg["cpuGuard"], guard = g, &g
		}
		if p.Notifications != nil {
			cfg["notifications"] = *p.Notifications
		}
		if p.Sound != nil {
			cfg["sound"] = *p.Sound
		}
		if p.Restore != nil {
			cfg["restore"] = *p.Restore
		}
		if p.Sessions != nil {
			cfg["sessions"] = *p.Sessions
		}
		if p.Updates != nil {
			cfg["updates"] = *p.Updates
		}
		if p.UsageEverySession != nil {
			cfg["usageEverySession"] = *p.UsageEverySession
		}
		if p.Pets != nil || petLevels {
			// Written as {"on", "firstLevel", "step"}; an older "pets": true reads the same.
			c := pets.Stored(cfg["pets"]) // keeps a stored "off" while pets are always on
			if p.Pets != nil {
				c.On = *p.Pets
			}
			if p.PetFirstLevel != nil {
				c.FirstLevel = *p.PetFirstLevel
			}
			if p.PetStep != nil {
				c.Step = *p.PetStep
			}
			cfg["pets"] = c
		}
		if p.StuckAfterMinutes != nil {
			cfg["stuckAfter"] = *p.StuckAfterMinutes
		}
		if p.CountMessages != nil {
			cfg["countMessages"] = *p.CountMessages
		}
		if p.OnAway != nil && s.Workspace == nil { // no shared feed: this machine's config.json
			cfg["onAway"] = *p.OnAway
		}
		if p.Network != nil {
			if *p.Network {
				cfg["deviceAddr"] = ":7341"
			} else {
				cfg["deviceAddr"] = ""
			}
		}
		return nil
	})
	if badGuard != nil {
		return nil, refuse(400, badGuard.Error())
	}
	if err != nil {
		return nil, refuse(500, err.Error())
	}
	if p.StuckAfterMinutes != nil {
		s.host.StuckAfterChanged(*p.StuckAfterMinutes)
	}
	if p.CountMessages != nil {
		s.host.CountMessagesChanged(*p.CountMessages)
	}
	if p.Pets != nil || petLevels || p.StuckAfterMinutes != nil {
		s.host.Touch() // the screens draw the pets (or stop, or the new levels), or the new stuck marks
	}
	if guard != nil {
		s.host.GuardChanged(*guard) // applies at once
	}
	if p.OnAway != nil && s.Workspace != nil { // a workspace setting: on the shared feed, for every machine
		if err := s.Workspace.SetOnAway(*p.OnAway); err != nil {
			return nil, refuse(500, err.Error())
		}
	}
	res := map[string]any{}
	if p.UsageEverySession != nil {
		if err := s.host.ReportUsage(*p.UsageEverySession); err != nil {
			res["message"] = "Some Claude settings couldn't be changed: " + err.Error()
		}
	}
	if p.Wifi != nil {
		if !s.host.CanSetWifi() {
			return nil, refuse(503, "Deck Link is off, so boards can't be given Wi-Fi here")
		}
		// The password goes to the OS secret store and to boards over USB;
		// it is never logged, audited or sent back.
		if err := s.host.SetWifi(p.Wifi.SSID, p.Wifi.Password, p.Wifi.Forget); err != nil {
			return nil, refuse(500, err.Error())
		}
		if p.Wifi.Send && !p.Wifi.Forget {
			res["sent"] = s.host.SendWifiToUSB()
		}
	}
	if p.StartAtLogin != nil && s.machine.Tray.Available() {
		if err := s.machine.Tray.Set(*p.StartAtLogin); err != nil {
			return nil, refuse(500, "the tray app's autostart entry: "+err.Error())
		}
	}
	if p.StartAtLogin != nil {
		reg := s.machine.Login.Registration()
		if *p.StartAtLogin != reg.Registered || (*p.StartAtLogin && reg.Note != "") {
			// Both restart or stop this very service, so they run after the answer.
			if *p.StartAtLogin {
				res["message"] = "The service now starts when you log in. It restarts to apply this."
			} else {
				res["message"] = "The service no longer starts when you log in. It stops now: start it again from the app or with agentctl serve."
			}
			s.machine.Login.Later(*p.StartAtLogin)
		}
	}
	now := s.Now()
	res["settings"] = now
	if now.Network != now.NetworkRunning {
		res["restartNeeded"] = true
	}
	return res, nil
}
