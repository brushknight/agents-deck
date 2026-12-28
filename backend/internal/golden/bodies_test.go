package golden

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/traffic"
)

// wallClock is a time in a body. The fixture's are on its day or in 2099;
// any other is the clock's ("<now>").
var wallClock = regexp.MustCompile(`"\d{4}-\d\d-\d\dT[0-9:.]+(Z|[+-]\d\d:\d\d)"`)

func masked(s string) string {
	return wallClock.ReplaceAllStringFunc(s, func(m string) string {
		if strings.HasPrefix(m, `"2026-01-12T`) || strings.HasPrefix(m, `"2099-`) {
			return m
		}
		return `"<now>"`
	})
}

// accountsConfig gives the deck two Claude accounts, so GET /v1/accounts
// has something to say.
const accountsConfig = `{"accounts": [{"name": "personal", "dir": "~/golden-acc/personal", "color": "yellow"},` +
	` {"name": "work", "dir": "~/golden-acc/work", "color": "teal"}]}`

// flatten writes v as "path: value" pairs; a list of objects with an "id"
// is keyed by it, so a diff names the agent, not its index.
func flatten(prefix string, v any, out map[string]string) {
	switch x := v.(type) {
	case map[string]any:
		for k, y := range x {
			flatten(prefix+"."+k, y, out)
		}
	case []any:
		if len(x) == 0 {
			out[prefix] = "[]"
		}
		for i, y := range x {
			key := strconv.Itoa(i)
			if m, ok := y.(map[string]any); ok {
				if id, ok := m["id"].(string); ok {
					key = id
				}
			}
			flatten(prefix+"["+key+"]", y, out)
		}
	default:
		var b strings.Builder
		e := json.NewEncoder(&b)
		e.SetEscapeHTML(false)
		_ = e.Encode(x)
		out[prefix] = strings.TrimSpace(b.String())
	}
}

// look is what a caller can read back from the deck: the state, the links,
// the hats, the map and the queues of two agents, flattened.
//
// It places the deck's agents on the map first, as serve does after every
// change (the map service's Follow): GET /v1/map never saves.
func look(t *testing.T, d *deck, n *ids) map[string]string {
	t.Helper()
	d.srv.MapService().Place()
	out := map[string]string{}
	for name, path := range map[string]string{"state": "/v1/state", "links": "/v1/links", "hats": "/v1/hats", "map": "/v1/map",
		"queue/" + busy: "/v1/agents/" + busy + "/queue", "queue/" + idle: "/v1/agents/" + idle + "/queue"} {
		w := d.local("GET", path, "", nil)
		var v map[string]any
		if err := json.Unmarshal([]byte(n.name(masked(w.Body.String()))), &v); err != nil {
			t.Fatalf("GET %s: %d %s", path, w.Code, w.Body)
		}
		if o, ok := v["overrides"].(map[string]any); ok { // a hat's folder, cleaned by the OS: \work\docs on Windows
			slashed := map[string]any{}
			for k, x := range o {
				slashed[filepath.ToSlash(k)] = x
			}
			v["overrides"] = slashed
		}
		delete(v, "server")  // the clock
		delete(v, "traffic") // the map's: audit-http.txt has it
		flatten(name, v, out)
	}
	return out
}

// effect is what changed between two looks: "~" changed, "+" new, "-" gone.
func effect(before, after map[string]string) string {
	keys := map[string]bool{}
	for k := range before {
		keys[k] = true
	}
	for k := range after {
		keys[k] = true
	}
	var b strings.Builder
	for _, k := range sorted(keys) {
		was, ok1 := before[k]
		is, ok2 := after[k]
		switch {
		case was == is:
		case !ok1:
			fmt.Fprintf(&b, "  + %s: %s\n", k, is)
		case !ok2:
			fmt.Fprintf(&b, "  - %s: %s\n", k, was)
		default:
			fmt.Fprintf(&b, "  ~ %s: %s -> %s\n", k, was, is)
		}
	}
	return b.String()
}

