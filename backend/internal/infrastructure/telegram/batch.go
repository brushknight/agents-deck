package telegram

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/botapi"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// Batch states, in the order a batch goes through them.
const (
	stateOpen      = "open"      // messages still arriving
	stateReady     = "ready"     // closed, files downloaded, waiting to go to the agent
	stateHeld      = "held"      // the linked agent is gone: waits for a re-link
	stateSending   = "sending"   // going to the deck now; found so on start, it may have gone: never sent again
	stateDelivered = "delivered" // the deck took the prompt
	stateDropped   = "dropped"   // a tombstone: held batches dropped by you (deleted), how many messages
)

// Batch is one burst of messages: one folder in the inbox, one prompt. Its
// batch.json is written before Telegram is told the messages were read, so
// nothing is lost if the service stops.
type Batch struct {
	ID        string           `json:"id"`
	State     string           `json:"state"`
	Opened    time.Time        `json:"opened"`
	Chat      int64            `json:"chat"`
	Messages  []botapi.Message `json:"messages"`
	Files     []FileResult     `json:"files,omitempty"`
	Agent     string           `json:"agent,omitempty"` // delivered to, or held for
	Error     string           `json:"error,omitempty"` // why it hasn't gone yet
	Delivered time.Time        `json:"delivered,omitempty"`
	Queued    bool             `json:"queued,omitempty"`   // delivered into the agent's queue (it was busy)
	Position  int              `json:"position,omitempty"` // its place there then (1 = next)
	WasHeld   bool             `json:"wasHeld,omitempty"`  // delivered after being held
	Dropped   int              `json:"dropped,omitempty"`  // a tombstone: how many held messages were dropped then
	Reply     int64            `json:"reply,omitempty"`    // the bot's answer about this batch, edited as it goes
	Unsure    bool             `json:"unsure,omitempty"`   // the service stopped while sending it: it may not have arrived

	dir string
}

// FileResult is one file of a batch after downloading.
type FileResult struct {
	Msg    int    `json:"msg"` // index in Messages
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Path   string `json:"path,omitempty"`  // saved here
	Status string `json:"status"`          // ok, too big, failed
	Size   int64  `json:"size,omitempty"`  // as reported
	Error  string `json:"error,omitempty"` // failed: why
}

// Dir is the batch's folder.
func (b *Batch) Dir() string { return b.dir }

func (b *Batch) save() error {
	if err := os.MkdirAll(b.dir, 0o700); err != nil {
		return err
	}
	return filestore.WriteJSON(filepath.Join(b.dir, "batch.json"), b)
}

// newBatch is an empty open batch for a message that arrived at t.
func newBatch(inbox string, t time.Time, first *botapi.Message) *Batch {
	id := fmt.Sprintf("%s-%d", t.Format("20060102-150405"), first.ID)
	return &Batch{ID: id, State: stateOpen, Opened: t, Chat: first.Chat.ID,
		dir: filepath.Join(inbox, t.Format("2006-01-02"), id)}
}

