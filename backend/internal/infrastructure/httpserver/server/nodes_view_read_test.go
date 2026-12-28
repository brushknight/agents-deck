package server

// Viewing another machine: what an open view reads on the machine viewed.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
)

// viewAdmin stands in for the management API of the machine viewed: it
// answers each read with fields a view may have and fields it may not, and
// notes every read it was asked.
type viewAdmin struct {
	mu    sync.Mutex
	calls []string
	by    []access.Caller
}

var viewAdminBodies = map[string]string{
	"system":   `{"version":"0.9.0","platform":"darwin/arm64","configProblem":"HOME/data/config.json: line 3","secretNote":"x"}`,
	"settings": `{"sound":true,"wifi":{"ssid":"home","password":"hunter22"},"cli":{"installed":true,"path":"HOME/.local/bin/agentctl"}}`,
	"update":   `{"state":"none","current":"0.9.0","page":"https://example.invalid/releases"}`,
	"agents":   `{"tools":[{"id":"claude","found":true,"detail":"looked in HOME/.claude"}],"accounts":[{"name":"work","dir":"HOME/.claude-work"}]}`,
	"projects": `{"canStart":true,"projects":[{"id":"p1","name":"site","folders":["HOME/dev/site"],"elsewhere":[{"machine":"attic","folder":"~/site"}],"paths":["HOME/dev/site"]}]}`,
	"devices":  `{"devices":[{"id":"phone","name":"phone","scope":"view","certSerial":"4242","port":"/dev/cu.usbmodem1"}],"wifiDefault":"home"}`,
	"ports":    `{"ports":[{"id":"cu.usbmodem1","path":"/dev/cu.usbmodem1","state":"new"}]}`,
	"mcp":      `{"agentctl":"HOME/.local/bin/agentctl","url":"http://127.0.0.1:7340/mcp","tokens":[{"name":"lead","scope":"admin","hash":"0123abcd","mark":"zz"}]}`,
}

func (a *viewAdmin) read(_ context.Context, what string, by access.Caller) (any, error) {
	a.mu.Lock()
	a.calls = append(a.calls, what)
	a.by = append(a.by, by)
	a.mu.Unlock()
	body, ok := viewAdminBodies[what]
	if !ok {
		return nil, errors.New("no such read")
	}
	var v any
	err := json.Unmarshal([]byte(strings.ReplaceAll(body, "HOME", "/Users/ada")), &v)
	return v, err
}

func openView(t *testing.T, from, to *deck) string {
	t.Helper()
	code, o := tryView(t, from, to, viewPassword)
	if code != http.StatusOK {
		t.Fatalf("open: %d %+v", code, o)
	}
	return o.Session
}

