package server

// Multi-node seen from outside: what `agentctl machines`, the screens and a
// caller get over HTTP, with two in-process machines. These pin today's
// behaviour before node moves behind the bus (plan N01, N02), so they speak
// only to the routes, never to the node package's insides.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	machinerule "github.com/brushknight/agents-deck/backend/internal/domain/machine"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

// getJSON asks h and decodes the answer into out; it returns the status.
func getJSON(t *testing.T, h http.Handler, path string, out any) int {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	if out != nil && w.Code < 300 {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatalf("GET %s: %v: %s", path, err, w.Body)
		}
	}
	return w.Code
}

type machinesList struct {
	Name     string `json:"name"`
	Machines []struct {
		Name      string    `json:"name"`
		Reachable bool      `json:"reachable"`
		AwaySince time.Time `json:"awaySince"`
		Version   string    `json:"version"`
		Waiting   int       `json:"waiting"`
		Address   string    `json:"address"`
		Joined    time.Time `json:"joined"`
		LastSeen  time.Time `json:"lastSeen"`
		Scope     string    `json:"scope"`
	} `json:"machines"`
}

// The machine list: GET /local/machines (agentctl machines) and GET
// /v1/machines (the screens, Deck Link's list_machines) while the other
// machine is up, then while it is out of reach with a call waiting for it.
func TestMachinesListedOverHTTP(t *testing.T) {
	fast(t)
	a, b, ra, rb, _ := pair(t)
	runNode(t, a)
	runNode(t, b)
	waitFor(t, "both online", 2*time.Second, func() bool { return reachable(a, "attic") && reachable(b, "studio") })
	h := a.s.UnixHandler(nil)

	var local machinesList
	if code := getJSON(t, h, "/local/machines", &local); code != http.StatusOK {
		t.Fatalf("GET /local/machines: %d", code)
	}
	if local.Name != "studio" || len(local.Machines) != 1 {
		t.Fatalf("GET /local/machines: %+v", local)
	}
	m := local.Machines[0]
	if m.Name != "attic" || !m.Reachable || m.Version != "0.6.0" || m.Waiting != 0 || m.Address != rb.addr ||
		m.Scope != string(devices.NodeJoinScope) || m.Joined.IsZero() || !m.AwaySince.IsZero() {
		t.Fatalf("attic on studio: %+v", m)
	}
	waitFor(t, "attic seen on studio", 2*time.Second, func() bool {
		var l machinesList
		getJSON(t, h, "/local/machines", &l)
		return len(l.Machines) == 1 && !l.Machines[0].LastSeen.IsZero()
	})

	var screens machinesList
	if code := getJSON(t, h, "/v1/machines", &screens); code != http.StatusOK {
		t.Fatalf("GET /v1/machines: %d", code)
	}
	if len(screens.Machines) != 1 || screens.Machines[0].Name != "attic" || !screens.Machines[0].Reachable {
		t.Fatalf("GET /v1/machines: %+v", screens)
	}

	// Apart: out of reach since a time, and a call for it waits.
	ra.down()
	rb.down()
	waitFor(t, "attic out of reach", node.AwayAfter+awaySlack, func() bool { return !reachable(a, "attic") })
	if w := post(t, h, "/v1/agents/k3f9a2@a/move", `{"slot":3}`); w.Code != http.StatusAccepted {
		t.Fatalf("move while apart: %d %s", w.Code, w.Body)
	}
	for _, path := range []string{"/local/machines", "/v1/machines"} {
		var l machinesList
		getJSON(t, h, path, &l)
		if len(l.Machines) != 1 || l.Machines[0].Reachable || l.Machines[0].AwaySince.IsZero() || l.Machines[0].Waiting != 1 {
			t.Fatalf("%s while apart: %+v", path, l)
		}
	}
	var outbox struct {
		Outbox []struct {
			Machine string          `json:"machine"`
			Waiting []machines.Call `json:"waiting"`
		} `json:"outbox"`
	}
	if code := getJSON(t, h, "/local/outbox", &outbox); code != http.StatusOK || len(outbox.Outbox) != 1 {
		t.Fatalf("GET /local/outbox: %d %+v", code, outbox)
	}
	if o := outbox.Outbox[0]; o.Machine != "attic" || len(o.Waiting) != 1 || o.Waiting[0].Method != "POST" ||
		o.Waiting[0].Path != "/v1/agents/k3f9a2/move" || o.Waiting[0].By != "local@studio" || o.Waiting[0].Key == "" {
		t.Fatalf("waiting for attic: %+v", o)
	}
}

