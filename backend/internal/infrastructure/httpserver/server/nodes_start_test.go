package server

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentstart"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/sessionsrestore"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// startCtl is attic's controller for these tests: it starts agents (n1),
// resumes and restores them, and notes each; nothing real starts.
type startCtl struct {
	actCtl
	smu      sync.Mutex
	resumed  []string
	restored [][]string
}

func (c *startCtl) Resume(id string) error {
	c.smu.Lock()
	defer c.smu.Unlock()
	c.resumed = append(c.resumed, id)
	return nil
}

func (c *startCtl) RestoreJSON(ids []string) any {
	c.smu.Lock()
	defer c.smu.Unlock()
	c.restored = append(c.restored, ids)
	out := []agentsvc.RestoreResult{}
	for _, id := range ids {
		out = append(out, agentsvc.RestoreResult{ID: id, Title: "shop api", Action: "resumed"})
	}
	return out
}

func (c *startCtl) Restore() []agentsvc.RestoreResult { return nil }

func (c *startCtl) seenStarts() (started []controller.CreateOpts, resumed []string, restored [][]string) {
	c.mu.Lock()
	started = append(started, c.started...)
	c.mu.Unlock()
	c.smu.Lock()
	defer c.smu.Unlock()
	return started, append(resumed, c.resumed...), append(restored, c.restored...)
}

func (c *startCtl) prompts() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.prompted...)
}

// startPair: studio (a) and attic (b) over the real TLS link, attic with a
// controller that starts agents.
func startPair(t *testing.T) (a, b *deck, ra, rb *relay, ctl *startCtl) {
	t.Helper()
	a, b, ra, rb, act := actPair(t)
	ctl = &startCtl{actCtl: actCtl{mcpCtl: act.mcpCtl, question: "p1"}}
	b.s.Ctl = ctl
	return a, b, ra, rb, ctl
}

type startAnswer struct {
	ID, Tool, Folder, Project, Machine, Error string
	Prompted                                  bool
}

func startOn(t *testing.T, a *deck, body string) (int, startAnswer) {
	t.Helper()
	w := post(t, a.s.UnixHandler(nil), "/v1/agents", body)
	var r startAnswer
	_ = json.Unmarshal(w.Body.Bytes(), &r)
	return w.Code, r
}

// A start that names attic runs there, over the link, with who asked; its
// id here is <id>@<tag>, and attic types the first prompt in once the
// agent is ready. Both audit logs have it.
func TestStartOnAnotherMachine(t *testing.T) {
	a, b, _, _, ctl := startPair(t)
	code, r := startOn(t, a, `{"folder": "/work/shop", "machine": "attic", "tool": "codex", "prompt": "run the tests"}`)
	if code != http.StatusAccepted || r.ID != "n1@a" || r.Machine != "attic" || r.Tool != "codex" || r.Folder != "/work/shop" || !r.Prompted {
		t.Fatalf("start: %d %+v", code, r)
	}
	started, _, _ := ctl.seenStarts()
	if len(started) != 1 || started[0].Dir != "/work/shop" || started[0].Tool != "codex" {
		t.Fatalf("on attic: %+v", started)
	}
	waitFor(t, "the first prompt on attic", 5*time.Second, func() bool {
		p := ctl.prompts()
		return len(p) == 1 && strings.Contains(p[0], "run the tests")
	})
	if _, ok := a.s.Store.Get("n1"); ok {
		t.Error("an agent started on studio too")
	}
	// The tag works too, in any case.
	if code, r := startOn(t, a, `{"folder": "/work/docs", "machine": "A"}`); code != http.StatusAccepted || r.Machine != "attic" {
		t.Fatalf("by tag: %d %+v", code, r)
	}
	if log, _ := os.ReadFile(a.s.Audit.Path); !strings.Contains(string(log), `"device":"local","action":"forward POST /v1/agents to attic","status":202,"detail":"ran on attic"`) {
		t.Errorf("studio audit: %s", log)
	}
	if log, _ := os.ReadFile(b.s.Audit.Path); !strings.Contains(string(log), "asked by local@studio") ||
		!strings.Contains(string(log), `"device":"studio","action":"POST /v1/agents","status":202`) {
		t.Errorf("attic audit: %s", log)
	}
	// Naming this machine starts it here, as no machine does.
	if code, r := startOn(t, a, `{"folder": "/work/here", "machine": "studio"}`); code != http.StatusNotImplemented {
		t.Errorf("here: %d %+v", code, r) // studio's test server can't start agents
	}
}

