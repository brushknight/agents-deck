package model

// RestartResult is what became of one agent asked to restart (agentctl
// restart, MCP restart_agent and restart_idle_agents).
type RestartResult struct {
	ID     string `json:"id"`
	Title  string `json:"title,omitempty"`
	Result string `json:"result"`           // restarting, restarted, would restart (a dry run), skipped or failed
	Reason string `json:"reason,omitempty"` // skipped or failed: why
}

// Restart results.
const (
	RestartStarted = "restarting"
	RestartDone    = "restarted"
	RestartWould   = "would restart"
	RestartSkipped = "skipped"
	RestartFailed  = "failed"
)
