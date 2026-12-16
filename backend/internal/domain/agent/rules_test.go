package agent

import (
	"errors"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

func TestCanTakePrompt(t *testing.T) {
	claude := func(s model.Status) Target { return Target{Status: s, Tool: "claude", Trusted: true} }
	codex := func(s model.Status) Target { return Target{Status: s, Tool: "codex"} } // started here: no status to trust
	cases := []struct {
		name string
		t    Target
		how  prompt.SendMode
		stop bool
		err  error
	}{
		{"idle takes it", claude(model.Idle), prompt.Now, false, nil},
		{"idle, interrupt: nothing to stop", claude(model.Idle), prompt.Interrupt, false, nil},
		{"idle, ahead", claude(model.Idle), prompt.Type, false, nil},
		{"error state takes it", claude(model.Error), prompt.Now, false, nil},
		{"running refuses", claude(model.Running), prompt.Now, false, ErrBusy},
		{"running, interrupt: stop first", claude(model.Running), prompt.Interrupt, true, nil},
		{"running, ahead: its own queue takes it", claude(model.Running), prompt.Type, false, nil},
		{"running, queued: delivered as now, so busy", claude(model.Running), prompt.Queue, false, ErrBusy},
		{"waiting refuses", claude(model.Waiting), prompt.Now, false, ErrAsking},
		{"waiting, interrupt: dismiss first", claude(model.Waiting), prompt.Interrupt, true, nil},
		{"waiting, ahead still refuses", claude(model.Waiting), prompt.Type, false, ErrAsking},
		{"starting refuses", claude(model.Starting), prompt.Now, false, ErrStarting},
		{"starting, interrupt still refuses", claude(model.Starting), prompt.Interrupt, false, ErrStarting},
		{"starting, ahead still refuses", claude(model.Starting), prompt.Type, false, ErrStarting},
		{"exited refuses", claude(model.Exited), prompt.Now, false, ErrExited},
		{"exited, interrupt", claude(model.Exited), prompt.Interrupt, false, ErrExited},
		{"exited, ahead", claude(model.Exited), prompt.Type, false, ErrExited},
		{"untrusted running takes it", codex(model.Running), prompt.Now, false, nil},
		{"untrusted starting takes it", codex(model.Starting), prompt.Now, false, nil},
		{"untrusted, interrupt: stop first", codex(model.Idle), prompt.Interrupt, true, nil},
		{"untrusted, ahead", codex(model.Running), prompt.Type, false, nil},
		{"untrusted exited refuses", codex(model.Exited), prompt.Now, false, ErrExited},
		{"read-only before exited", Target{Status: model.Exited, Tool: "claude", Trusted: true, ReadOnly: true}, prompt.Now, false, ErrReadOnly},
		{"read-only idle", Target{Status: model.Idle, Tool: "codex", ReadOnly: true}, prompt.Interrupt, false, ErrReadOnly},
	}
	for _, c := range cases {
		stop, err := CanTakePrompt(c.t, c.how)
		if stop != c.stop || !errors.Is(err, c.err) || (c.err == nil) != (err == nil) {
			t.Errorf("%s: stop %v, err %v; want %v, %v", c.name, stop, err, c.stop, c.err)
		}
	}
}

func TestCanTakePrompt_ReadOnlySentences(t *testing.T) {
	_, err := CanTakePrompt(Target{Tool: "claude", ReadOnly: true}, prompt.Now)
	if want := "the deck can't type into this session: this session runs in another terminal, and nothing can type into another app's terminal; start agents from the deck (agentctl new, or start_agent over MCP) to give them tasks"; err.Error() != want {
		t.Errorf("claude: %q", err)
	}
	_, err = CanTakePrompt(Target{Tool: "codex", ReadOnly: true}, prompt.Now)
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

// An answer typed into a terminal also needs a label: the rest is
// CheckAnswer.
func TestCheckTypedAnswer(t *testing.T) {
	q := &model.Prompt{ID: "p1", Options: []model.Option{{Key: "1", Label: "yes"}, {Key: "2"}}}
	for _, c := range []struct {
		status model.Status
		id     string
		key    string
		label  string
		err    error
	}{
		{model.Waiting, "p1", "1", "yes", nil},
		{model.Waiting, "p1", "2", "", ErrBadKey},
		{model.Waiting, "p1", "3", "", ErrBadKey},
		{model.Waiting, "p0", "2", "", ErrStalePrompt},
		{model.Running, "p1", "1", "", ErrStalePrompt},
	} {
		o, err := CheckTypedAnswer(c.status, q, c.id, c.key)
		if o.Label != c.label || err != c.err {
			t.Errorf("%s %s %s: %q, %v; want %q, %v", c.status, c.id, c.key, o.Label, err, c.label, c.err)
		}
	}
}

// Which labels say no: the word "no" alone or followed by a space, comma,
// period or parenthesis, in any case. "Nope" is not the word "no" and no
// Claude Code or Codex prompt offers it, so it goes on like "Now".
func TestDeclines(t *testing.T) {
	for label, want := range map[string]bool{
		"No": true, "no": true, "NO": true, " no ": true,
		"No, and tell Claude what to do differently (esc)": true,
		"no, and tell Claude what to do differently":       true,
		"No (esc)": true, "No(esc)": true, "No.": true, "No thanks": true,
		"No — leave it as it is": true,
		"Now":                    false, "now": false, "Node.js": false, "Notes": false, "None of these": false,
		"Normal": false, "Nope": false, "not now": false, "No-op": false, "Yes": false,
		"Yes, and don't ask again": false, "": false, "n": false, "know": false, "say no": false,
		"Ño": false,
	} {
		if Declines(label) != want {
			t.Errorf("Declines(%q) = %v, want %v", label, !want, want)
		}
	}
}

// What an answer leads to, and what Esc stops.
func TestAfterAnswerAndEscape(t *testing.T) {
	for _, c := range []struct {
		label string
		menu  bool
		want  Event
	}{
		{"yes", false, Working},
		{"yes, and don't ask again for npm ci", false, Working},
		{"no", false, Done},
		{"no, and tell Claude what to do differently", false, Done},
		{"not now", false, Working},
		{"never mind", false, Working},
		{"rotating refresh tokens", false, Working},
		{"no", true, Launched},
		{"yes", true, Launched},
	} {
		if got := AfterAnswer(c.label, c.menu); got != c.want {
			t.Errorf("%q (menu %v): %s, want %s", c.label, c.menu, got, c.want)
		}
	}
	for s, want := range map[model.Status]bool{model.Running: true, model.Waiting: true,
		model.Idle: false, model.Starting: false, model.Exited: false, model.Error: false} {
		if EscapeStops(s) != want {
			t.Errorf("Esc on %s: %v, want %v", s, !want, want)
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