// One machine alone answers an empty list; a deck with no workspace says so.
func TestMachinesListedAlone(t *testing.T) {
	d := newDeck(t, "studio")
	var l machinesList
	if code := getJSON(t, d.s.UnixHandler(nil), "/local/machines", &l); code != http.StatusOK || l.Name != "studio" || len(l.Machines) != 0 {
		t.Fatalf("alone: %d %+v", code, l)
	}
	d.s.Node = nil
	if code := getJSON(t, d.s.UnixHandler(nil), "/local/machines", nil); code != http.StatusNotImplemented {
		t.Fatalf("no workspace: %d", code)
	}
	var screens machinesList
	if code := getJSON(t, d.s.UnixHandler(nil), "/v1/machines", &screens); code != http.StatusOK || screens.Machines == nil || len(screens.Machines) != 0 {
		t.Fatalf("GET /v1/machines with no workspace: %d %+v", code, screens)
	}
}

// stateAgent is deck d's agent id in GET /v1/state, as JSON.
func stateAgent(t *testing.T, d *deck, id string) (map[string]any, bool) {
	t.Helper()
	var st struct {
		Agents []map[string]any `json:"agents"`
	}
	if code := getJSON(t, d.s.UnixHandler(nil), "/v1/state", &st); code != http.StatusOK {
		t.Fatalf("GET /v1/state: %d", code)
	}
	for _, a := range st.Agents {
		if a["id"] == id {
			return a, true
		}
	}
	return nil, false
}

// Another machine's agents in the snapshot every screen reads: <id>@<tag>,
// with machine, machineTag and reachable, grey while their machine is out of
// reach, and gone when it leaves.
func TestRemoteAgentsInTheState(t *testing.T) {
	fast(t)
	a, b, ra, rb, _ := pair(t)
	a.s.Store.Add(&sessions.Entry{A: model.Agent{ID: "k3f9a2", Title: "shop api", Tool: "claude", Status: model.Idle}})
	b.s.Store.Add(&sessions.Entry{A: model.Agent{ID: "p0c4d1", Title: "docs", Tool: "codex", Status: model.Running}})
	runNode(t, a)
	runNode(t, b)

	// The record comes over studio's link, reachable from attic's own
	// heartbeat: wait for both.
	waitFor(t, "studio's agent in attic's state", 2*time.Second, func() bool {
		x, ok := stateAgent(t, b, "k3f9a2@s")
		return ok && x["reachable"] == true
	})
	got, _ := stateAgent(t, b, "k3f9a2@s")
	if got["machine"] != "studio" || got["machineTag"] != "s" || got["reachable"] != true || got["title"] != "shop api" || got["status"] != "idle" {
		t.Fatalf("studio's agent on attic: %v", got)
	}
	// Its own agents carry its own name, with no tag.
	own, ok := stateAgent(t, b, "p0c4d1")
	if !ok || own["machine"] != "attic" || own["machineTag"] != nil || own["reachable"] != true {
		t.Fatalf("attic's own agent: %v", own)
	}
	// Each in its machine's colour, the one the service gives every screen.
	colors := machinerule.ColorsOf([]string{"studio", "attic"})
	colorOf := func(x map[string]any) int { f, _ := x["machineColor"].(float64); return int(f) }
	if colorOf(got) != colors["studio"] || colorOf(own) != colors["attic"] {
		t.Fatalf("colours: studio's agent %v, attic's %v, want %v", got["machineColor"], own["machineColor"], colors)
	}
	waitFor(t, "attic's agent in studio's state", 2*time.Second, func() bool { _, ok := stateAgent(t, a, "p0c4d1@a"); return ok })

	ra.down()
	rb.down()
	waitFor(t, "grey on attic", node.AwayAfter+awaySlack, func() bool {
		x, ok := stateAgent(t, b, "k3f9a2@s")
		return ok && x["reachable"] == false
	})
	ra.up(t, ra.addr)
	rb.up(t, rb.addr)
	waitFor(t, "back on attic", node.BackoffMax+2*time.Second, func() bool {
		x, ok := stateAgent(t, b, "k3f9a2@s")
		return ok && x["reachable"] == true
	})

	// Studio removes attic over the unix socket: attic is told, and each
	// side's snapshot drops the other's agents.
	w := post(t, a.s.UnixHandler(nil), "/local/machines/remove", `{"name":"attic"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"told":true`) {
		t.Fatalf("remove: %d %s", w.Code, w.Body)
	}
	waitFor(t, "gone on both sides", 2*time.Second, func() bool {
		_, onB := stateAgent(t, b, "k3f9a2@s")
		_, onA := stateAgent(t, a, "p0c4d1@a")
		return !onA && !onB
	})
	// Attic learns it was removed from the workspace and leaves it (its
	// link loop goes on after the test: wait for its last write).
	waitFor(t, "attic leaving", 5*time.Second, func() bool {
		log, _ := os.ReadFile(b.s.Audit.Path)
		return strings.Contains(string(log), `"action":"removed"`)
	})
	// Alone again: its own agents carry no machine.
	if own, _ := stateAgent(t, b, "p0c4d1"); own["machine"] != nil {
		t.Fatalf("attic's own agent once alone: %v", own)
	}
}

