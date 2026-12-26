package mcp

import (
	"encoding/base64"
	"encoding/json"
	"unicode/utf8"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/resultdiff"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/resultfile"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/resultget"
	"github.com/brushknight/agents-deck/backend/internal/domain/results"
)

// resultTools read what an agent left, on whichever machine it runs.
var resultTools = []Tool{
	{Name: "get_result", Title: "Get an agent's results",
		Description: "What an agent left, read on the machine it runs on (any machine of the workspace): its folder's branch, last commit, " +
			"changed files, its last answer and the links in it. With diff, its changes against the last commit instead (cut at 1 MB); " +
			"with path, one file from its folder (at most 8 MB; text as text, anything else in base64). " +
			"The summary needs scope view; diff and path need act.",
		InputSchema: schema([]string{"agent_id"}, map[string]any{
			"agent_id": agentIDProp,
			"diff":     prop("boolean", "Give the agent's changes against its last commit (git diff HEAD, inside its folder)."),
			"path":     prop("string", "A file to read from the agent's folder, relative to it, e.g. docs/report.md."),
		}), Annotations: map[string]any{"readOnlyHint": true}},
}

func init() {
	mcpToolFuncs["get_result"] = toolGetResult
	mcpTools = append(mcpTools, resultTools...)
}

func toolGetResult(s *Server, who devices.Device, a mcpArgs) (string, error) {
	id, err := a.need("agent_id")
	if err != nil {
		return "", err
	}
	by := deviceCaller(who)
	var v any
	switch path := a.str("path"); {
	case path != "":
		f, err := mcpAsk[resultfile.ResultFileQuery, results.File](s, who, resultfile.ResultFileQuery{AgentID: id, Path: path, Caller: by})
		if err != nil {
			return "", err
		}
		out := map[string]any{"path": f.Path, "size": f.Size}
		if utf8.Valid(f.Data) {
			out["text"] = string(f.Data)
		} else {
			out["base64"] = base64.StdEncoding.EncodeToString(f.Data)
		}
		v = out
	case a.flag("diff"):
		d, err := mcpAsk[resultdiff.ResultDiffQuery, results.Diff](s, who, resultdiff.ResultDiffQuery{AgentID: id, Caller: by})
		if err != nil {
			return "", err
		}
		v = d
	default:
		sum, err := mcpAsk[resultget.ResultGetQuery, results.Summary](s, who, resultget.ResultGetQuery{AgentID: id, Caller: by})
		if err != nil {
			return "", err
		}
		v = sum
	}
	b, _ := json.Marshal(v)
	return string(b), nil
}
