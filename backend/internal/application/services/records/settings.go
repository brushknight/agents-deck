package records

import (
	"encoding/json"
	"errors"
	"log"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/placement"
	"github.com/brushknight/agents-deck/backend/internal/domain/project"
)

// Workspace settings: one register each in the collection "setting", the
// same on every machine. Settings that belong to one machine (its ports,
// boards, CPU guard, tokens) stay in its config.json.
const (
	// SettingOnAway: what the screens do when a machine is out of reach,
	// "ask" (the default) or "nothing".
	SettingOnAway = "onAway"
	// SettingStartOn: the machine new agents of a project start on when
	// it has a folder there (placement.Rules.Default); none: the machine
	// they are started from.
	SettingStartOn = "startOn"
	// settingStartTag + a tag: the machine the agents of projects with
	// that tag start on (placement.Rules.Tags), one register per tag, so
	// two machines setting two tags at once keep both.
	settingStartTag = "startByTag/"
)

// OnAway values.
const (
	OnAwayAsk     = "ask"
	OnAwayNothing = "nothing"
)

// ErrOnAway: an onAway that is neither "ask" nor "nothing".
var ErrOnAway = errors.New(`onAway must be "ask" or "nothing"`)

// Settings are the workspace settings on the feed.
type Settings struct{ feed Feed }

// NewSettings is the workspace settings on f.
func NewSettings(f Feed) *Settings { return &Settings{feed: f} }

// OnAway is the workspace's onAway; "" when none was set on the feed.
func (s *Settings) OnAway() string {
	var v string
	if _, err := s.feed.Get(CollSettings, SettingOnAway, &v); err != nil {
		log.Printf("settings: reading the shared feed: %v", err)
		return ""
	}
	return v
}

// SetOnAway sets the workspace's onAway, on every machine.
func (s *Settings) SetOnAway(v string) error {
	if v != OnAwayAsk && v != OnAwayNothing {
		return ErrOnAway
	}
	return s.feed.Do(feed.PutOp(CollSettings, SettingOnAway, v))
}

// Placement is the workspace's placement rules, checked: what is on the
// feed was written by any machine of the workspace, so a value that isn't
// a machine's name or a valid tag is left out (placement.Rules.Clean).
func (s *Settings) Placement() placement.Rules {
	var r placement.Rules
	if _, err := s.feed.Get(CollSettings, SettingStartOn, &r.Default); err != nil {
		log.Printf("settings: reading the shared feed: %v", err)
	}
	all, err := s.feed.List(CollSettings)
	if err != nil {
		log.Printf("settings: reading the shared feed: %v", err)
	}
	for k, raw := range all {
		tag, ok := strings.CutPrefix(k, settingStartTag)
		if !ok {
			continue
		}
		var m string
		if json.Unmarshal(raw, &m) == nil && m != "" {
			if r.Tags == nil {
				r.Tags = map[string]string{}
			}
			r.Tags[tag] = m
		}
	}
	return r.Clean(project.ValidTag)
}

// ErrPlacement: a placement setting that isn't a machine's name or a tag.
var ErrPlacement = errors.New("a placement rule names a machine (letters, digits, dots, dashes, underscores) and a tag of 1 to 32 letters, digits, dashes, dots or underscores")

// SetStartOn sets the workspace's default machine for new agents; ""
// puts it back to the machine they are started from.
func (s *Settings) SetStartOn(machine string) error {
	if machine == "" {
		return s.feed.Do(feed.DeleteOp(CollSettings, SettingStartOn))
	}
	if !placement.ValidMachine(machine) {
		return ErrPlacement
	}
	return s.feed.Do(feed.PutOp(CollSettings, SettingStartOn, machine))
}

// SetStartTag sends the agents of projects with tag to machine; ""
// removes the rule. At most placement.MaxTags rules.
func (s *Settings) SetStartTag(tag, machine string) error {
	tag = strings.ToLower(strings.TrimSpace(tag))
	if !project.ValidTag(tag) {
		return ErrPlacement
	}
	if machine == "" {
		return s.feed.Do(feed.DeleteOp(CollSettings, settingStartTag+tag))
	}
	if !placement.ValidMachine(machine) {
		return ErrPlacement
	}
	if r := s.Placement(); len(r.Tags) >= placement.MaxTags && r.Tags[tag] == "" {
		return errors.New("a workspace keeps at most 50 tag rules: remove one first")
	}
	return s.feed.Do(feed.PutOp(CollSettings, settingStartTag+tag, machine))
}
