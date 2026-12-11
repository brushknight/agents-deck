package golden

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"testing"
)

// serverTime is the one wall-clock field of the state: the service's "now".
var serverTime = regexp.MustCompile(`"server":\{"name":"golden-mac","version":"0.0.0-golden","time":"[^"]+"\}`)

// stateOf is a /v1/state answer with the server's time fixed, laid out a
// part of the state per line (one line per agent) so a diff shows which
// part changed. The bytes of each part are the wire's, untouched: key
// order, field names, values and omitted fields.
func stateOf(t *testing.T, raw []byte) []byte {
	t.Helper()
	if !serverTime.Match(raw) {
		t.Fatalf("no server time in the state: %s", raw)
	}
	raw = serverTime.ReplaceAll(raw, []byte(`"server":{"name":"golden-mac","version":"0.0.0-golden","time":"2026-01-12T09:30:00Z"}`))
	dec := json.NewDecoder(bytes.NewReader(raw))
	var out bytes.Buffer
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		t.Fatalf("the state isn't an object: %s", raw)
	}
	out.WriteString("{\n")
	for first := true; dec.More(); first = false {
		key, _ := dec.Token()
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			t.Fatal(err)
		}
		if !first {
			out.WriteString(",\n")
		}
		fmt.Fprintf(&out, "%q:", key)
		var list []json.RawMessage
		if key != "agents" || json.Unmarshal(val, &list) != nil {
			out.Write(val)
			continue
		}
		out.WriteString("[\n")
		for i, a := range list {
			if i > 0 {
				out.WriteString(",\n")
			}
			out.Write(a)
		}
		out.WriteString("\n]")
	}
	out.WriteString("\n}\n")
	// The layout adds only newlines: without them it is the wire's answer.
	if !bytes.Equal(bytes.ReplaceAll(out.Bytes(), []byte("\n"), nil), bytes.TrimSpace(raw)) {
		t.Fatalf("the layout changed the state:\n%s\n%s", out.Bytes(), raw)
	}
	return out.Bytes()
}

// The /v1/state JSON of the fixture deck, byte for byte; the same on the
// network listener, the dashboard and the socket.
func TestState(t *testing.T) {
	d := newDeck(t, true)
	w := d.device(deviceOf["view"], "GET", "/v1/state", "")
	if w.Code != 200 {
		t.Fatalf("GET /v1/state: %d %s", w.Code, w.Body)
	}
	got := stateOf(t, w.Body.Bytes())
	check(t, "state.json", got)
	for name, raw := range map[string][]byte{
		"dashboard": d.web("GET", "/v1/state", "").Body.Bytes(),
		"socket":    d.local("GET", "/v1/state", "", nil).Body.Bytes(),
	} {
		if other := stateOf(t, raw); !bytes.Equal(other, got) {
			t.Errorf("the %s's /v1/state differs from the network listener's:\n%s", name, other)
		}
	}
}
