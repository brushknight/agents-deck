package sessions

import (
	"maps"
	"slices"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Session is an agent's bookkeeping for the harness it runs in, one part per
// adapter: the deck's tmux session, a terminal in Orca, herdr or cmux, and
// how far the deck has read its transcript. An agent has at most one of the
// app parts. Only the tmux name is kept between runs (agent.Record); the
// rest is learned again.
type Session struct {
	TmuxSession
	OrcaSession
	HerdrSession
	CmuxSession
	TranscriptTail
}

// TmuxSession is an agent in the deck's own tmux server.
type TmuxSession struct {
	TmuxName string `json:"tmuxName"`
}

// OrcaSession is an agent in Orca.
type OrcaSession struct {
	OrcaTerminal string `json:"-"` // its terminal handle
	OrcaPane     string `json:"-"` // Orca's pane key (stable id)
	OrcaTurn     int64  `json:"-"` // stateStartedAt of the state its prompt was built for
}

// HerdrSession is an agent in herdr.
type HerdrSession struct {
	HerdrSocket string `json:"-"` // its herdr session's socket
	HerdrPane   string `json:"-"` // its pane ("w1:p2"; changes when panes move)
	HerdrTurn   int64  `json:"-"` // state_change_seq of the state its prompt was built for
}

// CmuxSession is an agent in cmux.
type CmuxSession struct {
	CmuxSurface string  `json:"-"` // its terminal (surface id)
	CmuxTurn    float64 `json:"-"` // updatedAt of the hook report its prompt was built for
}

// TranscriptTail is how far the deck has read the agent's transcript,
// rebuilt from the file on restart.
type TranscriptTail struct {
	Offset  int64               `json:"-"`
	Usage   map[string]msgUsage `json:"-"` // message id -> last usage seen
	Pending string              `json:"-"` // partial trailing line

	// The reply so far of the turn in progress: becomes the agent's
	// LastAnswer when the turn ends (claude.CommitAnswer).
	Answer   string    `json:"-"`
	AnswerID string    `json:"-"` // …the API message it comes from
	AnswerAt time.Time `json:"-"` // …and when it was written
}

type msgUsage struct {
	Model  string
	Tokens model.Tokens
}

// Reset starts the tail over: the transcript is read again from its start
// (a new transcript, or one cut or replaced).
func (t *TranscriptTail) Reset() { *t = TranscriptTail{} }

// Same reports whether t and o stand at the same place in the transcript:
// the same offset, partial line and reply so far (the usage is not compared).
// A read taken at o is folded in only while the agent's tail is still the same.
func (t TranscriptTail) Same(o TranscriptTail) bool {
	return t.Offset == o.Offset && t.Pending == o.Pending && t.Answer == o.Answer &&
		t.AnswerID == o.AnswerID && t.AnswerAt.Equal(o.AnswerAt)
}

// Take moves the tail on to end, a read that started where t stands: end's
// usage is what the read saw, added to t's, or all of it when whole (the
// read started at the beginning of the transcript).
func (t *TranscriptTail) Take(end TranscriptTail, whole bool) {
	usage := t.Usage
	if whole || usage == nil {
		usage = end.Usage
	} else {
		maps.Copy(usage, end.Usage)
	}
	*t = end
	t.Usage = usage
}

// SetUsage records the usage of one API message (re-sent for every content block).
func (t *TranscriptTail) SetUsage(id, modelID string, tokens model.Tokens) {
	if t.Usage == nil {
		t.Usage = map[string]msgUsage{}
	}
	t.Usage[id] = msgUsage{modelID, tokens}
}

// Totals sums usage across messages; cost needs the per-message model. The
// cost is summed in message id order, so the same transcript gives the same
// total to the last digit.
func (t TranscriptTail) Totals(cost func(string, model.Tokens) float64) (model.Tokens, float64) {
	var sum model.Tokens
	var usd float64
	for _, id := range slices.Sorted(maps.Keys(t.Usage)) {
		u := t.Usage[id]
		sum.Input += u.Tokens.Input
		sum.Output += u.Tokens.Output
		sum.CacheRead += u.Tokens.CacheRead
		sum.CacheWrite += u.Tokens.CacheWrite
		usd += cost(u.Model, u.Tokens)
	}
	return sum, usd
}

// Handle is where the terminal port finds the agent in the deck's tmux.
func (s TmuxSession) Handle() terminal.Handle { return terminal.Handle{ID: s.TmuxName} }

// Handle is where the terminal port finds the agent in Orca.
func (s OrcaSession) Handle() terminal.Handle {
	return terminal.Handle{App: "orca", ID: s.OrcaTerminal}
}

// Handle is where the terminal port finds the agent in herdr.
func (s HerdrSession) Handle() terminal.Handle {
	return terminal.Handle{App: "herdr", ID: s.HerdrPane, Socket: s.HerdrSocket}
}

// Handle is where the terminal port finds the agent in cmux.
func (s CmuxSession) Handle() terminal.Handle {
	return terminal.Handle{App: "cmux", ID: s.CmuxSurface}
}

// Tmux is the session of an agent in the deck's tmux session name.
func Tmux(name string) Session { return Session{TmuxSession: TmuxSession{name}} }

// Orca is the session of an agent in Orca's terminal on pane.
func Orca(terminal, pane string) Session {
	return Session{OrcaSession: OrcaSession{OrcaTerminal: terminal, OrcaPane: pane}}
}

// Herdr is the session of an agent in herdr's pane, in the herdr session at
// socket.
func Herdr(socket, pane string) Session {
	return Session{HerdrSession: HerdrSession{HerdrSocket: socket, HerdrPane: pane}}
}

// Cmux is the session of an agent in cmux's surface.
func Cmux(surface string) Session { return Session{CmuxSession: CmuxSession{CmuxSurface: surface}} }
