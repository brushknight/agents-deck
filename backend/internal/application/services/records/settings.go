package records

import (
	"encoding/json"
	"errors"
	"log"
	"slices"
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
type Settings struct {
	feed  Feed
	trust trust // the placement rules this machine trusts (placement_trust.go)
}

// NewSettings is the workspace settings on f. The placement rules it
// trusts are kept in memory only, until KeepTrust.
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

// placementRuleOps are the writes that take the machines picked out of
// the placement rules (to "": the rule goes) or move them to another name:
// for a rename (Rename) and for dropping rules that name no machine of the
// workspace (DropUnknownRules). It gives the rules' keys too.
func placementRuleOps(f Feed, pick func(machine string) bool, to string) ([]feed.Op, []string, error) {
	all, err := f.List(CollSettings)
	if err != nil {
		return nil, nil, err
	}
	var ops []feed.Op
	var keys []string
	for k, raw := range all {
		var m string
		if !isRule(k) || json.Unmarshal(raw, &m) != nil || !pick(m) {
			continue
		}
		if to == "" {
			ops = append(ops, feed.DeleteOp(CollSettings, k))
		} else {
			ops = append(ops, feed.PutOp(CollSettings, k, to))
		}
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return ops, keys, nil
}

// DropUnknownRules removes the placement rules that send agents to a
// machine not in known (the workspace's machines as this one knows them),
// and gives their keys. Only a person asks for it (agentctl machines
// start-on --drop-unknown): a machine leaving or forgotten drops no rule,
// since every machine forgets at its own time, and a rule naming a
// machine that isn't there never matches anyway.
func (s *Settings) DropUnknownRules(known []string) ([]string, error) {
	ops, keys, err := placementRuleOps(s.feed, func(m string) bool { return !slices.Contains(known, m) }, "")
	if err != nil || len(keys) == 0 {
		return keys, err
	}
	return keys, s.feed.Do(ops...)
}

// ErrPlacement: a placement setting that isn't a machine's name or a tag.
var ErrPlacement = errors.New("a placement rule names a machine (letters, digits, dots, dashes, underscores) and a tag of 1 to 32 letters, digits, dashes, dots or underscores")

// ErrTooManyRules: a tag rule past placement.MaxTags.
var ErrTooManyRules = errors.New("a workspace keeps at most 50 tag rules: remove one first")

// SetStartOn sets the workspace's default machine for new agents; ""
// puts it back to the machine they are started from.
func (s *Settings) SetStartOn(machine string) error {
	if machine == "" {
		return s.feed.Do(feed.DeleteOp(CollSettings, SettingStartOn))
	}
	if !placement.ValidMachine(machine) {
		return ErrPlacement
	}
	if err := s.feed.Do(feed.PutOp(CollSettings, SettingStartOn, machine)); err != nil {
		return err
	}
	return s.trustNow(SettingStartOn, machine)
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
		return ErrTooManyRules
	}
	if err := s.feed.Do(feed.PutOp(CollSettings, settingStartTag+tag, machine)); err != nil {
		return err
	}
	return s.trustNow(settingStartTag+tag, machine)
}
