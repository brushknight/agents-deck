package machine

import (
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// ShapedPath says whether every id in a call's route path is one the deck
// makes (an agent id, with its machine's tag for another machine's agent;
// a queue or session id as one part), so the path reads as the route it
// stands for. An id a caller sent with a "/", "?", "#", "%" or ".." in it
// doesn't. MCP's tools and Deck Link's commands build such paths.
func ShapedPath(path string) bool {
	if rest, ok := strings.CutPrefix(path, "/v1/agents/"); ok {
		id, call, _ := strings.Cut(rest, "/")
		return model.ValidID(id) && AgentCall(call)
	}
	if rest, ok := strings.CutPrefix(path, "/v1/links/"); ok {
		a, b, _ := strings.Cut(rest, "/")
		return model.ValidID(a) && model.ValidID(b)
	}
	if rest, ok := strings.CutPrefix(path, "/v1/live/"); ok {
		sid, ok := strings.CutSuffix(rest, "/add")
		return ok && ValidPart(sid)
	}
	return true
}