// Forwarding a read: GET on another machine's agent runs there while it is
// reachable, and is refused (503, out of reach) while it isn't: a read never
// waits in the outbox.
func TestForwardedReadLiveOrRefused(t *testing.T) {
	a, _, ra, rb, _ := actPair(t)
	h := a.s.UnixHandler(nil)
	var q struct {
		Queue []httpapi.QueuedPrompt `json:"queue"`
	}
	if code := getJSON(t, h, "/v1/agents/k3f9a2@a/queue", &q); code != http.StatusOK || q.Queue == nil {
		t.Fatalf("live read: %d %+v", code, q)
	}
	if code := getJSON(t, h, "/v1/agents/zzzzzz@a/queue", nil); code != http.StatusNotFound {
		t.Fatalf("unknown agent on attic: %d", code)
	}
	if code := getJSON(t, h, "/v1/agents/k3f9a2@q/queue", nil); code != http.StatusNotFound {
		t.Fatalf("a tag no machine has: %d", code)
	}

	ra.down()
	rb.down()
	waitFor(t, "attic out of reach", node.AwayAfter+awaySlack, func() bool { return !reachable(a, "attic") })
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/v1/agents/k3f9a2@a/queue", nil))
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "attic is "+node.AwayWord) {
		t.Fatalf("read while apart: %d %s", w.Code, w.Body)
	}
	if n := a.s.Node.Pending("attic"); n != 0 {
		t.Fatalf("a read waits in the outbox: %d", n)
	}
}