// The bodies the web API answers, which the other goldens leave out: every
// GET route's, every write's answer and what it changed (read back over the
// API, so a write that answers 204 and does nothing shows), the first
// frames of /v1/events, and the magic trick's part of the state.
func TestBodies(t *testing.T) {
	var b strings.Builder
	b.WriteString("# GET over the socket, on the fixture with one queued prompt, one link and two accounts\n")
	d := newDeck(t, false)
	if err := os.WriteFile(filepath.Join(d.dir, "config.json"), []byte(accountsConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	n := &ids{}
	n.add(queueOne(d))
	linkOne(d)
	for _, route := range v1Routes(t) {
		method, path := pathFor(route)
		if method != "GET" || route == "GET /v1/state" || route == "GET /v1/events" { // state.json; below
			continue
		}
		path = strings.Replace(path, "/agents/"+idle+"/queue", "/agents/"+busy+"/queue", 1)
		w := d.local("GET", path, "", nil)
		fmt.Fprintf(&b, "%s -> %d %s\n", route, w.Code, n.name(masked(body(w.Body.Bytes()))))
	}

	b.WriteString("\n# each write over the socket: its answer, then what changed in GET /v1/state, /v1/links, /v1/hats,\n" +
		"# /v1/map and the queues of m7q2xd and k3f9a2 (~ changed, + new, - gone). The fake daemon changes nothing.\n")
	for _, a := range actions {
		d := newDeck(t, false)
		n := &ids{}
		path, _ := a.prepare(d, n)
		before := look(t, d, n)
		w := d.local(a.method, path, a.body, nil)
		for _, it := range d.srv.Queue.List(busy) { // a prompt it queued: name its id
			n.add(it.ID)
		}
		fmt.Fprintf(&b, "== %s -> %d %s\n%s", a.name, w.Code, n.name(masked(body(w.Body.Bytes()))), effect(before, look(t, d, n)))
	}

	b.WriteString("\n# GET /v1/events: the first frame (the same state as GET /v1/state), then one per change\n" +
		"# (event and data; the state's and the map's keys only)\n")
	frames, sse := events(t, newDeck(t, false))
	for _, f := range frames {
		b.WriteString(f + "\n")
	}

	b.WriteString("\n# response headers over the socket, and on the network listener\n")
	d = newDeck(t, false)
	for _, c := range []struct {
		what string
		hdr  http.Header
	}{
		{"GET /v1/hats", d.local("GET", "/v1/hats", "", nil).Header()},
		{"POST /v1/agents/zz9zz9/focus (404)", d.local("POST", "/v1/agents/"+nobody+"/focus", "", nil).Header()},
		{"POST /v1/agents/k3f9a2/focus (204)", d.local("POST", "/v1/agents/"+idle+"/focus", "", nil).Header()},
		{"GET /v1/events", sse},
		{"network GET /v1/hats", d.device(deviceOf[access.View], "GET", "/v1/hats", "").Header()},
	} {
		fmt.Fprintf(&b, "%s:\n", c.what)
		for _, k := range sorted(c.hdr) {
			fmt.Fprintf(&b, "  %s: %s\n", k, strings.Join(c.hdr[k], ", "))
		}
	}

	b.WriteString("\n# the magic trick on, desk-viewer the giver and desk-panel the receiver: the magic in each one's GET /v1/state\n")
	d = newDeck(t, false)
	d.srv.Devices.SetMotion(deviceOf[access.Act], true)
	if err := d.srv.Devices.SetMagic(devices.Magic{On: true, Giver: deviceOf[access.View], Receiver: deviceOf[access.Act]}); err != nil {
		t.Fatal(err)
	}
	for _, sc := range scopes {
		var st struct{ Magic json.RawMessage }
		w := d.device(deviceOf[sc], "GET", "/v1/state", "")
		if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
			t.Fatalf("GET /v1/state: %d %s", w.Code, w.Body)
		}
		fmt.Fprintf(&b, "%s: %s\n", deviceOf[sc], string(st.Magic)) // string: Go 1.27 prints a nil RawMessage as null
	}
	check(t, "bodies-http.txt", tidy(b.String()))
}

// stream is a ResponseWriter that hands what is written to a reader.
type stream struct {
	hdr http.Header
	*io.PipeWriter
}

func (s stream) Header() http.Header { return s.hdr }
func (s stream) WriteHeader(int)     {}
func (s stream) Flush()              {}

// events reads /v1/events: the first frame, then the frame each change
// sends, one change at a time. A change can send more than one frame (a
// link sends the map twice at times): the line is the first of the kind
// the change sends.
func events(t *testing.T, d *deck) ([]string, http.Header) {
	t.Helper()
	pr, pw := io.Pipe()
	hdr := http.Header{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		r := httptest.NewRequest("GET", "/v1/events", nil).WithContext(ctx)
		d.handlers().UnixHandler(d.ctl).ServeHTTP(stream{hdr, pw}, r)
		pw.Close()
		close(done)
	}()
	frames := make(chan [2]string, 16)
	go func() {
		rd := bufio.NewReader(pr)
		var event, data string
		for {
			l, err := rd.ReadString('\n')
			if err != nil {
				close(frames)
				return
			}
			l = strings.TrimSuffix(l, "\n")
			switch {
			case strings.HasPrefix(l, "event: "):
				event = l
			case strings.HasPrefix(l, "data: "):
				data = strings.TrimPrefix(l, "data: ")
			case l == "" && event != "":
				frames <- [2]string{event, data}
				event, data = "", ""
			}
		}
	}()
	defer func() { cancel(); pr.Close(); <-done }()
	var first string // the first frame's data
	next := func(after, want string) string {
		var seen []string
		timeout := time.After(5 * time.Second)
		for {
			select {
			case f, ok := <-frames:
				if !ok {
					t.Fatalf("/v1/events ended after %s", after)
				}
				if f[0] != want {
					seen = append(seen, f[0])
					continue
				}
				data := f[1]
				if first == "" {
					first = data
				}
				if want == "event: state" || want == "event: map" {
					var m map[string]json.RawMessage
					_ = json.Unmarshal([]byte(data), &m)
					data = "keys " + strings.Join(sorted(m), " ")
				}
				return fmt.Sprintf("%-28s %s | %s", after+":", want, masked(data))
			case <-timeout:
				t.Fatalf("/v1/events sent no %q after %s, only %v", want, after, seen)
			}
		}
	}
	out := []string{next("first", "event: state")}
	state := d.local("GET", "/v1/state", "", nil).Body.String()
	if a, b := serverTime.ReplaceAllString(first, ""), serverTime.ReplaceAllString(strings.TrimSpace(state), ""); a != b {
		t.Errorf("the first /v1/events frame isn't GET /v1/state:\n%s\n%s", a, b)
	}
	headers := hdr.Clone() // set before the first frame was written
	if _, err := d.srv.Links.Link(idle, busy); err != nil {
		t.Fatal(err)
	}
	out = append(out, next("link k3f9a2 and m7q2xd", "event: map"))
	d.srv.Traffic.Add(traffic.Event{From: "local", To: idle})
	out = append(out, next("traffic local to k3f9a2", "event: traffic"))
	d.srv.Store.Touch()
	return append(out, next("the store changed", "event: state")), headers
}
