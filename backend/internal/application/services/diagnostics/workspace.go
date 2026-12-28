package diagnostics

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/deckfacts"
	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
)

// WorkspaceProblem is one way the machines of a workspace can be stuck,
// from your side, and what to do about it (GET /admin/v1/system
// "workspaceProblems", one agentctl doctor line each).
type WorkspaceProblem struct {
	Detail string `json:"detail"`
	Fix    string `json:"fix"`
}

// MemberLinkWait is how long a member may stay unlinked here before the
// doctor says so: introductions and joins take a few heartbeats, more while
// a machine is asleep.
const MemberLinkWait = time.Hour

// WorkspaceProblemsOf words what can keep the machines of this workspace
// from seeing the same state, at f.Now; nil when nothing does.
func WorkspaceProblemsOf(f deckfacts.WorkspaceFacts) []WorkspaceProblem {
	now := f.Now
	var out []WorkspaceProblem
	add := func(detail, fix string) { out = append(out, WorkspaceProblem{Detail: detail, Fix: fix}) }

	if f.Leaving {
		var names []string
		for _, p := range f.Peers {
			names = append(names, p.Machine)
		}
		add("this machine left its workspace, but the leave didn't finish: "+strings.Join(names, ", ")+" still listed here",
			"run agentctl machines leave again: it tells them this machine left and empties its shared projects, links and map")
	}
	if f.NoFeedKey {
		add("this machine has no feed key, so the other machines leave out everything it shares (projects, links, map tiles)",
			"restart agentctl; if it stays, the service log says why under \"no feed key\" (the key store can't be read)")
	}
	for _, p := range f.Peers {
		them := p.Machine
		switch {
		case p.HeldBecause != "":
			add(them+" is cut off here since "+when(p.HeldSince, now)+": "+p.HeldBecause+" introduced it and was removed, so "+them+" may be "+p.HeldBecause+"'s own way back in",
				"if "+them+" is yours, let it back: agentctl machines confirm "+them+"; if not, take it out: agentctl machines remove "+them)
		case p.HalfJoined:
			add(them+"'s join didn't finish (started "+when(p.Joined, now)+"): the two machines can't reach each other",
				"take it out here (agentctl machines remove "+them+"), then join again: agentctl machines invite here, and agentctl machines join on "+them)
		case !p.FeedRefused.IsZero() && p.FeedNone:
			add(them+" keeps no shared feed (since "+when(p.FeedRefused, now)+"; "+versions(them, p.Version, f.Version)+"), so it doesn't see this machine's projects, links and map",
				"update "+them+" to this machine's version")
		case !p.FeedRefused.IsZero():
			detail := them + " doesn't take this machine's shared changes since " + when(p.FeedRefused, now) + " (" + versions(them, p.Version, f.Version) + ")"
			fix := "update " + them + " and this machine to the same version"
			if p.Version != "" && p.Version == f.Version {
				if p.FeedRefusedWhy != "" {
					detail += ": " + p.FeedRefusedWhy
				}
				fix = "look at the service log on " + them + " for why it refuses; agentctl doctor there says more"
			}
			add(detail, fix)
		case !p.FeedPaused.IsZero():
			add(them+" doesn't take this machine's shared changes since "+when(p.FeedPaused, now)+": this machine's clock readings are ahead",
				"keep automatic date and time on, on each machine; readings ahead catch up by themselves")
		}
	}
	// The wait for a member starts at the latest of its record, when this
	// machine first saw it unlinked, and when this machine joined the
	// workspace (its first link): a record older than the join says nothing.
	var joined time.Time
	for _, p := range f.Peers {
		if !p.Joined.IsZero() && (joined.IsZero() || p.Joined.Before(joined)) {
			joined = p.Joined
		}
	}
	port := f.Port
	if port == "" {
		port = "7341"
	}
	for _, m := range f.Members {
		for _, t := range []time.Time{m.Seen, joined} {
			if t.After(m.Since) {
				m.Since = t
			}
		}
		stuck := m.LastError != "" || (!m.Since.IsZero() && now.Sub(m.Since) >= MemberLinkWait)
		if !stuck {
			continue
		}
		detail := m.Machine + " is in the workspace but not linked with this machine"
		switch {
		case m.State == "joining" && m.By != "":
			detail += " (introduced by " + m.By + ")"
		case m.By != "":
			detail += " (on " + m.By + "'s list)"
		}
		if !m.Since.IsZero() {
			detail += ", since " + when(m.Since, now)
		}
		if m.LastError != "" {
			detail += "; the last try to join it said: " + m.LastError
		}
		add(detail, "is "+m.Machine+" on, with agents deck running and port "+port+" open? It links by itself once the two can reach each other")
	}
	for _, name := range f.Disputed {
		add(name+" was offered with two CAs: the shared feed leaves out what is written in its name until an admin here keeps one",
			"run agentctl machines on "+name+" (its first line shows its CA), then here: agentctl machines resolve "+name+" --ca <that fingerprint>")
	}
	out = append(out, viewProblems(f.View, now)...)
	for i := range out { // names, versions and errors can come from other machines
		out[i].Detail, out[i].Fix = plainLine(out[i].Detail), plainLine(out[i].Fix)
	}
	return out
}

