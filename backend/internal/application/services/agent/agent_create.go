package agent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Create starts a new agent in a detached tmux session and returns its id.
func (d *Lifecycle) Create(o controller.CreateOpts) (string, error) {
	dir, title, tool := o.Dir, o.Title, o.Tool
	if dir == "" {
		return "", errors.New("dir required")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		return "", fmt.Errorf("not a directory: %s", abs)
	}
	if err := d.landing(abs); err != nil {
		return "", err
	}
	if tool == "" {
		tool = "claude"
	}
	titleSet := title != ""
	if title == "" {
		title = filepath.Base(abs) // placeholder until Claude names the session
	} else {
		title = d.uniqueTitle(title)
	}
	id := store.NewID()
	e := &sessions.Entry{Session: sessions.Tmux("a-" + id)}
	e.A = model.Agent{ID: id, Title: title, Tool: tool, Status: agent.FirstStatus(tool), Cwd: abs, Folder: filepath.Base(abs)}
	e.TitleSet = titleSet

	var inner []string
	switch tool {
	case "claude":
		e.SessionID = store.NewUUID()
		acc := d.Accounts.Default()
		if o.Account != "" {
			a, ok := d.Accounts.Find(o.Account)
			if !ok {
				return "", fmt.Errorf("no account named %q", o.Account)
			}
			acc = a
		}
		e.Account = acc.Name
		inner = nil // the Claude command, below
	case "codex", "gemini", "opencode":
		inner = []string{tool}
	case "sim":
		e.Sim, e.A.Tool = true, "claude" // looks like Claude everywhere
		e.Transcript = d.Commands.SimTranscript(id)
		speed := o.Speed
		if speed <= 0 {
			speed = 1
		}
		patience := o.Patience
		if patience == 0 {
			patience = 45
		}
		inner = []string{d.Agentctl, "sim-agent", "--dir", abs, "--speed", fmt.Sprint(speed),
			"--patience", fmt.Sprint(patience), "--transcript", e.Transcript}
	case "shell":
		inner = []string{d.Commands.Shell()}
	default:
		return "", fmt.Errorf("unknown tool %q", tool)
	}
	// A login shell gives the agent the user's normal PATH and environment.
	argv := d.Commands.Login(inner)
	if tool == "claude" {
		argv = d.Commands.Claude(explicitTitle(*e), d.Commands.AccountOf(e.Account, e.Transcript), []string{"--session-id", e.SessionID})
	}
	env := d.Commands.Env(id)
	d.Store.Add(e)
	if err := d.Server.Start(e.TmuxName, abs, env, argv); err != nil {
		d.Store.Remove(id)
		return "", err
	}
	if tool != "claude" && tool != "shell" && tool != "sim" {
		// No hooks for other tools: show them as running until they exit.
		d.Store.Update(id, func(e *sessions.Entry) bool { e.Apply(agent.Working); return true })
	}
	return id, nil
}

// uniqueTitle is base, or base-2, base-3 and on: a title no agent on the
// deck has while it runs, other machines' agents too.
func (d *Lifecycle) uniqueTitle(base string) string {
	taken := map[string]bool{}
	for _, a := range d.State().Agents {
		if a.Status != model.Exited {
			taken[a.Title] = true
		}
	}
	if !taken[base] {
		return base
	}
	for i := 2; ; i++ {
		if t := fmt.Sprintf("%s-%d", base, i); !taken[t] {
			return t
		}
	}
}
