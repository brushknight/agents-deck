// Package bridges is the port for the Telegram bridges as Settings
// manages them: every bridge's state, and a change to one (set a bot up,
// pair, link a chat to an agent, approve a chat, turn a bridge off). The
// adapter is internal/infrastructure/telegram (telegram.Service); the same calls answer
// agentctl telegram on the unix socket.
//
// A bot token arrives only in a change's body; neither the answer, an
// error nor the log ever carries it. Only a malformed token's bad escape
// (Go's "invalid URL escape") can show in an error, as before.
package bridges

import (
	"context"
	"io"
)

// Bridges are the Telegram bridges.
type Bridges interface {
	// List is every bridge, or only the one named, as one JSON document
	// ({"bridges": [...]}); recent adds each one's newest deliveries.
	List(bridge string, recent bool) any
	// Change runs the change body asks for ({"op": ..., "bridge": ...},
	// read here) and answers the bridge after it. A change that can't run
	// is an apperrors.Refusal, with the status and words to answer.
	Change(ctx context.Context, body io.Reader) (any, error)
}
