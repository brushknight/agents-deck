package daemon

import (
	"context"
	"path/filepath"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/launcher"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/statefile"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/accounts"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/proc"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
)

// Files is where the daemon keeps history.json (sessions you can resume),
// watched.json and offdeck.json (Claude sessions started by hand that you
// put on the deck or took off it). Serve sets it (filestore.JSON) before
// the daemon starts.
var Files statefile.Files

// Restore modes (`agentctl set restore …`).
const (
	RestoreAsk  = "ask"  // mark agents lost with tmux; `agentctl restore` brings them back
	RestoreAuto = "auto" // bring them back as soon as the loss is noticed
)

// autoRestoreSettle is how long an auto-restore waits before it starts.
const autoRestoreSettle = agentsvc.AutoRestoreSettle

// RestoreResult is what happened to one lost agent.
type RestoreResult = agentsvc.RestoreResult

// lifecycle runs the rules of the agents' lives (services/agent) on this
// daemon's store and locks, with tmux and the login shell under them.
func (d *Daemon) lifecycle() *agentsvc.Lifecycle {
	d.lifeOnce.Do(func() {
		d.life = &agentsvc.Lifecycle{
			Store:       d.Store,
			Locks:       &d.agents,
			Server:      tmuxServer{},
			Commands:    commands{d},
			Accounts:    claudeAccounts{},
			State:       d.state,
			Agentctl:    d.Agentctl,
			Now:         time.Now,
			AutoRestore: func() bool { return CurrentRestore() == RestoreAuto },
			Watched:     externalErr,
			Audit: func(res model.RestartResult) {
				if d.Audit != nil {
					d.Audit(res)
				}
			},
		}
	})
	return d.life
}

// Restart schedules one agent's restart and answers at once: restarting,
// skipped, or failed when it has no session to resume.
func (d *Daemon) Restart(id string, force, dry bool) model.RestartResult {
	return d.lifecycle().Restart(id, force, dry)
}

// RestartIdle restarts every idle agent the deck can restart, one at a time.
func (d *Daemon) RestartIdle(dry bool) []model.RestartResult { return d.lifecycle().RestartIdle(dry) }

// RestartStatus is an agent's latest restart.
func (d *Daemon) RestartStatus(id string) model.RestartResult {
	return d.lifecycle().RestartStatus(id)
}

// Restore brings back the agents lost with the tmux server: the ones named,
// or every lost agent.
func (d *Daemon) Restore(ids ...string) []RestoreResult { return d.lifecycle().Restore(ids...) }

// RestoreJSON is Restore for the HTTP APIs.
func (d *Daemon) RestoreJSON(ids []string) any { return d.lifecycle().RestoreJSON(ids) }

// AutoRestores brings back the agents lost with the tmux server each time
// that happens (restore "auto"), until ctx ends.
func (d *Daemon) AutoRestores(ctx context.Context) { d.lifecycle().AutoRestores(ctx) }

// tmuxServer is the deck's tmux server as the launcher port.
type tmuxServer struct{}

func (tmuxServer) Start(name, dir string, env, argv []string) error {
	return tmux.NewSession(name, dir, env, argv)
}
func (tmuxServer) Has(name string) bool    { return tmux.Sessions()[name] }
func (tmuxServer) PanePID(name string) int { return tmux.PanePID(name) }
func (tmuxServer) Send(name, literal string, keys ...string) error {
	return tmux.SendKeys(name, literal, keys...)
}
func (tmuxServer) Kill(name string) error    { return tmux.Kill(name) }
func (tmuxServer) Alive(pid int) bool        { return proc.Alive(pid) }
func (tmuxServer) Sessions() map[string]bool { return tmux.Sessions() }
func (tmuxServer) Running() bool             { return tmux.ServerRunning() }

// commands is how the daemon starts each tool: in the login shell, Claude
// with its hooks and account.
type commands struct{ d *Daemon }

func (c commands) Claude(title string, acc launcher.Account, session []string) []string {
	return c.d.claudeArgv(title, accounts.Account(acc), session)
}
func (commands) Login(inner []string) []string { return loginArgv(inner) }
func (commands) Shell() string                 { return proc.LoginShell() }
func (commands) Env(id string) []string        { return agentEnv(id) }
func (commands) AccountOf(account, transcript string) launcher.Account {
	return launcher.Account(accountFor(account, transcript))
}
func (commands) SimTranscript(id string) string {
	return filepath.Join(paths.Data(), "sim", id+".jsonl")
}

// claudeAccounts are the Claude accounts (accounts.json) as the launcher port.
type claudeAccounts struct{}

func (claudeAccounts) Find(name string) (launcher.Account, bool) {
	a, ok := accounts.Find(name)
	return launcher.Account(a), ok
}
func (claudeAccounts) Default() launcher.Account { return launcher.Account(accounts.Default()) }
func (claudeAccounts) InUse() bool               { return accounts.InUse() }
func (claudeAccounts) Same(a, b launcher.Account) bool {
	return accounts.Account(a).Path() == accounts.Account(b).Path()
}
func (claudeAccounts) CopySession(transcript string, from, to launcher.Account) (string, error) {
	return accounts.CopySession(transcript, accounts.Account(from), accounts.Account(to))
}