// Joining, removing and leaving as `agentctl machines` does it: the unix
// socket routes, with the answers the CLI prints.
func TestMachinesLocalRoutes(t *testing.T) {
	a, b := newDeck(t, "studio"), newDeck(t, "attic")
	ha, hb := a.s.UnixHandler(nil), b.s.UnixHandler(nil)

	w := post(t, ha, "/local/machines/invite", ``)
	var inv struct {
		Name, Code, Port, Fingerprint string
		Expires                       time.Time
	}
	if err := json.Unmarshal(w.Body.Bytes(), &inv); err != nil || w.Code != http.StatusOK || inv.Name != "studio" ||
		inv.Code == "" || inv.Port != a.s.Node.DevicePort || inv.Fingerprint != a.s.CA.Fingerprint() || !inv.Expires.After(time.Now()) {
		t.Fatalf("invite: %d %s", w.Code, w.Body)
	}
	if w := post(t, hb, "/local/machines/join", `{"address":""}`); w.Code != http.StatusBadRequest {
		t.Fatalf("join without a code: %d %s", w.Code, w.Body)
	}
	body, _ := json.Marshal(map[string]string{"address": a.addr, "code": inv.Code})
	w = post(t, hb, "/local/machines/join", string(body))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"name":"studio"`) ||
		!strings.Contains(w.Body.String(), `"scope":"`+string(devices.NodeJoinScope)+`"`) {
		t.Fatalf("join: %d %s", w.Code, w.Body)
	}
	// Attic again: it is in a workspace now, so it is refused before the
	// code goes anywhere. The same code from another machine: used.
	if w := post(t, hb, "/local/machines/join", string(body)); w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "in a workspace already") {
		t.Fatalf("join again: %d %s", w.Code, w.Body)
	}
	hc := newDeck(t, "garage").s.UnixHandler(nil)
	if w := post(t, hc, "/local/machines/join", string(body)); w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "expired, was used") {
		t.Fatalf("the used code: %d %s", w.Code, w.Body)
	}
	if w := post(t, ha, "/local/machines/remove", `{"name":"garage"}`); w.Code != http.StatusNotFound {
		t.Fatalf("remove an unknown machine: %d %s", w.Code, w.Body)
	}

	// Attic leaves: studio is told and forgets it; both lists are empty.
	w = post(t, hb, "/local/machines/leave", ``)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"left":["studio"]}` {
		t.Fatalf("leave: %d %s", w.Code, w.Body)
	}
	for name, h := range map[string]http.Handler{"studio": ha, "attic": hb} {
		var l machinesList
		if getJSON(t, h, "/local/machines", &l); len(l.Machines) != 0 {
			t.Errorf("%s still lists %+v", name, l.Machines)
		}
	}
	if _, ok := a.s.Devices.Get("attic"); ok {
		t.Error("studio still has attic's device")
	}
	if w := post(t, ha, "/local/outbox/cancel", `{"key":"0123456789abcdef"}`); w.Code != http.StatusNotFound {
		t.Fatalf("cancel an unknown key: %d %s", w.Code, w.Body)
	}
}

// A machine whose address accepts and never answers is listed out of reach,
// with no version, once its heartbeats have timed out, and its calls wait.
// The address is a silent relay on loopback: nothing leaves the machine.
func TestMachineAtAnAddressThatNeverAnswers(t *testing.T) {
	fast(t)
	a, _, _, _, _ := pair(t)
	silent := newRelay(t, "127.0.0.1:1") // never dialled: it answers no one
	silent.mu.Lock()
	silent.silent = true
	silent.mu.Unlock()
	_ = a.s.Node.SetAddress("attic", silent.addr)
	runNode(t, a)
	h := a.s.UnixHandler(nil)
	// The window is the test: out of reach once one heartbeat has timed out,
	// so this sleeps and looks once rather than polling (a poll would pass
	// on the first watch, before any heartbeat timed out).
	time.Sleep(node.AwayAfter + 200*time.Millisecond)
	var l machinesList
	getJSON(t, h, "/local/machines", &l)
	if len(l.Machines) != 1 || l.Machines[0].Address != silent.addr || l.Machines[0].Reachable ||
		l.Machines[0].AwaySince.IsZero() || l.Machines[0].Version != "" {
		t.Fatalf("a machine that never answers: %+v", l.Machines)
	}
	if w := post(t, h, "/v1/agents/k3f9a2@a/prompt", `{"text":"later","mode":"queue"}`); w.Code != http.StatusAccepted ||
		!strings.Contains(w.Body.String(), `"waiting":"attic"`) || !strings.Contains(w.Body.String(), `"position":1`) {
		t.Fatalf("prompt for a machine that never answers: %d %s", w.Code, w.Body)
	}
}
