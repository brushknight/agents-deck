package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/notifier"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/links"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

// mapFileDeck is the test server with its positions in a positions.json that
// places a1 only, and agents b1 and c1 (no spots yet) on the deck.
func mapFileDeck(t *testing.T) (*Server, string) {
	t.Helper()
	s, _ := newTestServer()
	path := filepath.Join(t.TempDir(), "positions.json")
	saved := `{"version": 1, "zoom": 1, "center": {"x": 0, "y": 0}, "agents": {"a1": {"x": 0, "y": 0}}}` + "\n"
	if err := os.WriteFile(path, []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	var err error
	if s.Positions, err = filestore.OpenPositions(path, ""); err != nil {
		t.Fatal(err)
	}
	s.Links, _ = links.Open("")
	for _, id := range []string{"b1", "c1"} {
		s.Store.Add(&sessions.Entry{A: model.Agent{ID: id, Status: model.Idle}})
	}
	s.Links.Link("a1", "b1")
	return s, path
}

// fileState is positions.json's bytes and its modification time.
func fileState(t *testing.T, path string) (string, time.Time) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b), fi.ModTime()
}

// Decision 5: GET /v1/map leaves positions.json alone, byte for byte and
// its time too, whoever reads it and however often, and a stream's map
// events read it the same way. New agents still show where they will go,
// never at 0, 0.
func TestMapReadLeavesTheFileAlone(t *testing.T) {
	s, path := mapFileDeck(t)
	old := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	before, at := fileState(t, path)
	var first agentmap.Map
	for i := range 3 {
		first = getMap(t, s)
		if code, out := asDevice(s, devices.Device{Name: "viewer", Scope: access.View}, "GET", "/v1/map", nil); code != 200 {
			t.Fatalf("a view board's read: %d %s", code, out)
		}
		_ = s.mapModel().Map(httpserver.WebCaller) // what a /v1/events stream sends
		if i == 0 && len(first.Nodes) != 3 {
			t.Fatalf("nodes: %+v", first.Nodes)
		}
	}
	after, at2 := fileState(t, path)
	if after != before || !at2.Equal(at) {
		t.Fatalf("a read changed positions.json (time %v -> %v):\n%s\n->\n%s", at, at2, before, after)
	}
	if len(s.Positions.Spots()) != 1 {
		t.Errorf("a read placed: %+v", s.Positions.Spots())
	}
	shown := map[string]agentmap.Node{}
	for _, n := range first.Nodes {
		shown[n.ID] = n
	}
	for _, id := range []string{"b1", "c1"} {
		if n := shown[id]; n.X == 0 && n.Y == 0 {
			t.Errorf("%s shown at 0, 0 before the deck placed it", id)
		}
	}
	// The deck places them: the file changes, and the read is the same.
	s.MapService().Place()
	placed, _ := fileState(t, path)
	if placed == before || len(s.Positions.Spots()) != 3 {
		t.Fatalf("placing saved nothing: %s", placed)
	}
	if got := getMap(t, s); fmt.Sprint(got) != fmt.Sprint(first) {
		t.Errorf("the read before placing and after differ:\n%+v\n%+v", first, got)
	}
}

// stream opens /v1/events on h and hands back its frames (event, data).
func stream(t *testing.T, h http.Handler) (<-chan [2]string, func()) {
	t.Helper()
	ts := httptest.NewServer(h)
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+"/v1/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		ts.Close()
		t.Fatal(err)
	}
	frames := make(chan [2]string, 64)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(frames)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		var event string
		for sc.Scan() {
			switch l := sc.Text(); {
			case strings.HasPrefix(l, "event: "):
				event = strings.TrimPrefix(l, "event: ")
			case strings.HasPrefix(l, "data: "):
				frames <- [2]string{event, strings.TrimPrefix(l, "data: ")}
			}
		}
	}()
	return frames, func() { cancel(); resp.Body.Close(); <-done; ts.Close() }
}

// waitFrame waits for a frame of event whose data has want.
func waitFrame(t *testing.T, frames <-chan [2]string, event, want string) string {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case f, ok := <-frames:
			if !ok {
				t.Fatalf("the stream ended before %s with %q", event, want)
			}
			if f[0] == event && strings.Contains(f[1], want) {
				return f[1]
			}
		case <-timeout:
			t.Fatalf("no %s with %q", event, want)
		}
	}
}

// waitUntil polls ok for up to 5 seconds.
func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("waited 5s for %s", what)
}

