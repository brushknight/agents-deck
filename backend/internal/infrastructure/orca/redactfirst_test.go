package orca

import (
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/redact"
)

var (
	testKey  = "sk-" + "ant-api03-" + "Zq9xW2mPLk7Rt4Vb" + "8Nc1Hd6Fg3Js5Ka0" + "Qw2Ee9Rr7Tt4Yy1U" + "u8Ii6Oo3Pp5Aa0Ss2Dd" // made up
	keyStart = "sk-" + "ant-api03-zq9x"                                                                                    // any piece of it shown
)

func cutInKey(n int) string { return strings.Repeat("x ", (n-20)/2) + testKey + " done" }

// noKey fails when s, once redacted as the store keeps it, still shows part
// of the key.
func noKey(t *testing.T, where, s string) {
	t.Helper()
	if s = redact.String(s); strings.Contains(strings.ToLower(s), keyStart) {
		t.Errorf("%s shows part of the key: %q", where, s[max(0, len(s)-60):])
	}
}

// What Orca reports is redacted before it is cut or lower cased.
func TestReportRedactedBeforeTheCut(t *testing.T) {
	e := &sessions.Entry{A: model.Agent{Tool: "codex", Status: model.Idle}}
	Report{Agent: Agent{State: "working", Prompt: cutInKey(280), ToolName: "Bash", ToolInput: cutInKey(200)}}.Apply(e)
	noKey(t, "prompt", e.A.LastPrompt)
	if e.A.Activity == nil {
		t.Fatal("no activity")
	}
	noKey(t, "activity", e.A.Activity.Detail)

	e = &sessions.Entry{A: model.Agent{Tool: "codex", Status: model.Idle}}
	Report{Agent: Agent{State: "blocked", StateStartedAt: 1, LastAssistantMessage: cutInKey(2000)}}.Apply(e)
	noKey(t, "question detail", e.A.Waiting.Detail)

	e = &sessions.Entry{A: model.Agent{Tool: "codex", Status: model.Idle}}
	Report{Agent: Agent{State: "blocked", StateStartedAt: 1, ToolName: "AskUserQuestion", ToolInput: cutInKey(200)},
		Screen: "red or blue?\n❯ 1. Red\n  2. Blue\n"}.Apply(e)
	noKey(t, "question title", e.A.Waiting.Title)
}
