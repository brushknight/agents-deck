package codex

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/redact"
)

const (
	testKey  = "sk-ant-api03-Zq9xW2mPLk7Rt4Vb8Nc1Hd6Fg3Js5Ka0Qw2Ee9Rr7Tt4Yy1Uu8Ii6Oo3Pp5Aa0Ss2Dd" // made up
	keyStart = "sk-ant-api03-zq9x"                                                                // any piece of it shown
)

func cutInKey(n int) string { return strings.Repeat("x ", (n-20)/2) + testKey + " done" }

func line(t *testing.T, kind string, payload map[string]any) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"type": kind, "payload": payload})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A rollout's prompt, command and question are redacted before they are
// cut: a key cut at the limit would be too short for the redaction to know.
func TestRolloutTextRedactedBeforeTheCut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	args, _ := json.Marshal(map[string]string{"question": cutInKey(200)})
	appendLines(t, path,
		line(t, "response_item", map[string]any{"type": "message", "role": "user", "content": []map[string]string{{"type": "input_text", "text": cutInKey(model.LastPromptMax)}}}),
		line(t, "response_item", map[string]any{"type": "function_call", "name": "exec_command", "arguments": cutInKey(160)}),
	)
	e := &sessions.Entry{Transcript: path}
	tailOf(e)
	if e.A.Activity == nil || e.A.LastPrompt == "" {
		t.Fatalf("nothing read: %+v", e.A)
	}
	for where, s := range map[string]string{"prompt": e.A.LastPrompt, "command": e.A.Activity.Detail} {
		if strings.Contains(strings.ToLower(redact.String(s)), keyStart) { // as the store keeps it
			t.Errorf("%s shows part of the key: %q", where, s[max(0, len(s)-60):])
		}
	}
	appendLines(t, path, line(t, "response_item", map[string]any{"type": "function_call", "name": "request_user_input", "arguments": string(args)}))
	tailOf(e)
	if e.A.Waiting == nil || strings.Contains(strings.ToLower(redact.String(e.A.Waiting.Title)), keyStart) {
		t.Errorf("question: %+v", e.A.Waiting)
	}
}
