package store

import "github.com/brushknight/agents-deck/backend/internal/model"

// NoSession: a restart resumes the agent's conversation; without one it
// fails before touching the agent, and never starts a new one.
const NoSession = "no session to resume"

// RestartRefusal says why an agent can't be restarted on the same
// conversation ("" when it can). A restart reloads the agent's connectors and
// tools; only agents the deck started, with a conversation it can resume,
// qualify, and by default only idle ones. force lets a working agent or one
// waiting on a question be restarted too. needSession: the agent must have a
// conversation to resume (false in the demo, whose agents are simulated).
func RestartRefusal(e Entry, force, needSession bool) string {
	switch {
	case e.External || e.A.External:
		return "not started by the deck (a watched session)"
	case e.A.Tool == "shell":
		return "a shell has no conversation to resume"
	case e.A.Tool == "codex":
		return "the deck can't resume Codex yet"
	case e.A.Tool != "claude":
		return "only Claude agents can be restarted"
	case needSession && e.Sim:
		return "a simulated agent"
	case needSession && e.SessionID == "":
		return NoSession
	}
	if e.A.Status == model.Exited || e.A.Lost {
		return "ended: agentctl resume brings it back"
	}
	if force {
		return ""
	}
	switch e.A.Status {
	case model.Running:
		return "busy: working (--force restarts it anyway)"
	case model.Waiting:
		return "busy: waiting on a question (--force restarts it anyway)"
	case model.Starting:
		return "busy: starting"
	}
	return ""
}
