package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/queue"
	"github.com/brushknight/agents-deck/backend/internal/traffic"
)

func TestTrafficOf(t *testing.T) {
	for _, c := range []struct{ method, path, kind, to string }{
		{"POST", "/v1/agents/k3f9a2/prompt", "prompt", "k3f9a2"},
		{"POST", "/v1/agents/k3f9a2@s/answer", "answer", "k3f9a2@s"},
		{"POST", "/v1/agents/k3f9a2/interrupt", "interrupt", "k3f9a2"},
		{"POST", "/v1/agents/k3f9a2/queue/q1/cancel", "cancel", "k3f9a2"},
		{"POST", "/admin/v1/agents/k3f9a2/restart", "restart", "k3f9a2"},
		{"GET", "/v1/agents/k3f9a2/queue", "", ""},
		{"GET", "/admin/v1/agents/k3f9a2/restart", "", ""},
		{"POST", "/v1/agents/k3f9a2/focus", "", ""},
		{"POST", "/v1/agents/k3f9a2/move", "", ""},
		{"POST", "/v1/order", "", ""},
		{"POST", "/admin/v1/agents/restart-idle", "", ""},
		{"POST", "/v1/agents/k3f9a2/prompt/extra", "", ""},
	} {
		if kind, to := trafficOf(c.method, c.path); kind != c.kind || to != c.to {
			t.Errorf("%s %s: %q %q, want %q %q", c.method, c.path, kind, to, c.kind, c.to)
		}
	}
}

func TestSenderOf(t *testing.T) {
	for who, want := range map[string][3]string{
		"web":           {"web", "web", "ok"},
		"local":         {"local", "local", "ok"},
		"mcp:main":      {"unknown", "mcp", "ok"},
		"mcp:main/k3f9": {"k3f9", "mcp", "ok"},
		"round-28-a1b2": {"round-28-a1b2", "device", "ok"},
		"web@attic":     {"", "", ""},
	} {
		from, via, ok := senderOf(who)
		okS := ""
		if ok {
			okS = "ok"
		}
		if [3]string{from, via, okS} != want {
			t.Errorf("%s: %q %q %v, want %v", who, from, via, ok, want)
		}
	}
	if isProjectStart("POST", "/admin/v1/projects/shop/start") != true || isProjectStart("POST", "/admin/v1/projects/shop/remove") ||
		isProjectStart("GET", "/admin/v1/projects/shop/start") {
		t.Error("isProjectStart")
	}
}

// The marker is in a prompt's text; it must reach neither the day file nor
// the live event.
const marker = "MARKER-7f3a-never-stored"

func TestTrafficNeverHasText(t *testing.T) {
	s, _, tok := newMCPServer(t)
	s.Queue = queue.Open(filepath.Join(t.TempDir(), "queue.json"))
	dir := filepath.Join(t.TempDir(), "traffic")
	s.Traffic = traffic.Open(dir, nil)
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
		map[string]string{"Content-Type": "application/json", "Authorization": "Bearer " + tok["doer"], AgentHeader: "ask"})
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
		if p["from"] != "ask" || p["to"] != "busy" || p["kind"] != "prompt" || p["at"] == nil || len(p) != 4 {
			t.Fatalf("event: %s", data)
		}
		break
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if len(files) != 1 {
		t.Fatalf("day files: %v", files)
	}
	b, _ := os.ReadFile(files[0])
	if strings.Contains(string(b), marker) || !strings.Contains(string(b), `"from":"ask"`) || !strings.Contains(string(b), `"via":"mcp"`) {
		t.Fatalf("day file:\n%s", b)
	}
}

func TestTrafficCounts(t *testing.T) {
	s, _, tok := newMCPServer(t)
	s.Queue = queue.Open(filepath.Join(t.TempDir(), "queue.json"))
	s.Traffic = traffic.Open("", nil)
	unix := s.UnixHandler(nil)
	mcp := func(token, sender, tool string, args map[string]any) {
		hdr := map[string]string{"Content-Type": "application/json", "Authorization": "Bearer " + token}
		if sender != "" {
			hdr[AgentHeader] = sender
		}
		do(unix, "POST", "/local/mcp", call(tool, args), hdr)
	}
	mcp(tok["doer"], "", "interrupt", map[string]any{"agent_id": "busy"})                               // unknown sender
	mcp(tok["doer"], "ask", "answer", map[string]any{"agent_id": "ask", "prompt_id": "p1", "key": "1"}) // fails in the fake: no event
	mcp(tok["doer"], "ask", "list_agents", nil)                                                         // a read: no event
	mcp(tok["looker"], "ask", "interrupt", map[string]any{"agent_id": "busy"})                          // refused: no event
	web := map[string]string{"Cookie": sessionCookie + "=websession", "Origin": "http://127.0.0.1:7340"}
	do(s.LocalHandler(), "POST", "/v1/agents/a1/answer", `{"promptId":"p1","key":"2"}`, web)             // the dashboard
	do(s.DeviceHandler(), "POST", "/v1/agents/busy/interrupt", "", map[string]string{"Device": "panel"}) // a board
	do(unix, "POST", "/v1/agents/zz/interrupt", "", nil)                                                 // agentctl (the fake takes any id)
	do(unix, "GET", "/v1/agents/busy/queue", "", nil)                                                    // a read
	mcp(tok["chief"], "ask", "start_agent", map[string]any{"folder": t.TempDir()})                       // a start, to the new agent

	got := []string{}
	for _, e := range s.Traffic.Recent() {
		got = append(got, e.From+">"+e.To+":"+e.Kind+"/"+e.Via)
	}
	want := []string{"unknown>busy:interrupt/mcp", "web>a1:answer/web", "panel>busy:interrupt/device", "local>zz:interrupt/local", "ask>n1:start/mcp"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("events:\n got %v\nwant %v", got, want)
	}
	// The map's traffic: per pair, with the last hour's count.
	m := s.agentMap(httptest.NewRequest("GET", "/v1/map", nil), "Desk")
	if len(m.Traffic) != 5 || m.Traffic[0].Count1h != 1 {
		t.Errorf("map traffic: %+v", m.Traffic)
	}
}
