// Package queue keeps prompts waiting for a busy agent: sent with
// "mode": "queue", they are typed in one at a time, each once the agent's
// turn before it has ended (server/queue.go delivers them). The queue is
// prompt-queue.json in the data folder (0600), so it survives a restart.
//
// A prompt is marked as sent in the file before a key is typed, and as typed
// once Enter was pressed. It stays there until the deck knows what became of
// it (Done, or PutBack when it started no turn). After a crash, a prompt
// marked typed is done, and one that isn't comes back (server/queue.go).
// Sent prompts are not waiting: List, Count, Agents, Next and Cancel don't
// see them.
package queue

import (
	"crypto/rand"
	"errors"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/statefile"
)

// MaxPerAgent is how many prompts one agent can have waiting.
const MaxPerAgent = 20

// ErrFull: the agent already has MaxPerAgent prompts waiting.
var ErrFull = errors.New("this agent already has 20 prompts waiting: cancel some, or wait until they are sent")

// Item is one waiting prompt.
type Item struct {
	ID     string    `json:"id"`      // "q" and 6 characters, unique on this deck
	Agent  string    `json:"agentId"` // the agent it is for
	Text   string    `json:"text"`
	By     string    `json:"by"` // who queued it: "mcp:<token>" (or "mcp:<token>/<agent id>"), a device's name, "web" or "local"
	Queued time.Time `json:"queuedAt"`
	// Sent is when the deck began to type it in, nil while it waits. Typed
	// is when that ended with Enter pressed, nil until then.
	Sent  *time.Time `json:"sentAt,omitempty"`
	Typed *time.Time `json:"typedAt,omitempty"`
}

func (it Item) waiting() bool { return it.Sent == nil }

// Queue is every agent's waiting prompts, in the order they will be sent.
// Path "" keeps it in memory only (demo mode). Files reads and writes the
// file (filestore.JSON; nil only with no path).
type Queue struct {
	Path  string
	Files statefile.Store

	mu     sync.Mutex
	loaded bool
	items  []Item // per agent, in delivery order
}

// Open reads the queue at path through files (none yet is an empty queue).
func Open(path string, files statefile.Store) *Queue {
	q := &Queue{Path: path, Files: files}
	q.mu.Lock()
	q.load()
	q.mu.Unlock()
	return q
}

func (q *Queue) load() {
	if q.loaded {
		return
	}
	q.loaded = true
	if q.Path == "" {
		return
	}
	var l []Item
	if q.Files.ReadJSON(q.Path, &l) == nil {
		q.items = l
	}
}

func (q *Queue) save() error {
	if q.Path == "" {
		return nil
	}
	l := q.items
	if l == nil {
		l = []Item{}
	}
	return q.Files.WriteJSON(q.Path, l)
}

// Add queues text for agent, last (or first, with front). It returns the
// item and its place in the agent's queue (1 = next).
func (q *Queue) Add(agent, text, by string, front bool) (Item, int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.load()
	n := 0
	first := -1
	for i, it := range q.items {
		if it.Agent == agent && it.waiting() {
			if first < 0 {
				first = i
			}
			n++
		}
	}
	if n >= MaxPerAgent {
		return Item{}, 0, ErrFull
	}
	it := Item{ID: q.newID(), Agent: agent, Text: text, By: by, Queued: time.Now().UTC()}
	pos := n + 1
	switch {
	case front && first >= 0:
		q.items = append(q.items[:first], append([]Item{it}, q.items[first:]...)...)
		pos = 1
	default:
		q.items = append(q.items, it)
	}
	if err := q.save(); err != nil {
		q.items = q.without(it.ID)
		return Item{}, 0, err
	}
	return it, pos, nil
}

// newID is an id no waiting prompt has.
func (q *Queue) newID() string {
	const al = "abcdefghijklmnopqrstuvwxyz0123456789"
	for {
		b := make([]byte, 6)
		_, _ = rand.Read(b)
		for i := range b {
			b[i] = al[int(b[i])%len(al)]
		}
		id := "q" + string(b)
		taken := false
		for _, it := range q.items {
			taken = taken || it.ID == id
		}
		if !taken {
			return id
		}
	}
}

func (q *Queue) without(id string) []Item {
	out := make([]Item, 0, len(q.items))
	for _, it := range q.items {
		if it.ID != id {
			out = append(out, it)
		}
	}
	return out
}

