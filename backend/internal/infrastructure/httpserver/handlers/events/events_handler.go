// Package events holds the API's event stream, GET /v1/events: the deck's
// state on connect and on each change, the agent map when its links or
// tiles change, a pulse per call aimed at an agent, the workspace's
// machines, and a ping every 15 s.
package events

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/deckstate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/machinelist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/mapget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/notifier"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/traffic"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// Topics says which of the notifier's topics have a source on this deck:
// a stream listens only to those.
type Topics struct {
	Machines  bool // a workspace (multi-node)
	Traffic   bool // the traffic log
	Links     bool // the links between agents
	Positions bool // the agent map's tile positions
}

// Deps is what the stream needs from the deck, asked on every request.
type Deps struct {
	// Bus answers the state, map and machines queries.
	Bus func() *bus.Bus
	// Notifier is the deck's one notifier, every change on it by topic.
	Notifier func() notifier.Notifier
	// Topics are the topics with a source.
	Topics func() Topics
}

// Routes puts GET /v1/events on mux.
func Routes(mux *http.ServeMux, d Deps) {
	mux.HandleFunc("GET /v1/events", func(w http.ResponseWriter, r *http.Request) { serve(d, w, r) })
}

// pulse is the body of event: traffic.
type pulse struct {
	From string    `json:"from"`
	To   string    `json:"to"`
	At   time.Time `json:"at"`
}

// writeWait is how long one frame may take to write, in nanoseconds (10 s;
// SetWriteWait changes it for tests). The deadline is lifted once the frame
// is out: on HTTP/2 a write deadline still set when it passes resets the
// stream, so a quiet stream would end after writeWait.
var writeWait atomic.Int64

func init() { writeWait.Store(int64(10 * time.Second)) }

// SetWriteWait sets how long one frame may take to write and returns what
// it was (tests).
func SetWriteWait(d time.Duration) time.Duration { return time.Duration(writeWait.Swap(int64(d))) }

// serve streams full snapshots: one on connect, one per change (debounced),
// pings every 15s, "traffic" for each call aimed at an agent, and "map" when
// the links or the map positions change. The state and the map are the
// caller's own, as GET /v1/state and GET /v1/map answer it.
func serve(d Deps, w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		httpapi.WriteError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	n := d.Notifier() // every change, on one notifier, by topic
	topics := d.Topics()
	ch, unsub := notifier.Subscribe(n, notifier.Deck)
	defer unsub()
	var nodes <-chan notifier.Machine // multi-node: "machines" when one's state changed, "machine.ask"
	if topics.Machines {
		c, cancel := notifier.Subscribe(n, notifier.Machines)
		defer cancel()
		nodes = c
	}
	var pulses <-chan traffic.Event // "traffic": one per call aimed at an agent
	if topics.Traffic {
		c, cancel := notifier.Subscribe(n, notifier.Traffic)
		defer cancel()
		pulses = c
	}
	var linked, moved <-chan struct{} // "map": the links or the positions changed
	if topics.Links {
		c, cancel := notifier.Subscribe(n, notifier.MapLinks)
		defer cancel()
		linked = c
	}
	if topics.Positions {
		c, cancel := notifier.Subscribe(n, notifier.MapSpots)
		defer cancel()
		moved = c
	}
	by := httpapi.Caller(r)
	rc := http.NewResponseController(w)
	// write sends one frame within writeWait, then lifts the deadline.
	write := func(text string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(time.Duration(writeWait.Load())))
		if _, err := io.WriteString(w, text); err != nil {
			return false
		}
		fl.Flush()
		_ = rc.SetWriteDeadline(time.Time{})
		return true
	}
	frame := func(event string, b []byte) bool {
		return write(fmt.Sprintf("event: %s\ndata: %s\n\n", event, b))
	}
	sendMap := func() bool {
		m, err := bus.Ask[mapget.MapGetQuery, agentmap.Map](r.Context(), d.Bus(), mapget.MapGetQuery{Caller: by})
		if err != nil {
			return false
		}
		b, _ := json.Marshal(m)
		return frame("map", b)
	}
	send := func() bool {
		st, err := bus.Ask[deckstate.DeckStateQuery, model.State](r.Context(), d.Bus(), deckstate.DeckStateQuery{Caller: by})
		if err != nil {
			return false
		}
		b, _ := json.Marshal(st)
		return frame("state", b)
	}
	if !send() {
		return
	}
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ch:
			time.Sleep(150 * time.Millisecond) // coalesce bursts of hook events
			select {
			case <-ch:
			default:
			}
			if !send() {
				return
			}
		case <-linked:
			if !sendMap() {
				return
			}
		case <-moved:
			if !sendMap() {
				return
			}
		case e := <-pulses:
			b, _ := json.Marshal(pulse{From: e.From, To: e.To, At: e.At})
			if !frame("traffic", b) {
				return
			}
		case e := <-nodes:
			var b []byte
			if e.Kind == "machines" {
				ms, err := bus.Ask[machinelist.MachineListQuery, []machines.State](r.Context(), d.Bus(), machinelist.MachineListQuery{Caller: by})
				if err != nil {
					return
				}
				b, _ = json.Marshal(map[string]any{"machines": ms})
			} else {
				b, _ = json.Marshal(e)
			}
			if !frame(e.Kind, b) {
				return
			}
		case <-ping.C:
			if !write(": ping\n\n") {
				return
			}
		}
	}
}
