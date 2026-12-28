package diagnostics

import (
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/deckfacts"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/hostcheck"
)

func TestWorkspaceProblemsOf(t *testing.T) {
	now := time.Now()
	since := now.Add(-2 * time.Hour)
	cases := []struct {
		name   string
		f      deckfacts.WorkspaceFacts
		detail string // a part of the one problem's detail ("": none)
		fix    string // a part of its fix
	}{
		{"nothing", deckfacts.WorkspaceFacts{Version: "0.8.0", Peers: []deckfacts.PeerWorkspace{{Machine: "attic", Version: "0.8.0"}}}, "", ""},
		{"no feed", deckfacts.WorkspaceFacts{Version: "0.8.0", Peers: []deckfacts.PeerWorkspace{{Machine: "attic", Version: "0.7.0", FeedRefused: since, FeedNone: true}}},
			"attic keeps no shared feed", "update attic to this machine's version"},
		{"refused, versions differ", deckfacts.WorkspaceFacts{Version: "0.8.0", Peers: []deckfacts.PeerWorkspace{{Machine: "attic", Version: "0.8.1", FeedRefused: since}}},
			"attic doesn't take this machine's shared changes since", "update attic and this machine to the same version"},
		{"refused, same version", deckfacts.WorkspaceFacts{Version: "0.8.0", Peers: []deckfacts.PeerWorkspace{{Machine: "attic", Version: "0.8.0", FeedRefused: since, FeedRefusedWhy: "made-up reason"}}},
			"both run 0.8.0): made-up reason", "service log on attic"},
		{"paused", deckfacts.WorkspaceFacts{Peers: []deckfacts.PeerWorkspace{{Machine: "attic", FeedPaused: since}}},
			"clock readings are ahead", "automatic date and time"},
		{"no feed key", deckfacts.WorkspaceFacts{NoFeedKey: true}, "no feed key", "restart agentctl"},
		{"held", deckfacts.WorkspaceFacts{Peers: []deckfacts.PeerWorkspace{{Machine: "build-2", HeldBecause: "attic", HeldSince: since}}},
			"build-2 is cut off here since", "agentctl machines confirm build-2; if not, take it out: agentctl machines remove build-2"},
		{"half joined", deckfacts.WorkspaceFacts{Peers: []deckfacts.PeerWorkspace{{Machine: "loft", HalfJoined: true, Joined: since}}},
			"loft's join didn't finish", "agentctl machines remove loft"},
		{"member never links", deckfacts.WorkspaceFacts{Members: []deckfacts.PendingMember{{Machine: "loft", State: "member", By: "attic", Since: since}}},
			"loft is in the workspace but not linked with this machine (on attic's list)", "port 7341 open"},
		{"member, failed join", deckfacts.WorkspaceFacts{Members: []deckfacts.PendingMember{{Machine: "loft", State: "joining", By: "attic", LastError: "nothing answers at 192.0.2.9:7341"}}},
			"(introduced by attic); the last try to join it said: nothing answers at 192.0.2.9:7341", "port 7341 open"},
		{"member, old record, seen just now", deckfacts.WorkspaceFacts{Members: []deckfacts.PendingMember{{Machine: "loft", State: "member", Since: since, Seen: now.Add(-time.Minute)}}}, "", ""},
		{"member, old record, seen over an hour ago", deckfacts.WorkspaceFacts{Port: "7444", Members: []deckfacts.PendingMember{{Machine: "loft", State: "member", Since: now.Add(-48 * time.Hour), Seen: since}}},
			"since " + when(since, now), "port 7444 open"},
		{"view password reset", deckfacts.WorkspaceFacts{View: deckfacts.ViewFacts{Reset: since, ResetBy: "local"}},
			"view password was reset " + when(since, now) + " without the old one, by a program on this computer", "agentctl machines view-password reset"},
		{"a first view password", deckfacts.WorkspaceFacts{View: deckfacts.ViewFacts{First: since, FirstBy: "local"}},
			"viewing was turned on " + when(since, now) + ": a program on this computer set this machine's first view password", "agentctl machines view-password reset"},
		{"view password reset on the dashboard", deckfacts.WorkspaceFacts{View: deckfacts.ViewFacts{Reset: since, ResetBy: "web"}},
			"without the old one, by the dashboard", "audit.log"},
		{"viewing locked for every machine", deckfacts.WorkspaceFacts{Now: now, View: deckfacts.ViewFacts{LockedUntil: now.Add(time.Hour)}},
			"no machine can view this one until " + when(now.Add(time.Hour), now) + ": too many wrong view passwords came from all machines together (20 within an hour, or 50 within a day)", "move view-attempts.json out of the data folder and restart"},
		{"half of a day's wrong passwords", deckfacts.WorkspaceFacts{Now: now, View: deckfacts.ViewFacts{WrongDay: 25}},
			"25 wrong view passwords came for this machine in the last day, from all machines together: at 50 no machine can view it", "agentctl machines remove <name>"},
		{"under half of a day's wrong passwords", deckfacts.WorkspaceFacts{Now: now, View: deckfacts.ViewFacts{WrongDay: 24}}, "", ""},
		{"viewing was locked, and is over", deckfacts.WorkspaceFacts{Now: now, View: deckfacts.ViewFacts{LockedUntil: now.Add(-time.Second)}}, "", ""},
		{"the count can't be read", deckfacts.WorkspaceFacts{Now: now, View: deckfacts.ViewFacts{Unreadable: "view-attempts.json can't be read (permission denied)"}},
			"no machine can view this one: the count of wrong view passwords can't be read (view-attempts.json can't be read (permission denied))", "move it away"},
		{"member, just added", deckfacts.WorkspaceFacts{Members: []deckfacts.PendingMember{{Machine: "loft", State: "member", Since: now.Add(-time.Minute)}}}, "", ""},
		{"wedged leave", deckfacts.WorkspaceFacts{Leaving: true, Peers: []deckfacts.PeerWorkspace{{Machine: "attic"}}},
			"the leave didn't finish: attic still listed here", "agentctl machines leave again"},
		{"dispute", deckfacts.WorkspaceFacts{Disputed: []string{"loft"}}, "loft was offered with two CAs", "agentctl machines resolve loft --ca"},
	}
	for _, c := range cases {
		c.f.Now = now
		got := WorkspaceProblemsOf(c.f)
		if c.detail == "" {
			if len(got) != 0 {
				t.Errorf("%s: want none, got %+v", c.name, got)
			}
			continue
		}
		if len(got) != 1 || !strings.Contains(got[0].Detail, c.detail) || !strings.Contains(got[0].Fix, c.fix) {
			t.Errorf("%s: got %+v\nwant detail ~%q fix ~%q", c.name, got, c.detail, c.fix)
		}
	}
}

