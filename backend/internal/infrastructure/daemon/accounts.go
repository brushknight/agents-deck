package daemon

import (
	"fmt"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/launcher"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/accounts"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
)

// accountOf is the Claude account an agent runs in: the one the deck started
// it in, else the folder its transcript is in, else Claude Code's default
// folder (where every agent ran before accounts).
func accountOf(e sessions.Entry) accounts.Account { return accountFor(e.Account, e.Transcript) }

// accountFor is accountOf for an agent started in account (by name) whose
// transcript is at transcript.
func accountFor(account, transcript string) accounts.Account {
	if a, ok := accounts.Find(account); ok {
		return a
	}
	if a, ok := accounts.ForTranscript(transcript); ok {
		return a
	}
	return homeAccount()
}

func homeAccount() accounts.Account {
	for _, a := range accounts.List() {
		if a.IsHome() {
			return a
		}
	}
	return accounts.Account{Dir: accounts.Home()}
}

// projectsDirs is every account's transcript folder, first's first.
func projectsDirs(first accounts.Account) []string {
	out := []string{first.ProjectsDir()}
	for _, a := range accounts.List() {
		if a.Path() != first.Path() {
			out = append(out, a.ProjectsDir())
		}
	}
	return out
}

// accountForSession finds the account holding a session's transcript
// (sessions picked from history or from disk); the default account when no
// account has it.
func accountForSession(sessionID, cwd string) accounts.Account {
	for _, a := range accounts.List() {
		if _, ok := claude.FindTranscript([]string{a.ProjectsDir()}, cwd, sessionID); ok {
			return a
		}
	}
	return accounts.Default()
}

// accountsKey changes whenever the account setup does, so the deck can
// redraw the agents' account dots.
func accountsKey() string {
	return fmt.Sprint(accounts.InUse(), accounts.List(), accounts.Default().Name)
}

// Handoff continues a Claude session in another account, for when one runs
// out of usage. It returns the agent now running the conversation.
func (d *Daemon) Handoff(id, name string) (string, error) { return d.lifecycle().Handoff(id, name) }

// startResumed puts a Claude session on the board as a new agent, resumed in
// account acc (transcript: where its transcript is in that account).
func (d *Daemon) startResumed(sessionID, cwd, title, aiTitle, lastPrompt string, acc accounts.Account, transcript string) (string, error) {
	return d.lifecycle().StartResumed(sessionID, cwd, title, aiTitle, lastPrompt, launcher.Account(acc), transcript)
}
