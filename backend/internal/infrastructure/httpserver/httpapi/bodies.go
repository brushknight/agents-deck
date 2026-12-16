package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentprompt"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	queuesvc "github.com/brushknight/agents-deck/backend/internal/application/services/queue"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/accounts"
)

// The words a route answers a body it can't take with, and its limits:
// the API's handlers say them, and so do Deck Link's commands and MCP's
// tools, which read the same bodies.
const (
	BadJSON           = "bad json"
	ModeHelp          = `"mode" is now, interrupt, queue or type`
	InterruptModeHelp = `"interrupt": true goes with "mode": "interrupt" only`
	OrderBodyHelp     = "body must be {\"ids\": [...]}"
	MoveBodyHelp      = "body must be {\"slot\": 0..255}"
	AttentionBodyHelp = "body must be {\"slot\": 1..16}"
	FolderHatBodyHelp = `body must be {"folder", "shape", "color"} or {"folder", "auto": true}`
	AgentHatBodyHelp  = `body must be {"shape", "color"} or {"auto": true}`
	HandoffBodyHelp   = `body must be {"account": "<name>"}`
	RestoreBodyHelp   = `body must be {"ids": [...]} up to 16 KB, or none to restore every lost agent`
	RestoreBodyMax    = 16 << 10 // POST /v1/restore refuses a body past this
	// PromptBodyHelp is the answer to a prompt whose body doesn't read.
	PromptBodyHelp = `body must be {"text": "...", "mode": "now"|"interrupt"|"queue"|"type"}`
	// ProjectBodyHelp is the answer to a project change whose body doesn't read.
	ProjectBodyHelp = `body must be {"project": "<project id or name>"}, {"project": ""} for none, or {"project": null} for the project of its folder`
	// What POST /v1/stash and POST /v1/magic/view answer a body they can't take.
	StashBodyHelp = "body must be {\"ids\": [...]} or {\"all\": true} ({\"ids\": []} gives them back)"
	StashTooMany  = "at most 16 agents at once"
	MagicBodyHelp = "body must be {\"ids\": [...]}"
	// StashMax is how many agents a take of the magic trick may hold.
	StashMax = 16
	// MaxPositionsBytes caps a PUT /v1/map/positions body.
	MaxPositionsBytes = 256 << 10
	// MaxPromptBytes is the longest prompt POST /v1/agents/{id}/prompt takes.
	MaxPromptBytes = prompt.MaxBytes
)

// CleanPrompt checks a prompt's text before it is typed into a terminal
// (prompt.NewText).
func CleanPrompt(text string) (string, error) {
	t, err := prompt.NewText(text)
	return string(t), err
}

// PromptAnswer is how POST /v1/agents/{id}/prompt answers a prompt that went
// in, and the detail of its audit line: queue mode says whether it was typed
// in now or kept, and where; the other modes answer 204 with no detail.
func PromptAnswer(c agentprompt.AgentPromptCommand, sent queuesvc.Sent) (status int, note string) {
	switch {
	case c.Mode != prompt.Queue:
		return http.StatusNoContent, ""
	case sent.Now:
		return http.StatusOK, "sent now"
	}
	where := "back"
	if sent.Front {
		where = "front"
	}
	return http.StatusAccepted, "queued " + sent.ID + " at the " + where
}

// ReadRank reads a rank change's body, {"rank": n}.
func ReadRank(body io.Reader) (int, error) {
	var b struct {
		Rank *int `json:"rank"`
	}
	if err := json.NewDecoder(io.LimitReader(body, 1024)).Decode(&b); err != nil || b.Rank == nil {
		return 0, errors.New(`body must be {"rank": <0 to 100>}`)
	}
	if err := CheckRank(*b.Rank); err != nil {
		return 0, err
	}
	return *b.Rank, nil
}

// CheckRank: a rank is 0 to 100.
func CheckRank(n int) error {
	if n < store.MinRank || n > store.MaxRank {
		return fmt.Errorf("a rank is %d to %d", store.MinRank, store.MaxRank)
	}
	return nil
}

// QueuedPrompt is one row of GET /v1/agents/{id}/queue.
type QueuedPrompt struct {
	ID       string    `json:"id"`
	Text     string    `json:"text"`
	By       string    `json:"by"`
	QueuedAt time.Time `json:"queuedAt"`
}

// QueueBody is GET /v1/agents/{id}/queue's answer: the prompts queued for
// the agent, next first.
func QueueBody(l []queuesvc.Queued) any {
	out := make([]QueuedPrompt, 0, len(l))
	for _, it := range l {
		out = append(out, QueuedPrompt{ID: it.ID, Text: it.Text, By: it.By, QueuedAt: it.QueuedAt})
	}
	return map[string]any{"queue": out}
}

// HatsBody is GET /v1/hats's answer.
func HatsBody(l agentsvc.HatList) any {
	return map[string]any{"shapes": l.Shapes, "colors": l.Colors, "overrides": l.Overrides}
}

// HatBody picks a hat ({"shape", "color"}; "color" optional) or goes back to
// the automatic one ({"auto": true}).
type HatBody struct {
	Folder string `json:"folder"`
	Shape  string `json:"shape"`
	Color  string `json:"color"`
	Auto   bool   `json:"auto"`
}

// AccountInfo is one row of GET /v1/accounts.
type AccountInfo struct {
	Name    string `json:"name"`
	Color   string `json:"color"`
	Default bool   `json:"default"` // new agents start in it
}

// AccountList is the configured Claude accounts; empty while there is only
// one (nothing to choose between).
func AccountList() []AccountInfo {
	out := []AccountInfo{}
	if !accounts.InUse() {
		return out
	}
	def := accounts.Default().Name
	for _, a := range accounts.List() {
		out = append(out, AccountInfo{Name: a.Name, Color: a.Color, Default: a.Name == def})
	}
	return out
}
