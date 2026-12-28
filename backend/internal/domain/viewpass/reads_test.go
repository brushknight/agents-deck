package viewpass

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func decode(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func encode(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestTrimKeepsOnlyTheShape(t *testing.T) {
	for _, c := range []struct{ what, in, want string }{
		{"mcp", `{"agentctl":"/Users/ada/.local/bin/agentctl","url":"http://127.0.0.1:7340/mcp",
			"tokens":[{"name":"lead","scope":"admin","hash":"abc123","mark":"zz","created":"2026-12-01T10:00:00Z"}]}`,
			`{"tokens":[{"created":"2026-12-01T10:00:00Z","name":"lead","scope":"admin"}]}`},
		{"ports", `{"ports":[{"id":"cu.usbmodem1","path":"/dev/cu.usbmodem1","vid":"303a","state":"new","registered":false}]}`,
			`{"ports":[{"id":"cu.usbmodem1","registered":false,"state":"new","vid":"303a"}]}`},
		{"settings", `{"sound":false,"wifi":{"ssid":"home","password":"hunter22"},"cli":{"installed":true,"path":"/Users/ada/.local/bin/agentctl"},
			"magic":{"on":true,"secret":"x"},"somethingNew":{"token":"t"}}`,
			`{"cli":{"installed":true},"magic":{"on":true},"sound":false,"wifi":{"ssid":"home"}}`},
		{"devices", `{"devices":[{"id":"phone","name":"phone","certSerial":"99","cert":"PEM","port":"/dev/cu.x","scope":"view"}],"wifiDefault":"home","ota":true}`,
			`{"devices":[{"id":"phone","name":"phone","scope":"view"}],"ota":true}`},
		// A field that changed its type sends nothing: a text where an
		// object is listed, an object or a list where a plain value is.
		{"settings", `{"wifi":"home","cli":[{"installed":true,"path":"/x"}],"magic":null}`, `{"cli":[{"installed":true}],"magic":null}`},
		{"settings", `{"sound":{"deep":[1]},"pets":[true],"onAway":"ask","updates":null,"stuckAfterMinutes":5}`, `{"onAway":"ask","stuckAfterMinutes":5,"updates":null}`},
		{"state", `{"agents":[{"id":{"x":1},"title":["a"],"rank":3,"results":["one","two"]}]}`, `{"agents":[{"rank":3,"results":["one","two"]}]}`},
		// The few fields let through as they are (name*).
		{"projects", `{"tools":["claude","codex"],"projects":[{"id":"p1","folders":["/Users/ada/dev/site"],"tags":["web"],"hat":{"shape":"cap","color":"teal","x":1},"elsewhere":[{"machine":"attic","folder":"~/site","path":"/x"}]}]}`,
			`{"projects":[{"elsewhere":[{"folder":"~/site","machine":"attic"}],"folders":["~/dev/site"],"hat":{"color":"teal","shape":"cap"},"id":"p1","tags":["web"]}],"tools":["claude","codex"]}`},
		{"map", `{"lines":[["a","b"]],"zoom":[1]}`, `{"lines":[["a","b"]]}`},
		// A web API read is cut to its fields like the others.
		{"state", `{"agents":[{"id":"k3f9a2","title":"docs","url":"javascript:alert(1)","pet":{"name":"Bo","secret":1}}],"version":"0.9.0","server":{"name":"garage","token":"t"}}`,
			`{"agents":[{"id":"k3f9a2","pet":{"name":"Bo"},"title":"docs"}],"server":{"name":"garage"}}`},
		{"map", `{"zoom":1,"nodes":[{"id":"k3f9a2","x":1,"y":2,"note":"x"}],"notAField":{"deep":[1]}}`, `{"nodes":[{"id":"k3f9a2","x":1,"y":2}],"zoom":1}`},
		{"accounts", `{"accounts":[{"name":"work","color":"blue","dir":"/Users/ada/.claude-work"}]}`, `{"accounts":[{"color":"blue","name":"work"}]}`},
		{"machines", `{"machines":[{"name":"studio","reachable":true,"address":"192.0.2.7:7341","cert":"PEM"}]}`, `{"machines":[{"name":"studio","reachable":true}]}`},
	} {
		got := encode(t, Trim(c.what, decode(t, c.in), "/Users/ada"))
		if got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.what, got, c.want)
		}
	}
	if Trim("diagnostics", decode(t, `{"log":"x"}`), "") != nil {
		t.Error("a read that isn't one of Reads gave something")
	}
}

func TestTrimWritesTheHomeFolderAsTilde(t *testing.T) {
	in := `{"configProblem":"/Users/ada/Library/agents/config.json: line 3","version":"0.9.0","started":"2026-12-28T10:00:00Z"}`
	got := encode(t, Trim("system", decode(t, in), "/Users/ada"))
	if strings.Contains(got, "ada") || !strings.Contains(got, `~/Library/agents/config.json: line 3`) {
		t.Errorf("got %s", got)
	}
	// In a web API read too, and with no home known nothing changes.
	got = encode(t, Trim("state", decode(t, `{"agents":[{"cwd":"/Users/ada/dev/site"}]}`), "/Users/ada"))
	if got != `{"agents":[{"cwd":"~/dev/site"}]}` {
		t.Errorf("state: %s", got)
	}
	if got := encode(t, Trim("state", decode(t, `{"agents":[{"cwd":"/Users/ada"}]}`), "")); got != `{"agents":[{"cwd":"/Users/ada"}]}` {
		t.Errorf("without a home: %s", got)
	}
}

func TestReadsAndTheirShapes(t *testing.T) {
	want := []string{"accounts", "agents", "devices", "machines", "map", "mcp", "ports", "projects", "settings", "state", "system", "update"}
	if got := Reads(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Reads() = %v", got)
	}
	for _, name := range want {
		if !CanRead(name) {
			t.Errorf("CanRead(%q) is false", name)
		}
	}
	for _, name := range []string{"", "diagnostics", "audit", "logs", "../state", "State", "events", "live"} {
		if CanRead(name) {
			t.Errorf("CanRead(%q) is true", name)
		}
	}
	// No shape names a field that would carry a secret or a path.
	for name, text := range shapes {
		if text == "*" {
			t.Errorf("%s is let through whole: every read lists its fields", name)
		}
		for _, tok := range tokens(text) {
			tok = strings.TrimSuffix(tok, "*")
			if name == "state" && tok == "key" {
				continue // an answer's option, "1" or "y", as /v1/state has it
			}
			switch strings.ToLower(tok) {
			case "hash", "mark", "token", "secret", "password", "key", "cert", "certserial", "csr", "code", "path", "paths", "port", "url", "agentctl", "dir":
				t.Errorf("the shape of %s lets %q through", name, tok)
			}
		}
	}
}

// Shape writes a shape back in one line, sorted: what the test of the web
// reads compares with their Go types.
func TestShape(t *testing.T) {
	if got := Shape("ports"); got != "ports[id likely likelyName pid registered state vid]" {
		t.Errorf("ports: %s", got)
	}
	if got := Shape("map"); got != "center{x y} lines* nodes[id x y] traffic[count1h from last to] zoom" {
		t.Errorf("map: %s", got)
	}
	if Shape("diagnostics") != "" {
		t.Error("a shape for a name that is no read")
	}
}
