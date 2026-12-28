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

// VA-08 of the security review, the rule. What the viewing machine lets
// through of a read: only the listed fields, for every read, and texts,
// lists and nesting within limits.
func TestCleanIsForAHostileMachine(t *testing.T) {
	for _, c := range []struct{ what, in, want string }{
		// Unknown fields go, at every depth, in the web reads too.
		{"state", `{"agents":[{"id":"k3f9a2","title":"docs","url":"javascript:alert(1)","onclick":"x"}],"notAField":{"deep":[{"deeper":"A"}]},"server":{"name":"studio","html":"<b>"}}`,
			`{"agents":[{"id":"k3f9a2","title":"docs"}],"server":{"name":"studio"}}`},
		{"machines", `{"machines":[{"name":"studio","cert":"PEM","address":"192.0.2.7:7341"}],"keys":["x"]}`, `{"machines":[{"name":"studio"}]}`},
		{"accounts", `{"accounts":[{"name":"work","dir":"/Users/ada/.claude-work"}]}`, `{"accounts":[{"name":"work"}]}`},
		{"map", `{"nodes":[{"id":"k3f9a2","x":1,"y":2,"href":"javascript:alert(1)"}]}`, `{"nodes":[{"id":"k3f9a2","x":1,"y":2}]}`},
		// Control characters, an escape sequence, a direction override, a
		// zero-width space, invalid UTF-8: gone. Line breaks stay.
		{"state", "{\"agents\":[{\"cwd\":\"\u202egnp.exe\\u001b[2J\\u0007\",\"title\":\"a\u200bb\u2066c\\nd\",\"branch\":\"ok\\u0000\\u009b\"}]}",
			`{"agents":[{"branch":"ok","cwd":"gnp.exe[2J","title":"abc\nd"}]}`},
		// A field that changed its type sends nothing.
		{"state", `{"agents":"all of them","server":[1,2],"limits":{"tool":"claude","x":1}}`, `{"limits":{"tool":"claude"},"server":[]}`},
		// R-5 of the recheck: a bare name took any value, an object 6 deep
		// where the type has a text. A plain field is a plain value now.
		{"state", `{"agents":[{"id":{"a":{"b":1}},"title":["x","y"],"rank":{"n":1},"status":[[1]],"branch":"main","turns":3,"stuck":true,"error":null,"results":["one"]}]}`,
			`{"agents":[{"branch":"main","error":null,"results":["one"],"stuck":true,"turns":3}]}`},
		{"system", `{"version":{"a":1,"b":2},"platform":"darwin/arm64","workspaceProblems":[{"detail":"d","fix":"f","html":"<b>"}]}`,
			`{"platform":"darwin/arm64","workspaceProblems":[{"detail":"d","fix":"f"}]}`},
		{"map", `{"lines":[["a","b"]],"zoom":{"x":1},"center":{"x":1,"y":[2]}}`, `{"center":{"x":1},"lines":[["a","b"]]}`},
		{"settings", `{"wifi":"home","sound":true}`, `{"sound":true}`},
	} {
		if got := encode(t, Clean(c.what, decode(t, c.in))); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.what, got, c.want)
		}
	}
	if Clean("diagnostics", decode(t, `{"log":"x"}`)) != nil {
		t.Error("a read that isn't one of Reads gave something")
	}

	// A long text is cut, at a whole character.
	long := Clean("state", map[string]any{"agents": []any{map[string]any{"lastAnswer": strings.Repeat("é", MaxText)}}})
	text := long.(map[string]any)["agents"].([]any)[0].(map[string]any)["lastAnswer"].(string)
	if len(text) > MaxText || len(text) < MaxText-2 || !strings.HasSuffix(text, "é") {
		t.Errorf("a long text: %d bytes", len(text))
	}
	// A long list is cut.
	many := make([]any, MaxItems+500)
	for i := range many {
		many[i] = map[string]any{"id": "a"}
	}
	if n := len(Clean("state", map[string]any{"agents": many}).(map[string]any)["agents"].([]any)); n != MaxItems {
		t.Errorf("a long list: %d entries", n)
	}
	// A value let through whole (a bare name in a shape) may be anything:
	// it is capped in depth, in entries and in the length of its names, and
	// its names are cleaned too.
	deep := any("bottom")
	for range 40 {
		deep = map[string]any{"in": deep}
	}
	wide := map[string]any{"ok\u202e": 1, strings.Repeat("k", 4*MaxName): 2, "\u0007": 3}
	for i := range MaxItems + 100 {
		wide[strings.Repeat("a", 1+i%7)+string(rune('a'+i%26))+strings.Repeat("b", i/26)] = i
	}
	got := Clean("agents", map[string]any{"colors": map[string]any{"deep": deep, "wide": wide}}).(map[string]any)["colors"].(map[string]any)
	depth := 0
	for v := got["deep"]; ; depth++ {
		m, ok := v.(map[string]any)
		if !ok || len(m) == 0 {
			break
		}
		v = m["in"]
	}
	if depth > MaxDepth {
		t.Errorf("a deep value: %d levels", depth)
	}
	if strings.Contains(encode(t, got), "bottom") {
		t.Error("the bottom of a deep value came through")
	}
	w := got["wide"].(map[string]any)
	if len(w) > MaxItems {
		t.Errorf("a wide value: %d fields", len(w))
	}
	for k := range w {
		if len(k) > MaxName || k == "" || strings.ContainsRune(k, 0x202e) || strings.ContainsRune(k, 7) {
			t.Errorf("a field name came through as %q", k)
		}
	}
}

func TestCleanText(t *testing.T) {
	for in, want := range map[string]string{
		"plain":                         "plain",
		"two\nlines\tand a tab":         "two\nlines\tand a tab",
		"\x1b[31mred\x1b[0m":            "[31mred[0m",
		"evil\u202etxt.exe":             "eviltxt.exe",
		"a\u2066b\u2069c\u200fd\u061ce": "abcde",
		"line\u2028sep\ufeff":           "linesep",
		"soft\u00adhyphen\u3164":        "softhyphen",
		"tags\U000e0041\U000e007f":      "tags",
		"bad\xff utf8":                  "bad utf8",
		"family: 👨\u200d👩\u200d👧":       "family: 👨\u200d👩\u200d👧",
		"<img src=x onerror=alert(1)>":  "<img src=x onerror=alert(1)>", // text is text: the page never makes markup of it
	} {
		if got := CleanText(in, 0); got != want {
			t.Errorf("CleanText(%q) = %q, want %q", in, got, want)
		}
	}
	if got := CleanText("abcdef", 3); got != "abc" {
		t.Errorf("cut: %q", got)
	}
}