// A new agent gets its spot when it joins the deck (saved), and every
// stream hears of it as a map event; when the stream and the placing end,
// they leave nothing subscribed.
func TestNewAgentPlacedOnJoin(t *testing.T) {
	s, path := mapFileDeck(t)
	hub := s.Store.Notifier()
	ctx, cancel := context.WithCancel(context.Background())
	following := make(chan struct{})
	go func() { defer close(following); s.MapService().Follow(ctx, s.Notifier()) }()
	waitUntil(t, "b1 and c1 placed at the start", func() bool { return len(s.Positions.Spots()) == 3 })

	frames, stop := stream(t, s.UnixHandler(nil))
	waitFrame(t, frames, "state", `"id":"c1"`)
	s.Store.Add(&sessions.Entry{A: model.Agent{ID: "n1", Status: model.Idle}})
	data := waitFrame(t, frames, "map", `"id":"n1"`)
	var m agentmap.Map
	if err := json.Unmarshal([]byte(data), &m); err != nil {
		t.Fatal(err)
	}
	spot, ok := s.Positions.Spots()["n1"]
	if !ok {
		t.Fatal("n1 has no saved spot")
	}
	for _, n := range m.Nodes {
		if n.ID == "n1" && (n.X != spot.X || n.Y != spot.Y) {
			t.Errorf("the map event shows n1 at %v, saved at %v", n, spot)
		}
	}
	if b, _ := fileState(t, path); !strings.Contains(b, `"n1"`) {
		t.Errorf("positions.json has no n1:\n%s", b)
	}
	stop()
	waitUntil(t, "the stream's subscriptions gone", func() bool {
		return hub.Listeners(notifier.Deck.Name()) == 1 && hub.Listeners(notifier.MapLinks.Name()) == 0 &&
			hub.Listeners(notifier.MapSpots.Name()) == 0 && hub.Listeners(notifier.Traffic.Name()) == 0
	})
	cancel()
	select {
	case <-following:
	case <-time.After(5 * time.Second):
		t.Fatal("Follow didn't end with its context")
	}
	if n := hub.Listeners(notifier.Deck.Name()); n != 0 {
		t.Errorf("%d deck subscribers left after Follow ended", n)
	}
}

// A change to the links and one to the spots each get their own map event,
// as when each kept its own subscribers: they are two topics.
func TestLinksAndSpotsEachTellTheStream(t *testing.T) {
	s, _ := mapFileDeck(t)
	s.MapService().Place()
	frames, stop := stream(t, s.UnixHandler(nil))
	defer stop()
	waitFrame(t, frames, "state", `"id":"c1"`)
	ticks := 0
	n := s.Notifier()
	l, cancel := notifier.Subscribe(n, notifier.MapLinks)
	defer cancel()
	p, cancel2 := notifier.Subscribe(n, notifier.MapSpots)
	defer cancel2()
	s.Links.Link("a1", "c1")
	s.Positions.Apply(agentmap.Move{Zoom: ptrF(2)}, nil)
	for range 2 {
		select {
		case <-l:
			ticks++
		case <-p:
			ticks++
		case <-time.After(5 * time.Second):
			t.Fatal("a topic didn't tick")
		}
	}
	waitFrame(t, frames, "map", `"zoom":2`)
	waitFrame(t, frames, "map", `["a1","c1"]`)
	if ticks != 2 {
		t.Errorf("ticks %d", ticks)
	}
}

func ptrF(v float64) *float64 { return &v }

