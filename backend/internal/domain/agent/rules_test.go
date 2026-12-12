package agent

import (
	"errors"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/model"
)

func TestCanTakePrompt(t *testing.T) {
	claude := func(s model.Status) Target { return Target{Status: s, Tool: "claude", Trusted: true} }
	codex := func(s model.Status) Target { return Target{Status: s, Tool: "codex"} } // started here: no status to trust
	cases := []struct {
		name string
		t    Target
		how  Send
		stop bool
		err  error
	}{
		{"idle takes it", claude(model.Idle), Wait, false, nil},
		{"idle, interrupt: nothing to stop", claude(model.Idle), Interrupt, false, nil},
		{"idle, ahead", claude(model.Idle), Ahead, false, nil},
		{"error state takes it", claude(model.Error), Wait, false, nil},
		{"running refuses", claude(model.Running), Wait, false, ErrBusy},
		{"running, interrupt: stop first", claude(model.Running), Interrupt, true, nil},
		{"running, ahead: its own queue takes it", claude(model.Running), Ahead, false, nil},
		{"waiting refuses", claude(model.Waiting), Wait, false, ErrAsking},
		{"waiting, interrupt: dismiss first", claude(model.Waiting), Interrupt, true, nil},
		{"waiting, ahead still refuses", claude(model.Waiting), Ahead, false, ErrAsking},
		{"starting refuses", claude(model.Starting), Wait, false, ErrStarting},
		{"starting, interrupt still refuses", claude(model.Starting), Interrupt, false, ErrStarting},
		{"starting, ahead still refuses", claude(model.Starting), Ahead, false, ErrStarting},
		{"exited refuses", claude(model.Exited), Wait, false, ErrExited},
		{"exited, interrupt", claude(model.Exited), Interrupt, false, ErrExited},
		{"exited, ahead", claude(model.Exited), Ahead, false, ErrExited},
		{"untrusted running takes it", codex(model.Running), Wait, false, nil},
		{"untrusted starting takes it", codex(model.Starting), Wait, false, nil},
		{"untrusted, interrupt: stop first", codex(model.Idle), Interrupt, true, nil},
		{"untrusted, ahead", codex(model.Running), Ahead, false, nil},
		{"untrusted exited refuses", codex(model.Exited), Wait, false, ErrExited},
		{"read-only before exited", Target{Status: model.Exited, Tool: "claude", Trusted: true, ReadOnly: true}, Wait, false, ErrReadOnly},
		{"read-only idle", Target{Status: model.Idle, Tool: "codex", ReadOnly: true}, Interrupt, false, ErrReadOnly},
	}
	for _, c := range cases {
		stop, err := CanTakePrompt(c.t, c.how)
		if stop != c.stop || !errors.Is(err, c.err) || (c.err == nil) != (err == nil) {
			t.Errorf("%s: stop %v, err %v; want %v, %v", c.name, stop, err, c.stop, c.err)
		}
	}
}

func TestCanTakePrompt_ReadOnlySentences(t *testing.T) {
	_, err := CanTakePrompt(Target{Tool: "claude", ReadOnly: true}, Wait)
	if want := "the deck can't type into this session: this session runs in another terminal, and nothing can type into another app's terminal; start agents from the deck (agentctl new, or start_agent over MCP) to give them tasks"; err.Error() != want {
		t.Errorf("claude: %q", err)
	}
	_, err = CanTakePrompt(Target{Tool: "codex", ReadOnly: true}, Wait)
	if want := "the deck can't type into this session: this is a Codex app session; give it tasks in the Codex app"; err.Error() != want {
		t.Errorf("codex: %q", err)
	}
}

