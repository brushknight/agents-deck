package golden

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/decklink/linkpb"
)

// clockFields are the frame fields that carry the clock or the time zone.
var clockFields = map[string]bool{"timeMs": true, "utcOffsetS": true, "queuedAtMs": true}

// frameLine is a frame from the deck as one line of JSON (protojson, the
// field names of link.proto), without its seq and the clock's fields.
func frameLine(t *testing.T, f *linkpb.Frame, n *ids) string {
	t.Helper()
	f.Seq = 0
	raw, err := protojson.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	var drop func(any)
	drop = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, y := range x {
				if clockFields[k] {
					delete(x, k)
					continue
				}
				drop(y)
			}
		case []any:
			for _, y := range x {
				drop(y)
			}
		}
	}
	drop(v)
	out, _ := json.Marshal(v)
	return n.name(string(out))
}

// answer is the deck's frame for the board's frame with seq.
func (b *board) answer(seq uint32) *linkpb.Frame {
	b.t.Helper()
	for {
		if f := b.next(); f.Seq == seq {
			return f
		}
	}
}

// What a board reads over Deck Link: the snapshot it gets when it
// subscribes to every field (with stuck, pets, limits and notices), and
// the typed reply to each read command and to Restore.
func TestDeckLinkBodies(t *testing.T) {
	d := newDeck(t, true) // the fixture's times
	if err := os.WriteFile(filepath.Join(d.dir, "config.json"), []byte(accountsConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	n := &ids{}
	n.add(queueOne(d))
	linkOne(d)
	bd := plugIn(t, d, devices.Admin)
	var b strings.Builder
	b.WriteString("# Subscribe to every field: the snapshot, a frame per line\n")
	bd.send(&linkpb.Frame{Body: &linkpb.Frame_Subscribe{Subscribe: &linkpb.Subscribe{Fields: 63}}})
	for {
		f := bd.next()
		b.WriteString(frameLine(t, f, n) + "\n")
		if f.GetNotices() != nil { // the last frame of a snapshot
			break
		}
	}
	b.WriteString("\n# the reply to each read command and to Restore\n")
	for _, c := range []struct {
		name string
		f    *linkpb.Frame
	}{
		{"ListHats", &linkpb.Frame{Body: &linkpb.Frame_ListHats{ListHats: &linkpb.ListHats{}}}},
		{"ListLive", &linkpb.Frame{Body: &linkpb.Frame_ListLive{ListLive: &linkpb.ListLive{}}}},
		{"GetLinks", &linkpb.Frame{Body: &linkpb.Frame_GetLinks{GetLinks: &linkpb.GetLinks{}}}},
		{"ListMachines", &linkpb.Frame{Body: &linkpb.Frame_ListMachines{ListMachines: &linkpb.ListMachines{}}}},
		{"ListAccounts", &linkpb.Frame{Body: &linkpb.Frame_ListAccounts{ListAccounts: &linkpb.ListAccounts{}}}},
		{"Queue m7q2xd", &linkpb.Frame{Body: &linkpb.Frame_Queue{Queue: &linkpb.Queue{AgentId: busy}}}},
		{"Restore", &linkpb.Frame{Body: &linkpb.Frame_Restore{Restore: &linkpb.Restore{}}}},
		{"Restore k3f9a2 l0st01", &linkpb.Frame{Body: &linkpb.Frame_Restore{Restore: &linkpb.Restore{AgentIds: []string{idle, lost}}}}},
	} {
		fmt.Fprintf(&b, "%-22s %s\n", c.name+":", frameLine(t, bd.answer(bd.send(c.f)), n))
	}
	check(t, "link-bodies.txt", tidy(b.String()))
}
