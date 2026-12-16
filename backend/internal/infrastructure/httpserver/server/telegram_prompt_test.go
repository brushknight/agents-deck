package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentprompt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/queue"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/chat"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
	"github.com/brushknight/agents-deck/backend/internal/domain/traffic"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// telegramDeck is a deck with an agent in each state a chat's prompt can
// meet: idle (a1), working (busy), asking (ask), in another terminal (ext),
// exited with a prompt left (done) and with a full queue (full).
func telegramDeck(t *testing.T) (*Server, *turnCtl) {
	t.Helper()
	s, ctl, _ := newQueueServer(t, filepath.Join(t.TempDir(), "q.json"))
	s.Traffic = traffic.New(time.Now)
	s.Store.Add(&sessions.Entry{A: model.Agent{ID: "done", Title: "done", Status: model.Exited, Tool: "claude"}})
	if _, _, err := s.Queue.Add("done", "left over", "web", false); err != nil { // so nothing tries to type into it
		t.Fatal(err)
	}
	s.Store.Add(&sessions.Entry{A: model.Agent{ID: "full", Title: "full", Status: model.Running, Tool: "claude"}})
	for i := range queue.MaxPerAgent {
		if _, _, err := s.Queue.Add("full", fmt.Sprintf("waiting %d", i), "web", false); err != nil {
			t.Fatal(err)
		}
	}
	return s, ctl
}

// beforeG01 is how a Telegram prompt went in before it went through the
// bus: replayed through the API as the device "telegram" (act, asDevice), a JSON body in queue mode,
// and the answer read back from JSON.
func beforeG01(s *Server, agent, text string) (status int, sent string, errText string) {
	body, _ := json.Marshal(map[string]string{"text": text, "mode": "queue"})
	code, out := asDevice(s, devices.Device{Name: "telegram", Scope: access.Act}, http.MethodPost, "/v1/agents/"+url.PathEscape(agent)+"/prompt", body)
	var r struct {
		Status   string `json:"status"`
		Position int    `json:"position"`
		ID       string `json:"id"`
		Error    string `json:"error"`
	}
	_ = json.Unmarshal(out, &r)
	if code >= 300 {
		return code, "", r.Error
	}
	return code, fmt.Sprintf("queued=%v position=%d id=%v", r.Status == "queued", r.Position, r.ID != ""), ""
}

// viaBus is the same prompt as the Telegram bridge sends it now.
func viaBus(s *Server, agent, text string) (status int, sent string, errText string) {
	r, code, err := s.Prompt(context.Background(), agentprompt.AgentPromptCommand{AgentID: agent, Text: text, Mode: prompt.Queue, Caller: chat.Caller()})
	if err != nil {
		return code, "", err.Error()
	}
	return code, fmt.Sprintf("queued=%v position=%d id=%v", r.Queued, r.Position, r.ID != ""), ""
}

var queueIDs = regexp.MustCompile(`q[0-9a-z]{6}`)

// record is everything a deck kept of the prompts: the audit log without
// its times and queue ids, the traffic, what was typed and what waits.
func record(t *testing.T, s *Server, ctl *turnCtl) string {
	t.Helper()
	var b strings.Builder
	for _, e := range auditLines(t, s) {
		e.Time = time.Time{}
		line, _ := json.Marshal(e)
		b.WriteString(queueIDs.ReplaceAllString(string(line), "q?") + "\n")
	}
	for _, p := range s.Traffic.Pairs() {
		fmt.Fprintf(&b, "traffic %s -> %s x%d\n", p.From, p.To, p.Count1h)
	}
	for _, p := range sentTexts(ctl) {
		fmt.Fprintf(&b, "typed %s\n", p)
	}
	for _, id := range []string{"a1", "busy", "ask", "ext", "done", "full"} {
		for _, it := range s.Queue.List(id) {
			fmt.Fprintf(&b, "waits %s %q by %s\n", id, it.Text, it.By)
		}
	}
	return b.String()
}

// A Telegram prompt through the bus answers, audits, records traffic,
// types and queues exactly as it did replayed through the API, for every agent
// state and for text the deck refuses.
func TestTelegramPromptAsBefore(t *testing.T) {
	type send func(s *Server, agent, text string) (int, string, string)
	steps := []struct{ agent, text string }{
		{"a1", "fix the failing test\r\nplease  \n"}, // idle: typed in now (200)
		{"a1", "and then this"},                      // its turn started: queued (202)
		{"busy", "when you're done"},                 // working: queued
		{"ask", "after the question"},                // asking: queued
		{"ext", "into another terminal"},             // nothing can type into it (422)
		{"done", "too late"},                         // exited (409)
		{"full", "one more"},                         // the queue is full (409)
		{"nobody", "anyone there?"},                  // no such agent (404)
		{"a1", "   "},                                // empty (400)
		{"a1", "press \x1b[A"},                       // control characters (400)
		{"a1", strings.Repeat("a", 4001)},            // too long (400)
	}
	run := func(f send) (answers []string, rec string) {
		s, ctl := telegramDeck(t)
		for _, st := range steps {
			code, sent, errText := f(s, st.agent, st.text)
			answers = append(answers, fmt.Sprintf("%s: %d %s %s", st.agent, code, sent, errText))
		}
		return answers, record(t, s, ctl)
	}
	beforeAnswers, beforeRec := run(beforeG01)
	nowAnswers, nowRec := run(viaBus)
	t.Logf("answers:\n%s\n%s", strings.Join(nowAnswers, "\n"), nowRec)
	if strings.Join(beforeAnswers, "\n") != strings.Join(nowAnswers, "\n") {
		t.Errorf("answers differ:\nbefore:\n%s\nnow:\n%s", strings.Join(beforeAnswers, "\n"), strings.Join(nowAnswers, "\n"))
	}
	if beforeRec != nowRec {
		t.Errorf("what the deck kept differs:\nbefore:\n%s\nnow:\n%s", beforeRec, nowRec)
	}
	for _, want := range []string{`"device":"telegram","action":"POST /v1/agents/a1/prompt","status":200,"detail":"sent now"`,
		`"device":"telegram","action":"POST /v1/agents/busy/prompt","status":202,"detail":"queued q? at the back"`,
		`"device":"telegram","action":"POST /v1/agents/nobody/prompt","status":404}`,
		`"device":"telegram","action":"POST /v1/agents/done/prompt","status":409}`,
		`"device":"telegram","action":"POST /v1/agents/ext/prompt","status":422}`,
		"traffic telegram -> a1 x2", `waits busy "when you're done" by telegram`} {
		if !strings.Contains(nowRec, want) {
			t.Errorf("missing %s in\n%s", want, nowRec)
		}
	}
}