func TestCheckAnswer(t *testing.T) {
	q := &model.Prompt{ID: "p1", Options: []model.Option{{Key: "1", Label: "yes"}, {Key: "2", Label: "no"}}}
	cases := []struct {
		name    string
		status  model.Status
		open    *model.Prompt
		id, key string
		label   string
		err     error
	}{
		{"an option", model.Waiting, q, "p1", "2", "no", nil},
		{"not an option", model.Waiting, q, "p1", "3", "", ErrBadKey},
		{"another question", model.Waiting, q, "p0", "1", "", ErrStalePrompt},
		{"no question", model.Waiting, nil, "p1", "1", "", ErrStalePrompt},
		{"no longer waiting", model.Running, q, "p1", "1", "", ErrStalePrompt},
		{"stale before bad key", model.Idle, q, "p1", "9", "", ErrStalePrompt},
	}
	for _, c := range cases {
		o, err := CheckAnswer(c.status, c.open, c.id, c.key)
		if o.Label != c.label || err != c.err {
			t.Errorf("%s: %q, %v; want %q, %v", c.name, o.Label, err, c.label, c.err)
		}
	}
}

func TestCanRestart(t *testing.T) {
	ok := Restartable{Status: model.Idle, Tool: "claude", SessionID: "s1"}
	with := func(f func(*Restartable)) Restartable { r := ok; f(&r); return r }
	const ended = "ended: agentctl resume brings it back"
	cases := []struct {
		name        string
		r           Restartable
		force, need bool
		why         string
	}{
		{"idle with a session", ok, false, true, ""},
		{"watched", with(func(r *Restartable) { r.External = true }), true, true, "not started by the deck (a watched session)"},
		{"shell", with(func(r *Restartable) { r.Tool = "shell" }), false, true, "a shell has no conversation to resume"},
		{"codex", with(func(r *Restartable) { r.Tool = "codex" }), false, true, "the deck can't resume Codex yet"},
		{"other tool", with(func(r *Restartable) { r.Tool = "gemini" }), false, true, "only Claude agents can be restarted"},
		{"simulated", with(func(r *Restartable) { r.Sim = true }), false, true, "a simulated agent"},
		{"simulated, no session needed", with(func(r *Restartable) { r.Sim = true }), false, false, ""},
		{"no session", with(func(r *Restartable) { r.SessionID = "" }), false, true, NoSession},
		{"no session, none needed", with(func(r *Restartable) { r.SessionID = "" }), false, false, ""},
		{"exited", with(func(r *Restartable) { r.Status = model.Exited }), true, true, ended},
		{"lost", with(func(r *Restartable) { r.Lost = true }), true, true, ended},
		{"working", with(func(r *Restartable) { r.Status = model.Running }), false, true, "busy: working (--force restarts it anyway)"},
		{"working, forced", with(func(r *Restartable) { r.Status = model.Running }), true, true, ""},
		{"asking", with(func(r *Restartable) { r.Status = model.Waiting }), false, true, "busy: waiting on a question (--force restarts it anyway)"},
		{"asking, forced", with(func(r *Restartable) { r.Status = model.Waiting }), true, true, ""},
		{"starting", with(func(r *Restartable) { r.Status = model.Starting }), false, true, "busy: starting"},
		{"starting, forced", with(func(r *Restartable) { r.Status = model.Starting }), true, true, ""},
	}
	for _, c := range cases {
		why := CanRestart(c.r, c.force, c.need)
		if why != c.why {
			t.Errorf("%s: %q, want %q", c.name, why, c.why)
		}
	}
}

// The rule errors' sentences are what callers read over HTTP, Deck Link and MCP.
func TestRuleErrorSentences(t *testing.T) {
	for err, want := range map[error]string{
		ErrBusy:        "the agent is working on a turn: wait until it is idle, or send with interrupt to stop it first",
		ErrAsking:      "the agent is waiting on a question: answer it instead (or send with interrupt to dismiss the question first)",
		ErrStarting:    "the agent is still starting: try again in a few seconds",
		ErrExited:      "the agent has exited: resume it first",
		ErrReadOnly:    "the deck can't type into this session",
		ErrStalePrompt: "prompt changed",
		ErrBadKey:      "not an option of the current prompt",
	} {
		if err.Error() != want {
			t.Errorf("%q, want %q", err, want)
		}
	}
	if NoSession != "no session to resume" {
		t.Errorf("NoSession: %q", NoSession)
	}
}