func TestViewReads(t *testing.T) {
	garage, studio := viewPair(t)
	admin := &viewAdmin{}
	garage.s.AdminRead = admin.read
	garage.s.WireNode()
	garage.s.Node.Views.Home = "/Users/ada"
	if err := garage.s.Node.Views.SetPassword("local", viewPassword); err != nil {
		t.Fatal(err)
	}
	read := func(session, what string) (int, string) {
		t.Helper()
		var raw json.RawMessage
		code := nodePost(t, studio, garage, "/node/v1/view/read", map[string]string{"session": session, "what": what}, &raw)
		return code, string(raw)
	}

	// No view, no read.
	if code, body := read("made-up-token", "settings"); code != http.StatusUnauthorized {
		t.Fatalf("a read without a view: %d %s", code, body)
	}
	if len(admin.calls) != 0 {
		t.Fatalf("a read without a view reached the management API: %v", admin.calls)
	}
	session := openView(t, studio, garage)

	// Each management read comes cut to its shape: no path, hash, serial
	// or password, and the home folder as "~".
	want := map[string]string{
		"system":   `{"configProblem":"~/data/config.json: line 3","platform":"darwin/arm64","version":"0.9.0"}`,
		"settings": `{"cli":{"installed":true},"sound":true,"wifi":{"ssid":"home"}}`,
		"update":   `{"current":"0.9.0","state":"none"}`,
		"agents":   `{"accounts":[{"name":"work"}],"tools":[{"found":true,"id":"claude"}]}`,
		"projects": `{"canStart":true,"projects":[{"elsewhere":[{"folder":"~/site","machine":"attic"}],"folders":["~/dev/site"],"id":"p1","name":"site"}]}`,
		"devices":  `{"devices":[{"id":"phone","name":"phone","scope":"view"}]}`,
		"ports":    `{"ports":[{"id":"cu.usbmodem1","state":"new"}]}`,
		"mcp":      `{"tokens":[{"name":"lead","scope":"admin"}]}`,
	}
	for what, body := range want {
		code, got := read(session, what)
		if code != http.StatusOK || got != body {
			t.Errorf("read %s: %d\n got %s\nwant %s", what, code, got, body)
		}
		for _, secret := range []string{"hunter22", "0123abcd", "4242", "/Users/ada", "/dev/cu.", "7340"} {
			if strings.Contains(got, secret) {
				t.Errorf("read %s carries %q: %s", what, secret, got)
			}
		}
	}
	// The web API's reads: the deck as this machine sees it.
	for _, what := range []string{"state", "map", "accounts", "machines"} {
		code, got := read(session, what)
		if code != http.StatusOK || !strings.HasPrefix(got, "{") {
			t.Errorf("read %s: %d %s", what, code, got)
		}
	}
	if code, got := read(session, "machines"); code != http.StatusOK || !strings.Contains(got, `"name":"studio"`) {
		t.Errorf("machines, as garage sees them: %d %s", code, got)
	}

	// The management API was asked the named reads and nothing else, as
	// this machine's dashboard, marked as asked from another machine.
	admin.mu.Lock()
	for i, c := range admin.calls {
		if _, ok := viewAdminBodies[c]; !ok {
			t.Errorf("the management API was asked %q", c)
		}
		if by := admin.by[i]; by.Kind != access.KindWeb || !by.FromMachine || by.Via != access.Local || by.Scope != access.Admin {
			t.Errorf("%s was asked as %+v", c, by)
		}
	}
	admin.calls = nil
	admin.mu.Unlock()

	// A name that isn't a read, or a path, reads nothing.
	for _, what := range []string{"diagnostics", "/admin/v1/diagnostics", "settings/../diagnostics", "audit", "events", "jobs", "live"} {
		if code, body := read(session, what); code != http.StatusBadRequest {
			t.Errorf("read %q: %d %s", what, code, body)
		}
	}
	if len(admin.calls) != 0 {
		t.Errorf("a refused read reached the management API: %v", admin.calls)
	}
	// The first read of each name is in the audit log, once.
	log := auditLog(t, garage)
	if n := strings.Count(log, `"action":"view-read settings"`); n != 1 {
		t.Errorf("%d audit lines for the settings read", n)
	}
	if !strings.Contains(log, `"device":"studio","action":"view-read mcp","status":200,"detail":"asked by web@studio"`) {
		t.Errorf("no audit line for the mcp read:\n%s", log)
	}

	// The owner ends the view: the next read says why. A removed machine
	// reads nothing.
	garage.s.Node.Views.End("local", "studio")
	var ended struct{ Why string }
	if code := nodePost(t, studio, garage, "/node/v1/view/read", map[string]string{"session": session, "what": "state"}, &ended); code != http.StatusUnauthorized || ended.Why != viewpass.EndedByOwner {
		t.Fatalf("a read after the owner ended the view: %d %+v", code, ended)
	}
	session = openView(t, studio, garage)
	x, _ := studio.s.Node.Get("garage") // the certificate studio held
	client, err := studio.s.Node.Client(x)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := garage.s.Node.Remove(context.Background(), "studio"); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]string{"session": session, "what": "state"})
	if resp, err := client.Post("https://"+garage.addr+"/node/v1/view/read", "application/json", bytes.NewReader(b)); err == nil {
		resp.Body.Close()
		if resp.StatusCode < 400 {
			t.Fatalf("a removed machine reads: %d", resp.StatusCode)
		}
	}
}

// A machine without a management API answers that, not something else.
func TestViewReadWithoutManagementAPI(t *testing.T) {
	garage, studio := viewPair(t)
	garage.s.WireNode()
	if err := garage.s.Node.Views.SetPassword("local", viewPassword); err != nil {
		t.Fatal(err)
	}
	session := openView(t, studio, garage)
	var e struct{ Error string }
	if code := nodePost(t, studio, garage, "/node/v1/view/read", map[string]string{"session": session, "what": "settings"}, &e); code != http.StatusBadGateway ||
		!strings.Contains(e.Error, "no management API") {
		t.Fatalf("settings without a management API: %d %+v", code, e)
	}
}
