package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/notifier"
	"github.com/brushknight/agents-deck/backend/internal/application/queue"
	"github.com/brushknight/agents-deck/backend/internal/domain/traffic"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/mcp"
)

func TestTrafficTo(t *testing.T) {
	for _, c := range []struct{ method, path, to string }{
		{"POST", "/v1/agents/k3f9a2/prompt", "k3f9a2"},
		{"POST", "/v1/agents/k3f9a2@s/answer", "k3f9a2@s"},
		{"POST", "/v1/agents/k3f9a2/interrupt", "k3f9a2"},
		{"POST", "/v1/agents/k3f9a2/queue/q1/cancel", "k3f9a2"},
		{"POST", "/admin/v1/agents/k3f9a2/restart", "k3f9a2"},
		{"GET", "/v1/agents/k3f9a2/queue", ""},
		{"GET", "/admin/v1/agents/k3f9a2/restart", ""},
		{"POST", "/v1/agents/k3f9a2/focus", ""},
		{"POST", "/v1/agents/k3f9a2/move", ""},
		{"POST", "/v1/order", ""},
		{"POST", "/admin/v1/agents/restart-idle", ""},
		{"POST", "/v1/agents/k3f9a2/prompt/extra", ""},
	} {
		if to := trafficTo(c.method, c.path); to != c.to {
			t.Errorf("%s %s: %q, want %q", c.method, c.path, to, c.to)
		}
	}
}

func TestSenderOf(t *testing.T) {
	for who, want := range map[string]string{
		"web":           "web",
		"local":         "local",
		"mcp:main":      "unknown",
		"mcp:main/k3f9": "k3f9",
		"round-28-a1b2": "round-28-a1b2",
		"web@attic":     "-",
	} {
		from, ok := senderOf(who)
		if !ok {
			from = "-"
		}
		if from != want {
			t.Errorf("%s: %q, want %q", who, from, want)
		}
	}
}

// The marker is in a prompt's text; it must reach neither the live event nor
// what the log keeps.
const marker = "MARKER-7f3a-never-stored"

func TestTrafficNeverHasText(t *testing.T) {
	s, _, tok := newMCPServer(t)
	s.Queue = queue.Open(filepath.Join(t.TempDir(), "queue.json"), filestore.JSON{})
	s.Traffic = traffic.New(time.Now)
	ts := httptest.NewServer(s.UnixHandler(nil))
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+"/v1/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	next := func() (event, data string) {
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				return event, strings.TrimPrefix(line, "data: ")
			}
		}
		t.Fatalf("stream ended: %v", sc.Err())
		return
	}
	next() // the first state

	// An agent the deck started sends a prompt with the marker over agentctl mcp.
	w := do(s.UnixHandler(nil), "POST", "/local/mcp", call("send_prompt", map[string]any{"agent_id": "busy", "text": "please " + marker, "mode": "queue"}),
		map[string]string{"Content-Type": "application/json", "Authorization": "Bearer " + tok["doer"], mcp.AgentHeader: "ask"})
	if w.Code != 200 {
		t.Fatalf("send_prompt: %d %s", w.Code, w.Body)
	}
	for {
		e, data := next()
		if e != "traffic" {
			continue
		}
		if strings.Contains(data, marker) {
			t.Fatalf("the event has the text: %s", data)
		}
		var p map[string]any
		_ = json.Unmarshal([]byte(data), &p)
		if p["from"] != "ask" || p["to"] != "busy" || p["at"] == nil || len(p) != 3 {
			t.Fatalf("event: %s", data)
		}
		break
	}
	kept, _ := json.Marshal(s.Traffic.Pairs())
	if strings.Contains(string(kept), marker) || !strings.Contains(string(kept), `"from":"ask"`) {
		t.Fatalf("kept:\n%s", kept)
	}
}

func TestTrafficCounts(t *testing.T) {
	s, _, tok := newMCPServer(t)
	s.Queue = queue.Open(filepath.Join(t.TempDir(), "queue.json"), filestore.JSON{})
	s.Traffic = traffic.New(time.Now)
	events, stop := notifier.Subscribe(s.Notifier(), notifier.Traffic)
	defer stop()
	unix := s.UnixHandler(nil)
	mcp := func(token, sender, tool string, args map[string]any) {
		hdr := map[string]string{"Content-Type": "application/json", "Authorization": "Bearer " + token}
		if sender != "" {
			hdr[mcp.AgentHeader] = sender
		}
		do(unix, "POST", "/local/mcp", call(tool, args), hdr)
	}
	mcp(tok["doer"], "", "interrupt", map[string]any{"agent_id": "busy"})                               // unknown sender
	mcp(tok["doer"], "ask", "answer", map[string]any{"agent_id": "ask", "prompt_id": "p1", "key": "1"}) // fails in the fake: no event
	mcp(tok["doer"], "ask", "list_agents", nil)                                                         // a read: no event
	mcp(tok["looker"], "ask", "interrupt", map[string]any{"agent_id": "busy"})                          // refused: no event
	web := map[string]string{"Cookie": httpserver.SessionCookie + "=websession", "Origin": "http://127.0.0.1:7340"}
	do(s.LocalHandler(), "POST", "/v1/agents/a1/answer", `{"promptId":"p1","key":"2"}`, web)             // the dashboard
	do(s.DeviceHandler(), "POST", "/v1/agents/busy/interrupt", "", map[string]string{"Device": "panel"}) // a board
	do(unix, "POST", "/v1/agents/zz/interrupt", "", nil)                                                 // agentctl (the fake takes any id)
	do(unix, "GET", "/v1/agents/busy/queue", "", nil)                                                    // a read
	mcp(tok["chief"], "ask", "start_agent", map[string]any{"folder": t.TempDir()})                       // a start, to the new agent

	got := []string{}
	for len(events) > 0 {
		e := <-events
		got = append(got, e.From+">"+e.To)
	}
	want := []string{"unknown>busy", "web>a1", "panel>busy", "local>zz", "ask>n1"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("events:\n got %v\nwant %v", got, want)
	}
	// Per pair, with the last hour's count (what the agent map draws).
	if pairs := s.Traffic.Pairs(); len(pairs) != 5 || pairs[0].Count1h != 1 {
		t.Errorf("traffic pairs: %+v", pairs)
	}
}