// A project whose folder is on attic only starts there, with no machine
// named; while attic is out of reach it is refused, naming attic, and
// nothing waits for it.
func TestStartProjectWhereItsFolderIs(t *testing.T) {
	a, b, ra, rb, _ := startPair(t)
	a.s.Projects = &fakeBook{list: []controller.ProjectInfo{{ID: "p0a1b2c3d", Name: "harbor",
		Elsewhere: []controller.MachineFolder{{Machine: "attic", Folder: "/work/harbor"}}}}}
	book := &fakeBook{list: []controller.ProjectInfo{{ID: "p0a1b2c3d", Name: "harbor", Folders: []string{"/work/harbor"}}}}
	b.s.Projects = book
	code, r := startOn(t, a, `{"project": "harbor"}`)
	if code != http.StatusAccepted || r.ID != "new1@a" || r.Machine != "attic" || r.Project != "harbor" {
		t.Fatalf("start: %d %+v", code, r)
	}
	if len(book.started) != 1 {
		t.Fatalf("attic's book: %+v", book.started)
	}
	// One of its folders, named: the machine that has it.
	if code, r := startOn(t, a, `{"project": "harbor", "folder": "/work/harbor"}`); code != http.StatusAccepted || r.Machine != "attic" {
		t.Fatalf("by folder: %d %+v", code, r)
	}
	ra.down()
	rb.down()
	waitFor(t, "attic out of reach", node.AwayAfter+time.Second, func() bool { return !reachable(a, "attic") })
	code, r = startOn(t, a, `{"project": "harbor"}`)
	if code != http.StatusServiceUnavailable || !strings.Contains(r.Error, "harbor has no folder on this machine") ||
		!strings.Contains(r.Error, "attic since ") {
		t.Fatalf("attic away: %d %+v", code, r)
	}
	if n := a.s.Node.Pending("attic"); n != 0 {
		t.Fatalf("%d calls wait for attic", n)
	}
	if len(book.started) != 2 {
		t.Fatalf("started on attic while away: %+v", book.started)
	}
}

// A start for an unknown machine is 404; for one out of reach 503 with
// since when, and nothing waits in the outbox to start an agent later.
func TestStartOnUnknownOrAwayMachine(t *testing.T) {
	a, _, ra, rb, ctl := startPair(t)
	if code, r := startOn(t, a, `{"folder": "/work/shop", "machine": "garage"}`); code != http.StatusNotFound ||
		r.Error != "no machine called garage in this workspace: agentctl machines lists them" {
		t.Fatalf("unknown: %d %+v", code, r)
	}
	if code, r := startOn(t, a, `{"folder": "shop", "machine": "attic"}`); code != http.StatusBadRequest || !strings.Contains(r.Error, "full path") {
		t.Fatalf("relative folder: %d %+v", code, r)
	}
	ra.down()
	rb.down()
	waitFor(t, "attic out of reach", node.AwayAfter+time.Second, func() bool { return !reachable(a, "attic") })
	code, r := startOn(t, a, `{"folder": "/work/shop", "machine": "attic"}`)
	if code != http.StatusServiceUnavailable || !strings.HasPrefix(r.Error, "attic is out of reach since ") ||
		!strings.Contains(r.Error, "so it was not sent. Try again when attic is back") {
		t.Fatalf("away: %d %+v", code, r)
	}
	if n := a.s.Node.Pending("attic"); n != 0 {
		t.Fatalf("%d calls wait for attic", n)
	}
	ra.up(t, ra.addr)
	rb.up(t, rb.addr)
	waitFor(t, "attic back", node.BackoffMax+3*time.Second, func() bool { return reachable(a, "attic") })
	time.Sleep(300 * time.Millisecond) // anything kept would go now
	if started, _, _ := ctl.seenStarts(); len(started) != 0 {
		t.Fatalf("started later: %+v", started)
	}
	if log, _ := os.ReadFile(a.s.Audit.Path); !strings.Contains(string(log), `"action":"forward POST /v1/agents to attic","status":503`) {
		t.Errorf("studio audit: %s", log)
	}
}

