// Package placement decides which machine of a workspace a new agent of a
// project starts on, when the start doesn't name one, and says why in
// words the person who started it reads.
//
// The rules, in order, among the machines that have the folder asked for
// (or, with none asked for, any folder of the project):
//
//  1. a tag of the project that the workspace sends to a machine
//     (Rules.Tags: `ios` to the laptop), the project's tags in their order;
//  2. the workspace's default machine (Rules.Default);
//  3. the machine the start was asked on (Self);
//  4. the machine with the fewest agents running, then by name.
//
// A machine out of reach is passed over, and the reason says so. When
// every machine with a folder is out of reach, nothing starts (Refused).
// A rule names machines only: the folder is always one the project has on
// that machine, so a rule can't send an agent to a folder of its own.
// That holds nothing against another machine of the workspace, which can
// claim a folder of any project under its own name: so a rule this
// machine doesn't trust (Writer) never moves a start away from a folder
// here, and the reason names who set each rule.
package placement

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
)

// Rules are the workspace's placement settings, the same on every machine.
type Rules struct {
	// Default is the machine new agents of a project start on when it has
	// a folder there; "" for the machine they are started from.
	Default string `json:"startOn,omitempty"`
	// Tags sends the agents of projects with a tag to a machine.
	Tags map[string]string `json:"startByTag,omitempty"`
	// Writers says who set each rule and when, by rule: "" for Default,
	// the tag for a tag rule. A rule with no writer counts as set here.
	Writers map[string]Writer `json:"-"`
}

// Writer is who wrote a rule as the shared feed has it (the machine its
// stamp names), when, and whether this machine trusts it: it set the rule
// itself, or the person here confirmed it as shown (agentctl machines
// start-on --confirm); that trust is kept on this machine, never on the
// feed. Any machine of the workspace can write a rule, and can claim a
// folder of any project under its own name, so only a rule this machine
// trusts may move a start of a project that has a folder here.
type Writer struct {
	Machine string          // the machine its stamp names: what the feed says, not proven
	At      time.Time       // when, by that stamp
	Stamp   clock.Timestamp // the stamp itself, to confirm the rule as shown
	Key     string          // the rule's register ("startOn", "startByTag/<tag>")
	Trusted bool
}

// Words says whose rule it is as far as the feed says, when, and whether
// this machine trusts it: "written as attic at 14:02, trusted here". The
// name comes from the rule's stamp, which any machine of the workspace
// can write until the feed's entries are signed: it is never proof.
func (w Writer) Words() string {
	if w.Machine == "" {
		return ""
	}
	s := "written as " + w.Machine
	if !w.At.IsZero() {
		s += " at " + w.At.Local().Format("15:04")
	}
	if w.Trusted {
		s += ", trusted here"
	} else {
		s += ", not confirmed here"
	}
	return s
}

// Confirm is a rule to confirm as it was shown: its register ("startOn",
// "startByTag/<tag>") and the stamp it had then.
type Confirm struct {
	Rule  string          `json:"rule"`
	Stamp clock.Timestamp `json:"stamp"`
}

// Skipped is a rule a confirmation left out, and why.
type Skipped struct {
	Rule string `json:"rule"`
	Why  string `json:"why"`
}

// writer is the rule's writer; ok false when it has none (set here).
func (r Rules) writer(rule string) (Writer, bool) {
	w, ok := r.Writers[rule]
	return w, ok && w.Machine != ""
}

// MaxTags is the most tag rules a workspace keeps.
const MaxTags = 50