// loadBatches reads every batch in the inbox (<inbox>/<chat>/<day>/<batch>)
// that hasn't been delivered, oldest first. A batch.json it can't read is
// skipped, so one bad file doesn't stop the rest. With lost (the bridge),
// such a file is also set aside as batch.json.bad-<time> and logged, and
// lost is told its chat; without (a status read), it is left where it is.
func loadBatches(inbox string, lost func(chat int64)) ([]*Batch, error) {
	files, err := filepath.Glob(filepath.Join(inbox, "*", "*", "*", "batch.json"))
	if err != nil {
		return nil, err
	}
	var out []*Batch
	for _, f := range files {
		var b Batch
		if lost == nil {
			data, err := os.ReadFile(f)
			if err != nil || json.Unmarshal(data, &b) != nil {
				continue
			}
		} else if err := filestore.ReadJSON(f, &b); err != nil {
			var bad *filestore.BadError
			chat, perr := strconv.ParseInt(filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(f)))), 10, 64)
			if errors.As(err, &bad) && perr == nil {
				lost(chat)
			}
			continue
		}
		if b.State == stateDelivered || b.State == stateDropped {
			continue
		}
		b.dir = filepath.Dir(f)
		out = append(out, &b)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Opened.Equal(out[j].Opened) {
			return out[i].Opened.Before(out[j].Opened)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (b *Batch) has(msgID int64) bool {
	for _, m := range b.Messages {
		if m.ID == msgID {
			return true
		}
	}
	return false
}

// Delivery is one delivered batch, for the app's list of recent deliveries.
type Delivery struct {
	At       time.Time `json:"at"`
	Agent    string    `json:"agent"`
	Summary  string    `json:"summary"`            // "4 messages, 3 images"
	Snippet  string    `json:"snippet,omitempty"`  // the start of its first text
	From     string    `json:"from,omitempty"`     // a forward's author, when the first message is one
	Files    []string  `json:"files,omitempty"`    // file names, in order
	Problems []string  `json:"problems,omitempty"` // too big or failed, with names
	Queued   bool      `json:"queued,omitempty"`
	Position int       `json:"position,omitempty"`
	WasHeld  bool      `json:"wasHeld,omitempty"`
	Unsure   bool      `json:"unsure,omitempty"`  // the service stopped while sending it: it may not have arrived
	Dropped  int       `json:"dropped,omitempty"` // not a delivery: held messages dropped then (deleted from this computer)
}

// recentDeliveries reads the newest delivered batches in the inbox, every
// chat, newest first, at most n. It looks at the newest days first.
func recentDeliveries(inbox string, n int) []Delivery {
	days, _ := filepath.Glob(filepath.Join(inbox, "*", "*"))
	return recentIn(days, n)
}

// lastDelivery is a chat's newest delivery, or nil.
func lastDelivery(inbox string, chat int64) *Delivery {
	days, _ := filepath.Glob(filepath.Join(inbox, strconv.FormatInt(chat, 10), "*"))
	if d := recentIn(days, 1); len(d) == 1 && d[0].Dropped == 0 {
		return &d[0]
	}
	return nil
}

// recentIn reads the newest delivered batches in the given day folders.
func recentIn(days []string, n int) []Delivery {
	sort.Slice(days, func(i, j int) bool { return filepath.Base(days[i]) > filepath.Base(days[j]) })
	var got []*Batch
	for _, day := range days {
		files, _ := filepath.Glob(filepath.Join(day, "*", "batch.json"))
		for _, f := range files {
			data, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			var b Batch
			if json.Unmarshal(data, &b) == nil && (b.State == stateDelivered || b.State == stateDropped && b.Dropped > 0) {
				got = append(got, &b)
			}
		}
		if len(got) >= n {
			break
		}
	}
	sort.Slice(got, func(i, j int) bool { return got[i].Delivered.After(got[j].Delivered) })
	if len(got) > n {
		got = got[:n]
	}
	out := make([]Delivery, 0, len(got))
	for _, b := range got {
		if b.State == stateDropped {
			out = append(out, Delivery{At: b.Delivered, Dropped: b.Dropped, Summary: "dropped " + plural(b.Dropped, "message")})
			continue
		}
		d := Delivery{At: b.Delivered, Agent: b.Agent, Queued: b.Queued, Position: b.Position, WasHeld: b.WasHeld, Unsure: b.Unsure}
		sum := summarize(b)
		d.Summary, d.Problems = sum.short, sum.list
		for i := range b.Messages {
			if t := clean(b.Messages[i].Text + b.Messages[i].Caption); t != "" {
				d.Snippet = clip(strings.Join(strings.Fields(t), " "), 120)
				break
			}
		}
		if len(b.Messages) > 0 {
			if from, _, ok := forwarded(&b.Messages[0]); ok {
				d.From = from
			}
		}
		for _, f := range b.Files {
			if f.Status == "ok" {
				d.Files = append(d.Files, f.Name)
			}
		}
		out = append(out, d)
	}
	return out
}

// briefErr is err as the service log says it: every file it names by its
// base name, not its folder (an inbox path holds the chat's id). It still
// unwraps to err.
func briefErr(err error) error {
	msg := err.Error()
	short := func(path string) {
		if path != "" && path != filepath.Base(path) {
			msg = strings.ReplaceAll(msg, path, filepath.Base(path))
		}
	}
	for e := err; e != nil; e = errors.Unwrap(e) {
		switch x := e.(type) {
		case *fs.PathError:
			short(x.Path)
		case *os.LinkError:
			short(x.Old)
			short(x.New)
		}
	}
	if msg == err.Error() {
		return err
	}
	return briefError{msg, err}
}

type briefError struct {
	msg string
	err error
}

func (e briefError) Error() string { return e.msg }
func (e briefError) Unwrap() error { return e.err }

// briefArgs is args with each error made brief (briefErr), for a log line.
func briefArgs(args []any) []any {
	out := make([]any, len(args))
	for i, a := range args {
		if err, ok := a.(error); ok && err != nil {
			a = briefErr(err)
		}
		out[i] = a
	}
	return out
}