// plainLine is s without control characters (C0, DEL, C1, invalid UTF-8).
func plainLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r >= 0x80 && r <= 0x9f || r == utf8.RuneError {
			return -1
		}
		return r
	}, s)
}

// viewProblems words what the owner should know about this machine's view
// password.
func viewProblems(v deckfacts.ViewFacts, now time.Time) []WorkspaceProblem {
	var out []WorkspaceProblem
	who := func(by string) string {
		if by == "web" {
			return "the dashboard"
		}
		return "a program on this computer"
	}
	if !v.First.IsZero() {
		out = append(out, WorkspaceProblem{
			Detail: "viewing was turned on " + when(v.First, now) + ": " + who(v.FirstBy) +
				" set this machine's first view password, and whoever knows it can view this machine from another machine of the workspace",
			Fix: "nothing to do if that was you; if not, set your own (agentctl machines view-password reset) and look at audit.log for what asked; this line goes a day after",
		})
	}
	if !v.Reset.IsZero() {
		by := who(v.ResetBy)
		out = append(out, WorkspaceProblem{
			Detail: "this machine's view password was reset " + when(v.Reset, now) + " without the old one, by " + by +
				": whoever knows the new one can view this machine from another machine of the workspace",
			Fix: "if that wasn't you, set your own (agentctl machines view-password reset) and look at audit.log for what asked; this line goes a day after the reset",
		})
	}
	if now.Before(v.LockedUntil) {
		out = append(out, WorkspaceProblem{
			Detail: fmt.Sprintf("no machine can view this one until %s: too many wrong view passwords came from all machines together (%d within %s, or %d within a day)",
				when(v.LockedUntil, now), viewpass.TotalTries, hours(viewpass.TotalWindow), viewpass.DayTries),
			Fix: "audit.log has each one (view-open, 401) under the machine it came from; take out a machine you don't know (agentctl machines remove <name>). The lock ends by itself, and a new password doesn't lift it. To end it now: move view-attempts.json out of the data folder and restart agents deck (the count starts again)",
		})
	} else if v.WrongDay >= viewpass.DayTries/2 {
		out = append(out, WorkspaceProblem{
			Detail: fmt.Sprintf("%d wrong view passwords came for this machine in the last day, from all machines together: at %d no machine can view it for a while",
				v.WrongDay, viewpass.DayTries),
			Fix: "audit.log has each one (view-open, 401) under the machine it came from; take out a machine you don't know (agentctl machines remove <name>)",
		})
	}
	if v.Unreadable != "" {
		out = append(out, WorkspaceProblem{
			Detail: "no machine can view this one: the count of wrong view passwords can't be read (" + v.Unreadable + ")",
			Fix:    "make view-attempts.json in the data folder readable again. It is never written over while it can't be read; if it is broken for good, move it away and the count starts again",
		})
	}
	return out
}

// hours is d as "an hour" or "N hours".
func hours(d time.Duration) string {
	if d == time.Hour {
		return "an hour"
	}
	return fmt.Sprintf("%d hours", int(d.Hours()))
}

// RemovedLine says who removed this machine from its workspace, and when
// (agentctl doctor, agentctl machines).
//
// RemovedHint is how to come back, after it.
const RemovedHint = "to join again, get a new join code from a machine in the workspace (agentctl machines invite there)"

func RemovedLine(by string, at, now time.Time) string {
	if at.IsZero() {
		return by + " removed this machine from the workspace"
	}
	return by + " removed this machine from the workspace at " + when(at, now)
}

// versions says which version each machine runs, as far as it is known.
func versions(them, theirs, ours string) string {
	switch {
	case theirs == "":
		return "its version isn't known yet, this machine runs " + ours
	case theirs == ours:
		return "both run " + ours
	}
	return fmt.Sprintf("%s runs %s, this machine %s", them, theirs, ours)
}

// when is a time, local, with the day when it isn't today.
func when(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	if t.Format("2006-01-02") != now.Format("2006-01-02") {
		return t.Format("Jan 2 15:04")
	}
	return t.Format("15:04")
}
