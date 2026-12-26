package records

import (
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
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
// Each rule says who wrote it and when (the stamp of its register), and
// whether this machine trusts it: it wrote the rule itself, or confirmed
// that very write (ConfirmPlacement).
func (s *Settings) Placement() placement.Rules {
	var r placement.Rules
	all, err := s.feed.ListStamped(CollSettings)
	if err != nil {
		log.Printf("settings: reading the shared feed: %v", err)
	}
	self := s.self()
	confirmed := s.confirmed(all, self)
	writer := func(key string, st feed.Stamped) placement.Writer {
		w := placement.Writer{Machine: st.Stamp.Node, Trusted: self != "" && st.Stamp.Node == self}
		if st.Stamp.Wall > 0 {
			w.At = time.UnixMilli(st.Stamp.Wall)
		}
		if c, ok := confirmed[key]; ok && c == st.Stamp {
			w.Trusted = true
		}
		return w
	}
	put := func(rule string, w placement.Writer) {
		if r.Writers == nil {
			r.Writers = map[string]placement.Writer{}
		}
		r.Writers[rule] = w
	}
	for k, st := range all {
		var m string
		if json.Unmarshal(st.Value, &m) != nil || m == "" {
			continue
		}
		if k == SettingStartOn {
			r.Default = m
			put("", writer(k, st))
			continue
		}
		tag, ok := strings.CutPrefix(k, settingStartTag)
		if !ok {
			continue
		}
		if r.Tags == nil {
			r.Tags = map[string]string{}
		}
		r.Tags[tag] = m
		put(tag, writer(k, st))
	}
	return r.Clean(project.ValidTag)
}

// settingConfirm + a machine + "/" + a rule's key: that machine confirmed
// the rule as it was written then (the value is the rule's stamp). Only
// the machine itself counts as confirming: the register's own stamp must
// be its.
const settingConfirm = "startConfirm/"

// self is the machine this feed writes as; "" when it can't say (then no
// rule counts as this machine's own).
func (s *Settings) self() string {
	if n, ok := s.feed.(interface{ Node() string }); ok {
		return n.Node()
	}
	return ""
}

// confirmed is the rules self confirmed: each rule's key and the stamp it
// had when confirmed.
func (s *Settings) confirmed(all map[string]feed.Stamped, self string) map[string]clock.Timestamp {
	out := map[string]clock.Timestamp{}
	if self == "" {
		return out
	}
	prefix := settingConfirm + self + "/"
	for k, st := range all {
		key, ok := strings.CutPrefix(k, prefix)
		if !ok || st.Stamp.Node != self {
			continue
		}
		var t clock.Timestamp
		if json.Unmarshal(st.Value, &t) == nil {
			out[key] = t
		}
	}
	return out
}

// ConfirmPlacement confirms every rule another machine set, as it is now,
// so it may move starts of projects that have a folder here too. A rule
// written again later needs confirming again. It gives how many it
// confirmed.
func (s *Settings) ConfirmPlacement() (int, error) {
	self := s.self()
	if self == "" {
		return 0, errors.New("this machine can't say its name on the shared feed, so it can't confirm rules")
	}
	all, err := s.feed.ListStamped(CollSettings)
	if err != nil {
		return 0, err
	}
	have := s.confirmed(all, self)
	var ops []feed.Op
	for k, st := range all {
		if k != SettingStartOn && !strings.HasPrefix(k, settingStartTag) {
			continue
		}
		if st.Stamp.Node == self || have[k] == st.Stamp {
			continue
		}
		ops = append(ops, feed.PutOp(CollSettings, settingConfirm+self+"/"+k, st.Stamp))
	}
	if len(ops) == 0 {
		return 0, nil
	}
	return len(ops), s.feed.Do(ops...)
}

// PlacementRuleOps are the writes that take machine out of the placement
// rules (to "": the rule goes) or move them to another name: for a
// rename (Rename) and a machine removed from the workspace.
func placementRuleOps(f Feed, olds map[string]bool, to string) ([]feed.Op, int, error) {
	all, err := f.List(CollSettings)
	if err != nil {
		return nil, 0, err
	}
	var ops []feed.Op
	for k, raw := range all {
		if k != SettingStartOn && !strings.HasPrefix(k, settingStartTag) {
			continue
		}
		var m string
		if json.Unmarshal(raw, &m) != nil || !olds[m] {
			continue
		}
		if to == "" {
			ops = append(ops, feed.DeleteOp(CollSettings, k))
		} else {
			ops = append(ops, feed.PutOp(CollSettings, k, to))
		}
	}
	return ops, len(ops), nil
}

// ForgetMachineRules drops the placement rules that send agents to name,
// a machine removed from the workspace. It gives how many it dropped.
func ForgetMachineRules(f Feed, name string) (int, error) {
	ops, n, err := placementRuleOps(f, map[string]bool{name: true}, "")
	if err != nil || n == 0 {
		return 0, err
	}
	return n, f.Do(ops...)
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
		return ErrTooManyRules
	}
	return s.feed.Do(feed.PutOp(CollSettings, settingStartTag+tag, machine))
}