// The magic trick: the agents the receiver took still get their spots, and
// the giver learns nothing of them from the map: not their tiles, not a
// line to them, not in the map a stream sends it.
func TestMapUnderTheMagicTrick(t *testing.T) {
	reg := &devices.Registry{Path: filepath.Join(t.TempDir(), "devices.json"), Files: filestore.JSON{}}
	giver, _ := reg.Board("aa:01", "wall-panel", "1.0.0")
	receiver, _ := reg.Board("aa:02", "small-board", "1.0.0")
	reg.SetMotion(receiver.Name, true)
	if err := reg.SetMagic(devices.Magic{On: true, Giver: giver.Name, Receiver: receiver.Name}); err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: store.New(nil, "test deck", "0.0.0"), Devices: reg}
	for _, id := range []string{"a1", "a2", "a3"} {
		s.Store.Add(&sessions.Entry{A: model.Agent{ID: id, Status: model.Idle}})
	}
	s.Links, _ = links.Open("")
	s.Links.Link("a1", "a2")
	s.Positions = agentmap.New(nil)
	act := func(d devices.Device, method, path, body string) {
		t.Helper()
		d.Scope = access.Act
		if code, out := asDevice(s, d, method, path, []byte(body)); code != 204 {
			t.Fatalf("%s %s: %d %s", method, path, code, out)
		}
	}
	act(giver, "POST", "/v1/magic/view", `{"ids": ["a2", "a3"]}`)
	act(receiver, "POST", "/v1/stash", `{"ids": ["a2", "a3"]}`)

	// Placed while hidden from the giver: every agent gets its spot.
	s.MapService().Place()
	if sp := s.Positions.Spots(); len(sp) != 3 {
		t.Fatalf("spots: %+v", sp)
	}
	giver.Scope = access.View
	code, out := asDevice(s, giver, "GET", "/v1/map", nil)
	if code != 200 {
		t.Fatalf("giver's map: %d %s", code, out)
	}
	streamed, _ := json.Marshal(s.mapModel().Map(deviceCaller(giver)))
	for what, body := range map[string]string{"GET /v1/map": string(out), "the stream's map": string(streamed)} {
		for _, id := range []string{"a2", "a3"} {
			if strings.Contains(body, `"`+id+`"`) {
				t.Errorf("%s tells the giver about %s: %s", what, id, body)
			}
		}
	}
	receiver.Scope = access.View
	if _, out := asDevice(s, receiver, "GET", "/v1/map", nil); !strings.Contains(string(out), `"a3"`) || !strings.Contains(string(out), `["a1","a2"]`) {
		t.Errorf("the receiver's map: %s", out)
	}
}

// The node's events reach a stream through the notifier's machines topic,
// with the body they had: the machines' states, or the event itself.
func TestMachineEventsOnTheStream(t *testing.T) {
	s, _ := newTestServer()
	s.Node = &node.Manager{Name: "studio", Path: filepath.Join(t.TempDir(), "machines.json")}
	frames, stop := stream(t, s.UnixHandler(nil))
	defer stop()
	waitFrame(t, frames, "state", `"id":"a1"`)
	ask := notifier.Machine{Kind: "machine.ask", Machine: "attic", Since: "2026-12-15T10:00:00Z"}
	notifier.Publish(s.Notifier(), notifier.Machines, ask)
	if got := waitFrame(t, frames, "machine.ask", "attic"); got != `{"kind":"machine.ask","machine":"attic","since":"2026-12-15T10:00:00Z"}` {
		t.Errorf("machine.ask: %s", got)
	}
	notifier.Publish(s.Notifier(), notifier.Machines, notifier.Machine{Kind: "machines"})
	waitFrame(t, frames, "machines", `{"machines":`)
}

// Agents join and leave by the hundred while another agent's hooks keep
// the deck changing and the deck places them: no spot outlives its agent.
func TestNoSpotOutlivesItsAgent(t *testing.T) {
	s, _ := newTestServer()
	s.Positions = agentmap.New(nil)
	s.Links, _ = links.Open("")
	s.Store.Removed = func(id string) { s.Links.Drop(id); s.Positions.Remove(id) } // as serve wires it
	ctx, cancel := context.WithCancel(context.Background())
	following := make(chan struct{})
	go func() { defer close(following); s.MapService().Follow(ctx, s.Notifier()) }()
	stopHooks, hooksDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(hooksDone)
		for i := 0; ; i++ {
			select {
			case <-stopHooks:
				return
			default:
			}
			s.Store.Update("a1", func(e *sessions.Entry) bool { e.A.Title = fmt.Sprint(i); return true })
			time.Sleep(50 * time.Microsecond)
		}
	}()
	for i := range 2000 {
		id := fmt.Sprintf("z%05d", i)
		s.Store.Add(&sessions.Entry{A: model.Agent{ID: id, Status: model.Idle}})
		time.Sleep(time.Duration(i%7) * 20 * time.Microsecond)
		s.Store.Remove(id)
	}
	close(stopHooks)
	<-hooksDone
	s.Store.Touch()
	waitUntil(t, "a1 placed", func() bool { _, ok := s.Positions.Spots()["a1"]; return ok })
	cancel()
	<-following
	for id := range s.Positions.Spots() {
		if id != "a1" {
			t.Errorf("%s left the deck and kept a spot", id)
		}
	}
}