// A removal by another machine is one doctor line, a fact rather than a
// warning: nothing is wrong unless the machine wants back in.
func TestDoctorRemoved(t *testing.T) {
	h := host()
	h.Removed = func() string { return "attic removed this machine from the workspace at 14:02" }
	got := check(t, h)
	if !strings.Contains(got, "0 workspace: attic removed this machine from the workspace at 14:02; to join again, get a new join code") {
		t.Errorf("got:\n%s", got)
	}
	h.Removed = func() string { return "" }
	if got := check(t, h); strings.Contains(got, "removed this machine") {
		t.Errorf("a removal line without one:\n%s", got)
	}
}

// Each workspace problem is one doctor line with its fix, only while the
// service runs.
func TestDoctorWorkspaceProblems(t *testing.T) {
	h := host()
	h.WorkspaceProblems = func() []hostcheck.Problem {
		return []hostcheck.Problem{{Detail: "attic keeps no shared feed", Fix: "update attic"}, {Detail: "no feed key", Fix: "restart agentctl"}}
	}
	got := check(t, h)
	for _, want := range []string{"1 workspace: attic keeps no shared feed / fix: update attic\n", "1 workspace: no feed key / fix: restart agentctl\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("got:\n%s\nwant a line:\n%s", got, want)
		}
	}
	h.Running = func() (string, bool) { return "", false }
	if got := check(t, h); strings.Contains(got, " workspace: ") {
		t.Errorf("the service isn't running, yet:\n%s", got)
	}
}

// Doctor's workspace lines carry other machines' versions and errors: no
// control characters in them.
func TestWorkspaceProblemsHaveNoControlCharacters(t *testing.T) {
	now := time.Now()
	f := deckfacts.WorkspaceFacts{Now: now, Version: "0.8.0", Peers: []deckfacts.PeerWorkspace{{
		Machine: "attic", Version: "0.8.0\x1b]0;owned\x07", FeedRefused: now.Add(-time.Hour)}}}
	ps := WorkspaceProblemsOf(f)
	if len(ps) == 0 {
		t.Fatal("no problem")
	}
	for _, p := range ps {
		if strings.ContainsAny(p.Detail+p.Fix, "\x1b\x07") {
			t.Fatalf("control characters: %q / %q", p.Detail, p.Fix)
		}
	}
}

func TestWorkspaceProblemsDropDirectionOverrides(t *testing.T) {
	now := time.Now()
	f := deckfacts.WorkspaceFacts{Now: now, Version: "0.8.0", Peers: []deckfacts.PeerWorkspace{{
		Machine: "attic", Version: "0.8.0‮1.9.0", FeedRefused: now.Add(-time.Hour)}}}
	for _, p := range WorkspaceProblemsOf(f) {
		if strings.ContainsRune(p.Detail+p.Fix, 0x202e) {
			t.Fatalf("override kept: %q", p.Detail)
		}
	}
}
