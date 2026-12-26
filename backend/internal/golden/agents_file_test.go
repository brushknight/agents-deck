package golden

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"

	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// agents.json as the deck writes it: every agent the fixture has, plus the
// bookkeeping a record keeps (transcript, tmux session, a simulated agent, a
// name set by hand, the prompt counter, an open question form, the time
// worked today), read back and saved again. The file's order of agents
// isn't kept (it follows a map), so each agent is one line, by id, in the
// file's own key order; the file itself is laid out with a one-space indent.
func TestAgentsFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AGENTSTERM_HOME", dir)
	agents := fixture()
	for _, e := range agents {
		switch e.A.ID {
		case idle:
			e.Transcript, e.TmuxName, e.PromptN = "/work/.claude/projects/-work-shop-checkout/0b7c1a52.jsonl", "a-"+idle, 3
			e.WorkDay, e.Worked = "2026-01-12", 95*time.Minute
		case asking:
			e.TmuxName, e.TitleSet, e.PromptN = "a-"+asking, true, 1
			e.Form = &agent.Form{PromptID: "p1", Step: 1, Picked: [][]int{{0}, nil}, Answered: []bool{true, false}, Screen: true, Next: "3",
				Questions: []agent.FormQuestion{
					{Question: "Which color?", Header: "Color", Options: []agent.FormOption{{Label: "red"}, {Label: "blue", Description: "the sky"}}},
					{Question: "Toppings?", Multi: true, Options: []agent.FormOption{{Label: "cheese"}, {Label: "olives"}}},
				}}
		case codex:
			e.Sim = true
		}
	}
	// Fields the deck works out are never kept, even when set.
	agents[0].A.Stuck, agents[0].A.Rank = true, 99
	agents[0].A.Hat = &model.Hat{Shape: "cap", Color: "teal"}
	b, err := json.Marshal(agents)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "agents.json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	st := store.New(filestore.AgentFile{Path: path}, "golden-mac", "0.0.0-golden")
	st.Load()
	st.Flush()
	st.Close()
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var flat, laid bytes.Buffer
	if err := json.Compact(&flat, saved); err != nil {
		t.Fatalf("agents.json: %v\n%s", err, saved)
	}
	if err := json.Indent(&laid, flat.Bytes(), "", " "); err != nil || !bytes.Equal(laid.Bytes(), saved) {
		t.Errorf("agents.json isn't laid out with a one-space indent:\n%s", saved)
	}
	var list []json.RawMessage
	if err := json.Unmarshal(saved, &list); err != nil {
		t.Fatalf("agents.json: %v\n%s", err, saved)
	}
	type line struct {
		id  string
		raw []byte
	}
	var lines []line
	for _, raw := range list {
		var e struct {
			A struct{ ID string } `json:"agent"`
		}
		if err := json.Unmarshal(raw, &e); err != nil {
			t.Fatal(err)
		}
		var c bytes.Buffer
		if err := json.Compact(&c, raw); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, line{e.A.ID, c.Bytes()})
	}
	sort.Slice(lines, func(i, j int) bool { return lines[i].id < lines[j].id })
	var out bytes.Buffer
	for _, l := range lines {
		out.Write(l.raw)
		out.WriteByte('\n')
	}
	check(t, "agents.json", out.Bytes())
}