// List is agent's waiting prompts, next first.
func (q *Queue) List(agent string) []Item {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.load()
	out := []Item{}
	for _, it := range q.items {
		if it.Agent == agent && it.waiting() {
			out = append(out, it)
		}
	}
	return out
}

// Count is how many prompts agent has waiting.
func (q *Queue) Count(agent string) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.load()
	n := 0
	for _, it := range q.items {
		if it.Agent == agent && it.waiting() {
			n++
		}
	}
	return n
}

// Agents is every agent with prompts waiting, with how many.
func (q *Queue) Agents() map[string]int {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.load()
	out := map[string]int{}
	for _, it := range q.items {
		if it.waiting() {
			out[it.Agent]++
		}
	}
	return out
}

// Cancel takes one waiting prompt of agent out of the queue.
func (q *Queue) Cancel(agent, id string) (Item, bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.load()
	for _, it := range q.items {
		if it.ID == id && it.Agent == agent && it.waiting() {
			old := q.items
			q.items = q.without(id)
			if err := q.save(); err != nil {
				q.items = old
				return Item{}, false, err
			}
			return it, true, nil
		}
	}
	return Item{}, false, nil
}

// Next is agent's next prompt, still in the queue.
func (q *Queue) Next(agent string) (Item, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.load()
	for _, it := range q.items {
		if it.Agent == agent && it.waiting() {
			return it, true
		}
	}
	return Item{}, false
}

// Send marks a waiting prompt (Next gave it) as being typed in, from at. It
// stays in the file until Done or PutBack. It reports false when the prompt
// was cancelled in between; on a failed save nothing changes and the error
// says why.
func (q *Queue) Send(id string, at time.Time) (bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.load()
	i := q.index(id)
	if i < 0 || !q.items[i].waiting() {
		return false, nil
	}
	old := q.items[i]
	at = at.UTC()
	q.items[i].Sent = &at
	if err := q.save(); err != nil {
		q.items[i] = old
		return false, err
	}
	return true, nil
}

// Typed marks a sent prompt as typed in, Enter pressed, at at: after a crash
// it is done, not typed again. On a failed save nothing changes.
func (q *Queue) Typed(id string, at time.Time) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.load()
	i := q.index(id)
	if i < 0 || q.items[i].waiting() {
		return nil
	}
	old := q.items[i]
	at = at.UTC()
	q.items[i].Typed = &at
	if err := q.save(); err != nil {
		q.items[i] = old
		return err
	}
	return nil
}

// Sent is every prompt marked as being typed in, oldest first: after a
// restart the deck looks at them again.
func (q *Queue) Sent() []Item {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.load()
	var out []Item
	for _, it := range q.items {
		if !it.waiting() {
			out = append(out, it)
		}
	}
	return out
}

// Done removes a sent prompt for good: the agent took it.
func (q *Queue) Done(id string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.load()
	if q.index(id) < 0 {
		return nil
	}
	old := q.items
	q.items = q.without(id)
	if err := q.save(); err != nil {
		q.items = old
		return err
	}
	return nil
}

// PutBack returns a prompt whose sending failed, or that started no turn,
// to the front of its agent's queue, waiting again.
func (q *Queue) PutBack(it Item) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.load()
	old := q.items
	it.Sent, it.Typed = nil, nil
	q.items = q.without(it.ID)
	at := len(q.items)
	for i, x := range q.items {
		if x.Agent == it.Agent {
			at = i
			break
		}
	}
	q.items = append(q.items[:at:at], append([]Item{it}, q.items[at:]...)...)
	if err := q.save(); err != nil {
		q.items = old
		return err
	}
	return nil
}

// Drop removes every prompt for agent (it left the deck), sent or waiting,
// and returns them. On a failed save they stay, and the error says why.
func (q *Queue) Drop(agent string) ([]Item, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.load()
	var gone []Item
	keep := make([]Item, 0, len(q.items))
	for _, it := range q.items {
		if it.Agent == agent {
			gone = append(gone, it)
		} else {
			keep = append(keep, it)
		}
	}
	if len(gone) == 0 {
		return nil, nil
	}
	old := q.items
	q.items = keep
	if err := q.save(); err != nil {
		q.items = old
		return nil, err
	}
	return gone, nil
}

func (q *Queue) index(id string) int {
	for i, it := range q.items {
		if it.ID == id {
			return i
		}
	}
	return -1
}
