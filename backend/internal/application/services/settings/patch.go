package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/settingspatch"
	"github.com/brushknight/agents-deck/backend/internal/domain/cpuguard"
	"github.com/brushknight/agents-deck/backend/internal/domain/device"
	"github.com/brushknight/agents-deck/backend/internal/domain/pets"
	"github.com/brushknight/agents-deck/backend/internal/domain/placement"
	"github.com/brushknight/agents-deck/backend/internal/domain/project"
	"github.com/brushknight/agents-deck/backend/internal/domain/update"
)

// Patch is PATCH /admin/v1/settings: only the keys given change.
type Patch struct {
	StartAtLogin      *bool    `json:"startAtLogin"`
	Notifications     *string  `json:"notifications"`
	Sound             *bool    `json:"sound"`
	Restore           *string  `json:"restore"`
	Sessions          *string  `json:"sessions"`
	UsageEverySession *bool    `json:"usageEverySession"`
	Updates           *string  `json:"updates"`
	Pets              *bool    `json:"pets"`
	PetFirstLevel     *int64   `json:"petFirstLevel"`
	PetStep           *float64 `json:"petStep"`
	StuckAfterMinutes *int     `json:"stuckAfterMinutes"`
	CountMessages     *bool    `json:"countMessages"`
	Network           *bool    `json:"network"`
	OnAway            *string  `json:"onAway"`
	StartOn           *string  `json:"startOn"`
	// StartByTag: the tags given change; a tag set to "" or null goes.
	StartByTag map[string]*string `json:"startByTag"`
	// ConfirmStartRules: trust these rules here, each as it was shown (its
	// stamp from startRules); one written again since is skipped
	// (agentctl machines start-on --confirm).
	ConfirmStartRules []placement.Confirm `json:"confirmStartRules"`
	// DropUnknownStartRules: remove the rules that name a machine this
	// machine doesn't know in the workspace (agentctl machines start-on
	// --drop-unknown). Forgetting a machine never removes them by itself.
	DropUnknownStartRules bool           `json:"dropUnknownStartRules"`
	Magic                 *devices.Magic `json:"magic"` // the whole setting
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
	if len(p.ConfirmStartRules) > placement.MaxTags+1 {
		return nil, refuse(400, "more rules to confirm than a workspace has")
	}
	if p.StartOn != nil || len(p.StartByTag) > 0 || len(p.ConfirmStartRules) > 0 || p.DropUnknownStartRules {
		if err := s.checkPlacement(p); err != nil {
			return nil, err
		}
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
	if p.StartOn != nil {
		if err := s.Placement.SetStartOn(*p.StartOn); err != nil {
			return nil, refuse(500, err.Error())
		}
	}
	for _, t := range sortedKeys(p.StartByTag) {
		m := ""
		if v := p.StartByTag[t]; v != nil {
			m = *v
		}
		if err := s.Placement.SetStartTag(t, m); err != nil {
			return nil, refuse(400, err.Error())
		}
	}
	res := map[string]any{}
	if len(p.ConfirmStartRules) > 0 {
		got, skipped, err := s.Placement.ConfirmRules(p.ConfirmStartRules)
		if err != nil {
			return nil, refuse(500, err.Error())
		}
		if got == nil {
			got = []string{}
		}
		if skipped == nil {
			skipped = []placement.Skipped{}
		}
		res["confirmed"], res["skipped"] = got, skipped
	}
	if p.DropUnknownStartRules {
		var known []string
		if s.Machines != nil {
			known = s.Machines()
		}
		if len(known) == 0 { // not knowing the workspace is no reason to drop every rule
			return nil, refuse(503, "this machine doesn't know the workspace's machines now: no rule dropped")
		}
		got, err := s.Placement.DropUnknownRules(known)
		if err != nil {
			return nil, refuse(500, err.Error())
		}
		if got == nil {
			got = []string{}
		}
		res["dropped"] = got
	}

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

// checkPlacement: where new agents start is a workspace setting, and a rule
// names one of the workspace's machines and a valid tag.
func (s *Service) checkPlacement(p Patch) error {
	if s.Placement == nil {
		why := "this machine is in no workspace: new agents start here"
		if s.WorkspaceOff != "" {
			why = s.WorkspaceOff
		}
		return refuse(409, "where new agents start can't be set: "+why)
	}
	known := func(m string) bool {
		if s.Machines == nil {
			return false
		}
		return slices.Contains(s.Machines(), m)
	}
	if p.StartOn != nil && *p.StartOn != "" && !known(*p.StartOn) {
		return refuse(400, "no machine called "+*p.StartOn+" in this workspace: agentctl machines lists them")
	}
	// The whole PATCH or nothing: the tag rules it would leave, counted
	// before anything is written.
	tags := map[string]bool{}
	for t := range s.Placement.Placement().Tags {
		tags[t] = true
	}
	for t, m := range p.StartByTag {
		t = strings.ToLower(strings.TrimSpace(t))
		tags[t] = m != nil && *m != ""
	}
	n := 0
	for _, on := range tags {
		if on {
			n++
		}
	}
	if n > placement.MaxTags {
		return refuse(400, fmt.Sprintf("a workspace keeps at most %d tag rules, and this would leave %d: nothing was changed", placement.MaxTags, n))
	}
	for t, m := range p.StartByTag {
		if !project.ValidTag(strings.ToLower(strings.TrimSpace(t))) {
			return refuse(400, fmt.Sprintf("a tag is 1 to 32 letters, digits, dashes, dots or underscores: %q", t))
		}
		if m != nil && *m != "" && !known(*m) {
			return refuse(400, "no machine called "+*m+" in this workspace: agentctl machines lists them")
		}
	}
	return nil
}

func sortedKeys(m map[string]*string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