// A Telegram prompt waits for an agent another action holds no longer than
// a board's command does, then is refused as busy (409), audited once, and
// neither typed nor queued.
func TestTelegramPromptGivesUpOnAHeldAgent(t *testing.T) {
	s, _ := newTestServer()
	ctl := &promptingCtl{}
	s.Ctl = ctl
	s.Queue = queue.Open(filepath.Join(t.TempDir(), "q.json"), filestore.JSON{})
	defer func(d time.Duration) { dispatchWait = d }(dispatchWait)
	dispatchWait = 50 * time.Millisecond
	release := ctl.locks.Lock("a1")
	defer release()
	_, code, err := s.Prompt(context.Background(), agentprompt.AgentPromptCommand{AgentID: "a1", Text: "go", Mode: prompt.Queue, Caller: chat.Caller()})
	if code != http.StatusConflict || err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("%d %v", code, err)
	}
	if len(ctl.got()) != 0 || s.Queue.Count("a1") != 0 {
		t.Errorf("typed %q, waiting %d", ctl.got(), s.Queue.Count("a1"))
	}
	b, _ := os.ReadFile(s.Audit.Path)
	if n := strings.Count(string(b), "\n"); n != 1 || !strings.Contains(string(b), `"device":"telegram","action":"POST /v1/agents/a1/prompt","status":409}`) {
		t.Errorf("audit: %s", b)
	}
}

// A caller without act is refused before anything runs, and the refusal is
// audited once in the words every refusal has.
func TestPromptRefusalAuditedOnce(t *testing.T) {
	s, ctl := telegramDeck(t)
	viewer := chat.Caller()
	viewer.Scope = access.View
	_, code, err := s.Prompt(context.Background(), agentprompt.AgentPromptCommand{AgentID: "a1", Text: "go", Mode: prompt.Queue, Caller: viewer})
	if code != http.StatusForbidden || err == nil {
		t.Fatalf("%d %v", code, err)
	}
	if got := auditLines(t, s); len(got) != 1 || got[0].Status != http.StatusForbidden || got[0].Detail != "refused: view, needs act" || got[0].Device != "telegram" {
		t.Errorf("audit: %+v", got)
	}
	if len(sentTexts(ctl)) != 0 || s.Queue.Count("a1") != 0 || len(s.Traffic.Pairs()) != 0 {
		t.Errorf("typed %v, waiting %d, traffic %v", sentTexts(ctl), s.Queue.Count("a1"), s.Traffic.Pairs())
	}
}

// A chat's prompt marks the device "telegram" seen, as the in-process API
// path always did: a device saved under that name before the name was kept
// shows as seen when Telegram sends, as before, and nothing else does.
func TestTelegramPromptMarksSeen(t *testing.T) {
	s, _ := telegramDeck(t)
	path := filepath.Join(t.TempDir(), "devices.json")
	old := &devices.Registry{Path: path, Files: filestore.JSON{}}
	for _, n := range []string{"legacy-x", "desk-panel"} {
		if err := old.AddNetwork(n, access.Act, "0"+n[:1], "ab"); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(string(data), `"legacy-x"`, `"telegram"`)), 0o600); err != nil {
		t.Fatal(err)
	}
	s.Devices = &devices.Registry{Path: path, Files: filestore.JSON{}}
	if d, ok := s.Devices.Get("telegram"); !ok || !d.LastSeen.IsZero() {
		t.Fatalf("before: %+v %v", d, ok)
	}
	if _, code, err := s.Prompt(context.Background(), agentprompt.AgentPromptCommand{AgentID: "a1", Text: "go", Mode: prompt.Queue, Caller: chat.Caller()}); err != nil {
		t.Fatal(code, err)
	}
	if d, _ := s.Devices.Get("telegram"); d.LastSeen.IsZero() {
		t.Error("the device telegram wasn't marked seen")
	}
	if d, _ := s.Devices.Get("desk-panel"); !d.LastSeen.IsZero() {
		t.Error("another device was marked seen")
	}
}