// ValidMachine: s can be a machine's name in a rule (1 to 64 letters,
// digits, dots, dashes or underscores). Whether the workspace has such a
// machine is checked where the rules are used: a rule for a machine it
// doesn't have never matches.
func ValidMachine(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

// Clean is r without what a rule can't hold: a default or a machine that
// isn't a valid name, a tag validTag refuses, more than MaxTags tags (the
// first by tag). Rules come from the shared feed, which any machine of the
// workspace writes: what is left can only name a machine.
func (r Rules) Clean(validTag func(string) bool) Rules {
	out := Rules{}
	keep := func(rule string) {
		if w, ok := r.Writers[rule]; ok {
			if out.Writers == nil {
				out.Writers = map[string]Writer{}
			}
			out.Writers[rule] = w
		}
	}
	if ValidMachine(r.Default) {
		out.Default = r.Default
		keep("")
	}
	tags := make([]string, 0, len(r.Tags))
	for t, m := range r.Tags {
		if validTag(t) && ValidMachine(m) {
			tags = append(tags, t)
		}
	}
	slices.Sort(tags)
	for _, t := range tags {
		if len(out.Tags) == MaxTags {
			break
		}
		if out.Tags == nil {
			out.Tags = map[string]string{}
		}
		out.Tags[t] = r.Tags[t]
		keep(t)
	}
	return out
}

// Machine is one machine a start could go to.
type Machine struct {
	Name      string
	Self      bool // the machine the start was asked on
	Reachable bool // always true for Self
	AwaySince time.Time
	Folder    bool // it has the folder asked for, or a folder of the project
	Agents    int  // agents running on it now, as known here
}

// NotHere says this machine doesn't know a rule's machine (it may be a
// member this machine hasn't met yet).
func NotHere(machine string) string { return machine + " is not known to this machine" }

// Choice is where an agent starts and why.
type Choice struct {
	Machine string // "" when no machine has a folder (the start here says so)
	Self    bool
	Why     string
}

// Refused: every machine with a folder is out of reach. Away names them,
// with since when.
type Refused struct {
	Project string
	Away    []string
}

func (e *Refused) Error() string {
	return e.Project + " has no folder on this machine, and the machines with one are out of reach (" +
		strings.Join(e.Away, ", ") + "), so no agent was started. Start it again when one is back"
}

// Choose picks the machine for a new agent of project (with tags) among
// ms (this machine among them, Self).
func Choose(project string, tags []string, r Rules, ms []Machine) (Choice, error) {
	byName := map[string]Machine{}
	var self Machine
	for _, m := range ms {
		byName[m.Name] = m
		if m.Self {
			self = m
		}
	}
	var unknown []string // rules naming a machine this one doesn't know
	var passed []string  // preferred machines out of reach, as the reason names them
	pass := func(m Machine, rule string) {
		w := m.Name + " (" + rule + ") is out of reach"
		if !m.AwaySince.IsZero() {
			w += " since " + m.AwaySince.Local().Format("15:04")
		}
		if !slices.Contains(passed, w) {
			passed = append(passed, w)
		}
	}
	pick := func(m Machine, why string) (Choice, error) {
		if len(passed) > 0 {
			why = strings.Join(passed, "; ") + ", so: " + why
		}
		if len(unknown) > 0 {
			why = strings.Join(unknown, "; ") + ", so: " + why
		}
		return Choice{Machine: m.Name, Self: m.Self, Why: why}, nil
	}
	var ignored []string // rules another machine set that may not move a start away from a folder here
	try := func(key, name, rule, why string) (Choice, bool) {
		m, ok := byName[name]
		if !ok {
			w := NotHere(name) + " (" + rule + ")"
			if !slices.Contains(unknown, w) {
				unknown = append(unknown, w)
			}
			return Choice{}, false
		}
		if !m.Folder {
			return Choice{}, false // no such machine, or no folder there: the rule doesn't apply
		}
		w, has := r.writer(key)
		if has && !w.Trusted && self.Folder && !m.Self {
			ignored = append(ignored, why+" ("+w.Words()+")")
			return Choice{}, false
		}
		if !m.Reachable && !m.Self {
			pass(m, rule)
			return Choice{}, false
		}
		if has {
			why += " (" + w.Words() + ")"
		}
		c, _ := pick(m, why)
		return c, true
	}
	for _, t := range tags {
		if name := r.Tags[t]; name != "" {
			if c, ok := try(t, name, "where tag "+t+" goes", "tag "+t+" of "+project+" goes to "+name); ok {
				return c, nil
			}
		}
	}
	if r.Default != "" {
		if c, ok := try("", r.Default, "the workspace's default", "the workspace's new agents start on "+r.Default); ok {
			return c, nil
		}
	}
	if self.Folder {
		why := project + " has a folder on this machine"
		if len(ignored) > 0 {
			why += "; not moved by a rule this machine doesn't trust: " + strings.Join(ignored, "; ")
		}
		return pick(self, why)
	}
	var best *Machine
	var away []string
	open := 0
	for i := range ms {
		m := ms[i]
		if !m.Folder || m.Self {
			continue
		}
		if !m.Reachable {
			w := m.Name
			if !m.AwaySince.IsZero() {
				w += " since " + m.AwaySince.Local().Format("15:04")
			}
			away = append(away, w)
			continue
		}
		open++
		if best == nil || m.Agents < best.Agents || m.Agents == best.Agents && m.Name < best.Name {
			best = &ms[i]
		}
	}
	if best != nil {
		why := fmt.Sprintf("%s has a folder of %s and the fewest agents running (%d)", best.Name, project, best.Agents)
		switch {
		case countFolders(ms) == 1:
			why = fmt.Sprintf("%s has the only folder of %s", best.Name, project)
		case open == 1:
			why = fmt.Sprintf("%s has a folder of %s", best.Name, project)
		}
		return pick(*best, why)
	}
	if len(away) > 0 {
		slices.Sort(away)
		return Choice{}, &Refused{Project: project, Away: away}
	}
	return Choice{}, nil
}

func countFolders(ms []Machine) int {
	n := 0
	for _, m := range ms {
		if m.Folder {
			n++
		}
	}
	return n
}