// Starting needs admin: a device that may only act is refused on studio,
// before anything goes; and a machine whose own scope on attic is act
// can't start there for an admin caller, with words that say what to do.
func TestStartNeedsAdminOnBothMachines(t *testing.T) {
	a, b, _, _, ctl := startPair(t)
	cert, certPEM, keyPEM, err := a.s.CA.NewDeviceKey("wall")
	if err != nil {
		t.Fatal(err)
	}
	_ = a.s.Devices.AddNetwork("wall", access.Act, pki.SerialHex(cert), pki.Fingerprint(cert.Raw))
	pairCert, _ := tls.X509KeyPair(certPEM, keyPEM)
	ca, _ := x509.ParseCertificate(a.s.CA.Cert.Raw)
	c := node.Pinned(ca, []tls.Certificate{pairCert})
	resp, err := c.Post("https://"+a.addr+"/v1/agents", "application/json", strings.NewReader(`{"folder": "/work/shop", "machine": "attic"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("act device: %d", resp.StatusCode)
	}
	// An MCP token that may act is refused the same way.
	doer := devices.Device{Name: "mcp:doer", Kind: devices.Network, Scope: access.Act, As: access.Token("doer", "")}
	if _, err := toolStartAgent(a.s, doer, mcpArgs{"folder": "/work/shop", "machine": "attic"}); err == nil || !strings.Contains(err.Error(), "needs admin") {
		t.Fatalf("act token: %v", err)
	}
	// attic trusts studio with act only.
	if err := b.s.Devices.SetScope("studio", access.Act); err != nil {
		t.Fatal(err)
	}
	code, r := startOn(t, a, `{"folder": "/work/shop", "machine": "attic"}`)
	if code != http.StatusForbidden || !strings.Contains(r.Error, "studio itself may only act here: agentctl devices scope studio admin") {
		t.Fatalf("machine with act: %d %+v", code, r)
	}
	if started, _, _ := ctl.seenStarts(); len(started) != 0 {
		t.Fatalf("started: %+v", started)
	}
}

// Resuming and restoring another machine's agent go to the machine that
// runs it, as that machine's own calls; this machine's lost agents stay
// this machine's.
func TestResumeAndRestoreOnTheOwner(t *testing.T) {
	a, b, _, _, ctl := startPair(t)
	b.s.Store.Add(&sessions.Entry{A: model.Agent{ID: "e1x2t3", Title: "old docs", Tool: "claude", Status: model.Exited, Resumable: true}})
	h := a.s.UnixHandler(nil)
	if w := post(t, h, "/v1/agents/e1x2t3@a/resume", ``); w.Code != http.StatusNoContent {
		t.Fatalf("resume: %d %s", w.Code, w.Body)
	}
	w := post(t, h, "/v1/restore", `{"ids": ["k3f9a2@a"]}`)
	var res struct{ Results []agentsvc.RestoreResult }
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	if w.Code != http.StatusOK || len(res.Results) != 1 || res.Results[0].ID != "k3f9a2@a" || res.Results[0].Action != "resumed" {
		t.Fatalf("restore: %d %s", w.Code, w.Body)
	}
	_, resumed, restored := ctl.seenStarts()
	if len(resumed) != 1 || resumed[0] != "e1x2t3" || len(restored) != 1 || len(restored[0]) != 1 || restored[0][0] != "k3f9a2" {
		t.Fatalf("on attic: resumed %v restored %v", resumed, restored)
	}
	// An unknown tag fails that agent, with why, and goes nowhere.
	w = post(t, h, "/v1/restore", `{"ids": ["k3f9a2@z"]}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"action":"failed"`) || !strings.Contains(w.Body.String(), "no machine of this workspace has the tag z") {
		t.Fatalf("unknown tag: %d %s", w.Code, w.Body)
	}
	if log, _ := os.ReadFile(b.s.Audit.Path); !strings.Contains(string(log), `"device":"studio","action":"POST /v1/restore","status":200`) {
		t.Errorf("attic audit: %s", log)
	}
}

// A call from another machine runs only there: a start or a restore that
// names a third machine is refused, and a start is pinned to the machine
// it reached, so a project with no folder there is never sent on.
func TestStartFromAnotherMachineNeverGoesOn(t *testing.T) {
	a, b, _, _, ctl := startPair(t)
	for _, body := range []string{`{"folder": "/work/shop", "machine": "garage"}`, `{"ids": ["k3f9a2@g"]}`} {
		path := "/v1/agents"
		if strings.Contains(body, "ids") {
			path = "/v1/restore"
		}
		ans := sendRaw(t, a, machines.Call{By: "local@studio", Scope: "admin", Method: "POST", Path: path, Body: []byte(body)})
		if ans.Code != http.StatusBadRequest || !strings.Contains(string(ans.Body), "never goes on to a third machine") {
			t.Errorf("%s %s: %d %s", path, body, ans.Code, ans.Body)
		}
	}
	// attic's project has its folder on garage only: refused there, never sent on.
	b.s.Projects = &fakeBook{list: []controller.ProjectInfo{{ID: "p0a1b2c3d", Name: "harbor",
		Elsewhere: []controller.MachineFolder{{Machine: "studio", Folder: "/work/harbor"}}}}}
	ans := sendRaw(t, a, machines.Call{By: "local@studio", Scope: "admin", Method: "POST", Path: "/v1/agents", Body: []byte(`{"project": "harbor"}`)})
	if ans.Code != http.StatusAccepted { // the fake book starts it in any project: the point is where
		t.Fatalf("pinned: %d %s", ans.Code, ans.Body)
	}
	if n := b.s.Node.Pending("studio"); n != 0 {
		t.Fatalf("attic sent it on: %d", n)
	}
	if log, _ := os.ReadFile(b.s.Audit.Path); strings.Contains(string(log), "forward POST /v1/agents") {
		t.Fatalf("attic forwarded a start: %s", log)
	}
	if started, _, _ := ctl.seenStarts(); len(started) != 0 {
		t.Fatalf("started from a folder: %+v", started)
	}
}

// MCP's start_agent takes a machine: the agent starts there and the
// answer names it.
func TestMCPStartAgentOnAMachine(t *testing.T) {
	a, _, _, _, ctl := startPair(t)
	chief := devices.Device{Name: "mcp:chief", Kind: devices.Network, Scope: access.Admin, As: access.Token("chief", "")}
	out, err := toolStartAgent(a.s, chief, mcpArgs{"folder": "/work/shop", "machine": "attic", "prompt": "run the tests"})
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		AgentID  string `json:"agent_id"`
		Machine  string
		Started  bool
		Prompted bool
	}
	if json.Unmarshal([]byte(out), &r) != nil || r.AgentID != "n1@a" || r.Machine != "attic" || !r.Started || !r.Prompted {
		t.Fatalf("answer: %s", out)
	}
	started, _, _ := ctl.seenStarts()
	if len(started) != 1 || started[0].Dir != "/work/shop" {
		t.Fatalf("on attic: %+v", started)
	}
	waitFor(t, "the first prompt on attic", 5*time.Second, func() bool { return len(ctl.prompts()) == 1 })
	if log, _ := os.ReadFile(a.s.Audit.Path); !strings.Contains(string(log), `"device":"mcp:chief","action":"start agent","status":202,"detail":"claude n1@a on attic"`) {
		t.Errorf("studio audit: %s", log)
	}
	if _, err := toolStartAgent(a.s, chief, mcpArgs{"folder": "/work/shop", "machine": "garage"}); err == nil || !strings.Contains(err.Error(), "no machine called garage") {
		t.Fatalf("unknown machine: %v", err)
	}
}

// A received restore whose body the forward rule can't read (a field of
// the wrong type) is refused: what one reader can't take, another might,
// and read the tagged id. Nothing goes on to a third machine. The line
// says why.
func TestReceivedRestoreWithAnOddBodyIsRefused(t *testing.T) {
	a, b, _, _, ctl := startPair(t)
	tag := b.s.Node.Tag("studio")
	if tag == "" {
		t.Fatal("attic has no tag for studio")
	}
	for _, body := range []string{`{"ids": ["k3f9a2@` + tag + `"], "machine": 1}`, `{"ids": "k3f9a2@` + tag + `"}`} {
		ans := sendRaw(t, a, machines.Call{By: "local@studio", Scope: "admin", Method: "POST", Path: "/v1/restore", Body: []byte(body)})
		if ans.Code != http.StatusBadRequest || !strings.Contains(string(ans.Body), "never goes on to a third machine") {
			t.Errorf("%s: %d %s", body, ans.Code, ans.Body)
		}
	}
	log, _ := os.ReadFile(b.s.Audit.Path)
	if strings.Contains(string(log), "forward POST /v1/restore") {
		t.Errorf("attic sent a received restore on:\n%s", log)
	}
	if !strings.Contains(string(log), `"device":"studio","action":"POST /v1/restore","status":400,"detail":"refused: never goes on to a third machine"`) {
		t.Errorf("attic's line:\n%s", log)
	}
	if _, _, restored := ctl.seenStarts(); len(restored) != 0 {
		t.Errorf("restored: %v", restored)
	}
}

// The services hold the rule themselves, whatever the forward rule read:
// a call from another machine restores none of a third machine's agents
// and starts nothing anywhere but here.
func TestCallsFromAMachineStayHere(t *testing.T) {
	_, b, _, _, ctl := startPair(t)
	tag := b.s.Node.Tag("studio")
	by := devices.Device{Name: "studio", Kind: devices.Node, Scope: access.Admin}.Caller()
	by.FromMachine = true
	_, err := bus.Send[sessionsrestore.SessionsRestoreCommand, any](bus.WithAudited(t.Context()), b.s.Commands(),
		sessionsrestore.SessionsRestoreCommand{IDs: []string{"k3f9a2", "h0m3l4@" + tag}, Caller: by})
	if err == nil || !strings.Contains(err.Error(), "never goes on to a third machine") {
		t.Fatalf("restore: %v", err)
	}
	for _, c := range []agentstart.AgentStartCommand{
		{Folder: "/work/shop", Machine: "studio", Caller: by},
		{Folder: "/work/shop", Machine: tag, Caller: by},
	} {
		_, err := bus.Send[agentstart.AgentStartCommand, agentsvc.Started](bus.WithAudited(t.Context()), b.s.Commands(), c)
		if err == nil || !strings.Contains(err.Error(), "never goes on to a third machine") {
			t.Errorf("start on %s: %v", c.Machine, err)
		}
	}
	// A project whose folder only studio has: refused here, never sent there.
	b.s.Projects = &fakeBook{list: []controller.ProjectInfo{{ID: "p0a1b2c3d", Name: "harbor",
		Elsewhere: []controller.MachineFolder{{Machine: "studio", Folder: "/work/harbor"}}}}}
	if _, err := bus.Send[agentstart.AgentStartCommand, agentsvc.Started](bus.WithAudited(t.Context()), b.s.Commands(),
		agentstart.AgentStartCommand{Project: "harbor", Caller: by}); err == nil || !strings.Contains(err.Error(), "never goes on to a third machine") {
		t.Errorf("project elsewhere: %v", err)
	}
	if log, _ := os.ReadFile(b.s.Audit.Path); strings.Contains(string(log), "forward POST") {
		t.Errorf("attic sent a call on:\n%s", log)
	}
	if started, _, restored := ctl.seenStarts(); len(started)+len(restored) != 0 {
		t.Errorf("ran: %+v %v", started, restored)
	}
}

// This machine by a tag the others give it starts here, as its name does.
func TestStartOnThisMachinesOwnTag(t *testing.T) {
	a, b, _, _, _ := startPair(t)
	tag := b.s.Node.Tag("studio")
	if code, r := startOn(t, a, `{"folder": "/work/here", "machine": "`+strings.ToUpper(tag)+`"}`); code != http.StatusNotImplemented {
		t.Errorf("own tag: %d %+v", code, r) // studio's test server can't start agents: it tried here
	}
}
