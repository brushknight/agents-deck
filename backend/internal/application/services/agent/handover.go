package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agenthandover"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/handoverget"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

// Moving a Claude agent between the machines of a workspace (domain/handover).
// The move is asked on the machine the agent goes to (MoveHere); every
// call between the two is direct, over the node link, with who asked and
// their scope (admin on both), so it never goes on to a third machine.
//
//  0. move/plan (agentctl handover without --yes): the machine the agent
//     would leave says how big its conversation is and where its work
//     stands, changing nothing; this machine adds its own checks (the
//     folder, free disk) and says every reason the move would be refused;
//  1. move/export: the machine the agent leaves checks it (a Claude agent
//     it started), refuses while its work isn't pushed (unless forced) or
//     its conversation is over the caps, stops its Claude and packs the
//     conversation into one archive in its data folder; this machine asks
//     again (Again) until the archive is ready and gets the manifest;
//  2. move/read: the archive, a part at a time, by offset, never by a
//     path the other machine names;
//  3. the archive is checked (its hash), unpacked into this machine's
//     Claude account (every file checked) and the folder put on the
//     agent's commit through git;
//  4. the agent resumes here as a new agent, and move/done takes it off
//     the machine it left, which removes the archive. Until then it stays
//     there, ended and resumable: a move that fails takes the files it
//     wrote here out again and tells the other machine (move/done with
//     cancel), which drops the export and its archive. Work that wasn't
//     pushed stays on the machine it left (and moves only with --force).
//
// An export is the asking machine's alone: only it reads the archive and
// finishes it, one at a time per agent, and only while the agent is still
// ended there (resumed or restarted, the export is gone). It lasts
// exportFor after the last call for it. A session that is on this machine
// already isn't written over, except an agent moving back: this machine
// handed that session away earlier (Away), and no agent here holds it
// now; its old copy is set aside and put back if the move fails.

// MoveParts is what moves work on, each nil where this machine can't.
type MoveParts struct {
	Mover controller.Mover
	Files SessionFiles
	Work  GitWork
	// Remote sends a call for another machine's agent (id is <id>@<tag>)
	// to that machine now, over the node link (rest is the call, as
	// "handover/export"); it gives the machine's name, the status and body.
	Remote func(ctx context.Context, by access.Caller, id, rest string, body []byte) (machine string, code int, out []byte, err error)
	// Folder is the folder here of the project called name ("" when it
	// has none here).
	Folder func(project string) string
	// Project is the project of a folder here ("" for none), for the
	// manifest.
	Project func(folder string) string
	// Away remembers the sessions this machine handed to another one (nil:
	// none is remembered, so nothing moves back over a copy here).
	Away HandedAway
	// Archives is the folder an agent leaving this machine has its
	// conversation packed in ("": the system's temporary folder).
	Archives string
	// Ended is told when an export ends on this machine (the machine it
	// went to, how much of the archive was read, and how it ended), for
	// the one audit line the reads get. Nil: no one is told.
	Ended func(agent, by string, sent, size int64, outcome string)
	Now   func() time.Time
}

// HandedAway is the sessions this machine handed over, and the machine
// each went to, kept on this machine.
type HandedAway interface {
	Mark(session, machine string)
	Was(session, machine string) bool
	Clear(session string)
}

// SessionFiles packs and unpacks conversations (sessionfiles).
type SessionFiles interface {
	// Size is a conversation's file count, its size and about how big its
	// archive will be; nothing is written.
	Size(dir, transcript, session string) (files int, bytes, estimate int64, err error)
	// Pack packs it into a new archive in the folder into, and gives the
	// archive's path; ctx stops it.
	Pack(ctx context.Context, dir, transcript, session, into string) (string, handover.Packed, error)
	ReadArchive(path string, off int64, n int) ([]byte, error)
	DropArchive(path string)
	// Free is the disk space free at the folder dir.
	Free(dir string) (int64, error)
	// Write fetches an archive and unpacks it; it refuses a session that
	// is here already.
	Write(dir, cwd string, m handover.Manifest, fetch func(off int64) ([]byte, error)) (string, error)
	// WriteBack writes over a copy of the session here, set aside first
	// (an agent moving back); Undo takes a written conversation out again
	// and puts a copy set aside back; Keep drops the copy set aside.
	WriteBack(dir, cwd string, m handover.Manifest, fetch func(off int64) ([]byte, error)) (string, error)
	Undo(dir, cwd, session string) error
	Keep(dir, cwd, session string) error
}

// GitWork is where a folder's work stands in git, and putting a folder on
// a commit (gitwork).
type GitWork interface {
	State(ctx context.Context, folder string) (handover.Work, error)
	Sync(ctx context.Context, folder string, w handover.Work, from string) string
}

// Moves runs moves; one per machine, as it remembers the agents it is
// giving away (exported) for a while.
type Moves struct {
	parts func() MoveParts

	mu       sync.Mutex
	seq      uint64
	exported map[string]exported
	arriving map[string]bool // sessions being written here now
	// promised is the disk the moves arriving here now take, each the
	// conversation and its archive: a move fits in what they leave free.
	promised int64
	// progress is how far each move arriving here now has got, by a token
	// of its own (moves): a second move of the same agent, refused, never
	// takes the first one's progress with it.
	progress map[uint64]Progress
	moves    uint64 // the last move token
	// ended is why the last export of each agent that left here ended
	// (one entry an agent, until its next export), so a late call for it
	// is told what happened.
	ended map[string]string
	// keepAlive is how often the machine asking tells the machine the
	// agent leaves that the move still runs, while it unpacks and starts
	// the agent (no read touches the export then): well inside exportFor.
	keepAlive time.Duration
	// expireEvery is how often an export no one asks about is checked.
	expireEvery time.Duration
}

type exported struct {
	tok             uint64 // this export, of all the agent has had
	by              string // the machine that asked for it: only it reads and finishes it
	session         string
	dir, transcript string
	manifest        handover.Manifest // with its archive once packed
	archive         string            // the archive's path, once packed
	err             error             // packing failed
	cancel          context.CancelFunc
	until           time.Time
	stopped         bool // its Claude is stopped: false while Export still checks
	packed          bool
	sent            int64     // bytes of the archive read so far
	born            time.Time // when it was asked for: it ends exportMax after, whatever
}

// exportMax is the longest an export lives from when it was asked for,
// however often it is asked about: far more than the largest
// conversation takes to cross.
const exportMax = 6 * time.Hour

// Timings of a move, variables for tests.
var (
	// exportFor is how long an export holds after the last call for it.
	exportFor = 10 * time.Minute
	// packPoll is how often the machine asking asks again while the
	// archive is being made, and packWait how long it asks at most.
	packPoll = 2 * time.Second
	packWait = time.Hour
	// readBusyWait is how long the machine asking waits before it asks
	// again for a part the other machine was too busy to send (503), and
	// readTries how many times it asks for one part at most.
	readBusyWait = 250 * time.Millisecond
	readTries    = 40
)

// Progress is how far a move arriving here has got: the agent (as asked,
// <id>@<tag>), the machine it leaves, the step (asking, packing, sending,
// unpacking, starting), and of the archive, the bytes fetched of its size.
type Progress struct {
	Agent string    `json:"agent"`
	From  string    `json:"from"`
	Step  string    `json:"step"`
	Sent  int64     `json:"sent"`
	Total int64     `json:"total"`
	Since time.Time `json:"since"`
}

// Steps of a move arriving here (Progress.Step).
const (
	stepAsking    = "asking"
	stepPacking   = "packing"
	stepSending   = "sending"
	stepUnpacking = "unpacking"
	stepStarting  = "starting"
)

// Progress is the moves arriving here now, oldest first.
func (m *Moves) Progress() []Progress {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Progress, 0, len(m.progress))
	for _, p := range m.progress {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Since.Before(out[j].Since) })
	return out
}

// stepper is how one move arriving here tells how far it has got: a
// change of f to its progress (nil: the move ended). Each move has its
// own token, so moves of the same agent never touch each other's.
func (m *Moves) stepper(agent string) func(f func(*Progress)) {
	m.mu.Lock()
	m.moves++
	tok := m.moves
	m.mu.Unlock()
	return func(f func(*Progress)) {
		now := m.now() // zero without a clock
		m.mu.Lock()
		defer m.mu.Unlock()
		if f == nil {
			delete(m.progress, tok)
			return
		}
		p, ok := m.progress[tok]
		if !ok {
			p = Progress{Agent: agent, Since: now}
		}
		f(&p)
		m.progress[tok] = p
	}
}

// NewMoves is the moves over the parts parts gives when one runs.
func NewMoves(parts func() MoveParts) *Moves {
	return &Moves{parts: parts, exported: map[string]exported{}, arriving: map[string]bool{}, progress: map[uint64]Progress{}, ended: map[string]string{}, keepAlive: time.Minute, expireEvery: time.Minute}
}

// RegisterMoveCalls puts the calls another machine sends on b (plan,
// export, read, done).
func RegisterMoveCalls(b *bus.Bus, m *Moves) {
	bus.Register(b, m.PlanExport)
	bus.Register(b, m.Export)
	bus.Register(b, m.Read)
	bus.Register(b, m.Done)
}

// RegisterMoveHere puts MoveHere on b (the management API's bus).
func RegisterMoveHere(b *bus.Bus, m func() *Moves) {
	bus.Register(b, func(ctx context.Context, c agenthandover.MoveHereCommand) (Moved, error) {
		mv := m()
		if mv == nil {
			return Moved{}, errNoMoves
		}
		if c.Plan {
			pl, err := mv.Plan(ctx, c)
			if err != nil {
				return Moved{}, err
			}
			return Moved{From: pl.From, Plan: &pl}, nil
		}
		return mv.Here(ctx, c)
	})
	bus.Register(b, func(_ context.Context, _ handoverget.HandoverGetQuery) (Arriving, error) {
		mv := m()
		if mv == nil {
			return Arriving{}, errNoMoves
		}
		return Arriving{Moves: mv.Progress()}, nil
	})
}

// Arriving is the moves arriving here now, and how far each has got.
type Arriving struct {
	Moves []Progress `json:"moves"`
}

var errNoMoves = apperrors.Refuse(501, "moving agents between machines isn't available here (no workspace)")

func (m *Moves) now() time.Time {
	if p := m.parts(); p.Now != nil {
		return p.Now()
	}
	return time.Time{} // no clock: an export is readable until it is done
}

// Why an export ends, as the audit line and the receiving machine say it.
const (
	endHanded = "handed over"
)

// live is the export of agent id, while it holds: not past its time and
// the agent still ended (else it is dropped, with what happened).
func (m *Moves) live(p MoveParts, id string) (exported, bool) {
	m.mu.Lock()
	x, ok := m.exported[id]
	m.mu.Unlock()
	if !ok {
		return x, false
	}
	now := m.now()
	if !now.IsZero() && now.After(x.until) {
		m.drop(p, id, x, "expired: "+x.by+" sent no call for it in "+exportFor.String())
		return x, false
	}
	if !now.IsZero() && !x.born.IsZero() && now.Sub(x.born) > exportMax {
		// However often it is asked about, an export ends: its archive and
		// the agent's moving mark don't stay for good.
		m.drop(p, id, x, "expired: ran over its time ("+exportMax.String()+")")
		return x, false
	}
	if x.stopped {
		if ok, why := p.Mover.StillEnded(id); !ok {
			m.drop(p, id, x, "ended: "+why)
			return x, false
		}
	}
	return x, true
}

// touch keeps the export x of agent id for exportFor from now, and counts
// sent more bytes of its archive read.
func (m *Moves) touch(id string, x exported, sent int64) {
	m.mu.Lock()
	if y, ok := m.exported[id]; ok && y.tok == x.tok {
		y.until = m.now().Add(exportFor)
		y.sent += sent
		m.exported[id] = y
	}
	m.mu.Unlock()
}

// drop forgets the export x of agent id, unless another took its place:
// its packing stops and its archive goes. An export that got as far as
// stopping the agent's Claude is told to Ended, with why it ended.
func (m *Moves) drop(p MoveParts, id string, x exported, why string) {
	m.mu.Lock()
	y, ok := m.exported[id]
	if ok && y.tok == x.tok {
		delete(m.exported, id)
	}
	m.mu.Unlock()
	if !ok || y.tok != x.tok {
		return
	}
	if y.cancel != nil {
		y.cancel()
	}
	if y.archive != "" && p.Files != nil {
		p.Files.DropArchive(y.archive)
	}
	if !y.stopped {
		return
	}
	m.mu.Lock()
	m.ended[id] = why
	m.mu.Unlock()
	// Its Claude was stopped for the move: the agent stays on the board
	// until here, then goes (handed over) or stays, ended and resumable as
	// the same agent.
	p.Mover.MoveEnded(id, why == endHanded)
	if p.Ended != nil {
		p.Ended(id, y.by, y.sent, y.manifest.Archive.Size, why)
	}
}

// expire drops the export tok of agent id once it is past its time, even
// when no one asks about it again (the other machine went away).
func (m *Moves) expire(id string, tok uint64) {
	for {
		time.Sleep(m.expireEvery)
		m.mu.Lock()
		x, ok := m.exported[id]
		m.mu.Unlock()
		if !ok || x.tok != tok {
			return
		}
		m.live(m.parts(), id)
	}
}

var errNotMoving = apperrors.Refuse(409, "this agent isn't being handed over to this machine now")

// notMoving is the refusal of a call for agent id's export when none
// holds, with why the last one ended: 410 when the agent itself went
// (taken off this deck, or resumed here), so the machine asking doesn't
// say it stays here ended; else 409.
func (m *Moves) notMoving(id string) error {
	m.mu.Lock()
	why := m.ended[id]
	m.mu.Unlock()
	switch {
	case why == "":
		return errNotMoving
	case strings.HasPrefix(why, "ended: "):
		return apperrors.Refuse(410, "this agent's handover ended here: "+strings.TrimPrefix(why, "ended: "))
	}
	return apperrors.Refuse(409, "this agent isn't being handed over to this machine now (its handover "+why+")")
}

// PlanExport: what moving the agent would carry, changing nothing here
// (move/plan).
func (m *Moves) PlanExport(ctx context.Context, c agenthandover.PlanCommand) (handover.Plan, error) {
	p := m.parts()
	if p.Mover == nil || p.Files == nil {
		return handover.Plan{}, errNoMoves
	}
	if !c.Caller.FromMachine || c.Caller.Name == "" {
		return handover.Plan{}, apperrors.Refuse(403, "only another machine of the workspace asks for this")
	}
	l, err := p.Mover.Leaving(c.AgentID)
	if err != nil {
		return handover.Plan{}, err
	}
	var w handover.Work
	if p.Work != nil {
		if w, err = p.Work.State(ctx, l.Cwd); err != nil {
			return handover.Plan{}, apperrors.Refuse(409, "git can't say where its work stands: "+err.Error())
		}
	}
	files, bytes, estimate, err := p.Files.Size(l.ProjectsDir, l.Transcript, l.SessionID)
	if err != nil {
		return handover.Plan{}, apperrors.Refuse(422, err.Error())
	}
	pl := handover.Plan{SessionID: l.SessionID, Work: w, Files: files, Bytes: bytes, Estimate: estimate}
	if p.Project != nil {
		pl.Project = p.Project(l.Cwd)
	}
	if err := packRoom(p, bytes, estimate); err != nil {
		pl.Refused = append(pl.Refused, err.Error())
	}
	return pl, nil
}

// packRoom refuses packing a conversation of bytes bytes (an archive of
// about estimate) when the disk it is packed on hasn't room for it and
// handover.Spare more. No estimate counts the conversation's whole size.
func packRoom(p MoveParts, bytes, estimate int64) error {
	free, err := p.Files.Free(p.Archives)
	if err != nil {
		return nil // can't say here: packing finds out
	}
	if estimate <= 0 {
		estimate = bytes
	}
	return handover.PackRoom(estimate, free)
}

// errOldMover: a machine from before the archive asked for an export; it
// would read the conversation file by file, which this machine no longer
// sends.
var errOldMover = apperrors.Refuse(400, "this machine sends a conversation as one archive: update agents deck on the machine it moves to")

// Export: the agent leaves this machine (move/export). The first call
// stops its Claude and starts packing; the answer says Packing until the
// archive is ready, and a call again (Again) gives the manifest.
func (m *Moves) Export(ctx context.Context, c agenthandover.ExportCommand) (handover.Manifest, error) {
	p := m.parts()
	if p.Mover == nil || p.Files == nil {
		return handover.Manifest{}, errNoMoves
	}
	if !c.Caller.FromMachine || c.Caller.Name == "" {
		return handover.Manifest{}, apperrors.Refuse(403, "only another machine of the workspace asks for this")
	}
	if !c.Archive {
		return handover.Manifest{}, errOldMover // before anything stops
	}
	if x, ok := m.live(p, c.AgentID); ok {
		if x.by != c.Caller.Name {
			return handover.Manifest{}, apperrors.Refuse(409, "this agent is being handed over to "+x.by+" already")
		}
		if !c.Again || !x.stopped {
			return handover.Manifest{}, apperrors.Refuse(409, "this agent is being handed over already")
		}
		return m.status(p, c.AgentID, x)
	}
	if c.Again {
		return handover.Manifest{}, m.notMoving(c.AgentID)
	}
	// The export is held from now, so a second one waits its turn.
	m.mu.Lock()
	if _, ok := m.exported[c.AgentID]; ok {
		m.mu.Unlock()
		return handover.Manifest{}, apperrors.Refuse(409, "this agent is being handed over already")
	}
	m.seq++
	hold := exported{tok: m.seq, by: c.Caller.Name, until: m.now().Add(exportFor), born: m.now()}
	m.exported[c.AgentID] = hold
	delete(m.ended, c.AgentID)
	m.mu.Unlock()
	x, err := m.export(ctx, p, c)
	if err != nil {
		m.drop(p, c.AgentID, hold, "refused")
		return handover.Manifest{}, err
	}
	x.tok, x.born = hold.tok, hold.born
	pctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	x.cancel = cancel
	m.mu.Lock()
	if cur, ok := m.exported[c.AgentID]; !ok || cur.tok != hold.tok {
		// The hold went meanwhile (past its time): this export isn't ours
		// to store, whatever took its place.
		m.mu.Unlock()
		cancel()
		if !ok {
			p.Mover.MoveEnded(c.AgentID, false) // stopped for this export, which isn't stored, and no other holds it
		}
		return handover.Manifest{}, apperrors.Refuse(409, "this agent's handover ran out of time while it was being checked: ask again")
	}
	m.exported[c.AgentID] = x
	m.mu.Unlock()
	go m.pack(pctx, p, c.AgentID, x)
	if p.Now != nil {
		go m.expire(c.AgentID, x.tok)
	}
	return x.manifest, nil
}

// export checks and stops the agent; its conversation isn't packed yet.
func (m *Moves) export(ctx context.Context, p MoveParts, c agenthandover.ExportCommand) (exported, error) {
	l, err := p.Mover.Leaving(c.AgentID)
	if err != nil {
		return exported{}, err
	}
	var w handover.Work
	if p.Work != nil {
		if w, err = p.Work.State(ctx, l.Cwd); err != nil {
			return exported{}, apperrors.Refuse(409, "git can't say where its work stands: "+err.Error())
		}
	}
	if w.Unpushed != "" && !c.Force {
		return exported{}, apperrors.Refuse(409, unpushed(w))
	}
	files, bytes, estimate, err := p.Files.Size(l.ProjectsDir, l.Transcript, l.SessionID)
	if err != nil {
		return exported{}, apperrors.Refuse(422, err.Error())
	}
	if err := handover.Fits(files, bytes); err != nil {
		return exported{}, apperrors.Refuse(422, err.Error())
	}
	if err := packRoom(p, bytes, estimate); err != nil {
		return exported{}, apperrors.Refuse(507, err.Error())
	}
	if err := p.Mover.StopForMove(c.AgentID, c.Caller.Name); err != nil {
		return exported{}, err
	}
	mf := handover.Manifest{SessionID: l.SessionID, Title: l.Title, AITitle: l.AITitle, LastPrompt: l.LastPrompt,
		Folder: filepath.Base(l.Cwd), Work: w, Packing: true}
	if p.Project != nil {
		mf.Project = p.Project(l.Cwd)
	}
	return exported{by: c.Caller.Name, session: l.SessionID, dir: l.ProjectsDir, transcript: l.Transcript, manifest: mf,
		until: m.now().Add(exportFor), stopped: true}, nil
}

// unpushed is the refusal for work that isn't all pushed.
func unpushed(w handover.Work) string {
	return "its work isn't all pushed (" + w.Unpushed + "): commit and push it first, or move it with --force and leave that work behind"
}

// pack packs the conversation of the export x of agent id (its Claude is
// stopped, so its last lines are in). A packing that ends after the
// export was dropped removes its archive.
func (m *Moves) pack(ctx context.Context, p MoveParts, id string, x exported) {
	path, pk, err := p.Files.Pack(ctx, x.dir, x.transcript, x.session, p.Archives)
	m.mu.Lock()
	y, ok := m.exported[id]
	if !ok || y.tok != x.tok {
		m.mu.Unlock()
		if err == nil {
			p.Files.DropArchive(path)
		}
		return
	}
	if err != nil {
		y.err = err
	} else {
		y.archive, y.packed = path, true
		y.manifest.Files, y.manifest.Bytes, y.manifest.Archive, y.manifest.Packing = pk.Files, pk.Bytes, pk.Archive, false
	}
	y.until = m.now().Add(exportFor)
	m.exported[id] = y
	m.mu.Unlock()
}

// status is the export x of agent id as it stands: still packing, the
// manifest, or why packing failed (then it is dropped).
func (m *Moves) status(p MoveParts, id string, x exported) (handover.Manifest, error) {
	if x.err != nil {
		m.drop(p, id, x, "packing failed: "+x.err.Error())
		return handover.Manifest{}, apperrors.Refuse(422, "its conversation couldn't be packed: "+x.err.Error())
	}
	m.touch(id, x, 0)
	return x.manifest, nil
}

// Chunk is a part of the archive: its bytes, base64 in JSON.
type Chunk struct {
	Data []byte `json:"data"`
}

// Read is a part of the archive of an agent exported in the last minutes
// (move/read).
func (m *Moves) Read(_ context.Context, c agenthandover.ReadCommand) (Chunk, error) {
	p := m.parts()
	if p.Files == nil || !c.Caller.FromMachine {
		return Chunk{}, errNoMoves
	}
	x, ok := m.live(p, c.AgentID)
	if !ok || !x.packed || x.by != c.Caller.Name {
		if !ok {
			return Chunk{}, m.notMoving(c.AgentID)
		}
		return Chunk{}, errNotMoving
	}
	if c.Offset < 0 || c.Offset > x.manifest.Archive.Size {
		return Chunk{}, apperrors.Refuse(400, "no such part of the archive")
	}
	b, err := p.Files.ReadArchive(x.archive, c.Offset, c.Max)
	if err != nil {
		return Chunk{}, apperrors.Refuse(422, err.Error())
	}
	m.touch(c.AgentID, x, int64(len(b)))
	return Chunk{Data: b}, nil
}

// Done takes a moved agent off this machine's deck (move/done), or with
// Cancel drops the export; either way its archive goes.
func (m *Moves) Done(_ context.Context, c agenthandover.DoneCommand) (struct{}, error) {
	p := m.parts()
	if p.Mover == nil || !c.Caller.FromMachine {
		return struct{}{}, errNoMoves
	}
	x, ok := m.live(p, c.AgentID)
	if !ok || !x.stopped || x.by != c.Caller.Name || !c.Cancel && !x.packed {
		if !ok {
			return struct{}{}, m.notMoving(c.AgentID)
		}
		return struct{}{}, errNotMoving
	}
	why := endHanded
	if c.Cancel {
		why = "cancelled: the move failed on " + c.Caller.Name
	}
	m.drop(p, c.AgentID, x, why)
	if c.Cancel {
		return struct{}{}, nil
	}
	if p.Away != nil {
		p.Away.Mark(x.session, x.by)
	}
	return struct{}{}, p.Mover.Dismiss(c.AgentID)
}

// Moved is a move's answer: the agent's id here, the machine it left,
// and what happened to its folder (git). With Plan, nothing moved.
type Moved struct {
	ID   string `json:"id,omitempty"`
	From string `json:"from"`
	Work string `json:"work,omitempty"`
	// Left is set when the machine it left couldn't take it off its deck:
	// it shows there ended, and dismissing it there is safe.
	Left string   `json:"left,omitempty"`
	Plan *Planned `json:"plan,omitempty"`
}

// Lines: none here; the HTTP adapter writes the call's line.
func (Moved) Lines() []bus.Line { return nil }

// Planned is what a move would do, said before it runs: the folder here
// it would resume in, its conversation's size, where its work stands,
// this machine's free disk, and every reason it would be refused.
type Planned struct {
	From     string        `json:"from"`
	Folder   string        `json:"folder,omitempty"`
	Files    int           `json:"files"`
	Bytes    int64         `json:"bytes"`
	Estimate int64         `json:"estimate,omitempty"`
	Free     int64         `json:"free,omitempty"`
	Work     handover.Work `json:"work"`
	Refused  []string      `json:"refused,omitempty"`

	status int   // the first refusal's status, for a move the plan stops
	err    error // the other machine couldn't be asked: the move says so as it is
}

// refusal is the error a move gets for the plan's refusals: all of them,
// with the first one's status.
func (pl Planned) refusal() error {
	if len(pl.Refused) == 0 {
		return nil
	}
	if pl.err != nil && len(pl.Refused) == 1 {
		return pl.err
	}
	return apperrors.Refuse(pl.status, strings.Join(pl.Refused, "; "))
}

// reserve takes need bytes of the disk with free bytes free for a move
// arriving here, on top of what the moves arriving now took; release
// gives them back. Refused when they don't fit with handover.Spare more.
func (m *Moves) reserve(need, free int64) (release func(), err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := handover.Room(need, free-m.promised); err != nil {
		if m.promised > 0 {
			err = fmt.Errorf("%w, with %s held for other handovers arriving here now", err, handover.Size(m.promised))
		}
		return nil, err
	}
	m.promised += need
	return func() { m.mu.Lock(); m.promised -= need; m.mu.Unlock() }, nil
}

// Plan says what moving another machine's agent here would do, and every
// reason it would be refused that can be known before: the other machine
// out of reach or refusing, a conversation over the caps, not enough free
// disk here, work not pushed (unless Force), no folder here or one an
// agent here works in, a conversation already here. Nothing moves, and
// nothing stops on the other machine.
func (m *Moves) Plan(ctx context.Context, c agenthandover.MoveHereCommand) (Planned, error) {
	p := m.parts()
	if p.Mover == nil || p.Files == nil || p.Remote == nil {
		return Planned{}, errNoMoves
	}
	if !strings.Contains(c.AgentID, "@") {
		return Planned{}, apperrors.Refuse(400, "that agent runs here already: name another machine's agent, as <id>@<tag>")
	}
	if c.Caller.FromMachine {
		return Planned{}, errGoesOn
	}
	var pl Planned
	refuse := func(status int, why string) {
		if len(pl.Refused) == 0 {
			pl.status = status
		}
		pl.Refused = append(pl.Refused, why)
	}
	if c.Folder != "" && !filepath.IsAbs(c.Folder) {
		return Planned{}, apperrors.Refuse(400, "the folder must be a full path")
	}
	dir, _, err := p.Mover.ArriveIn(c.Account)
	if err != nil {
		refuse(400, err.Error())
	}
	from, code, out, err := p.Remote(ctx, c.Caller, c.AgentID, "handover/plan", nil)
	pl.From = from
	var there handover.Plan
	switch {
	case err != nil:
		pl.err = err
		refuse(503, err.Error())
	case code != 200:
		refuse(code, from+": "+remoteError(out))
	case json.Unmarshal(out, &there) != nil:
		refuse(502, from+" sent a plan this machine can't read")
	default:
		pl.Files, pl.Bytes, pl.Estimate, pl.Work = there.Files, there.Bytes, there.Estimate, there.Work
		pl.Work.Unpushed = clean(pl.Work.Unpushed, "")
		if err := handover.Fits(there.Files, there.Bytes); err != nil {
			refuse(422, err.Error())
		}
		if pl.Work.Unpushed != "" && !c.Force {
			refuse(409, unpushed(pl.Work))
		}
		for _, why := range there.Refused {
			refuse(507, from+": "+clean(why, "it would refuse"))
		}
		if handover.ValidSession(there.SessionID) && p.Mover.HasSession(there.SessionID) {
			refuse(409, "an agent here holds this conversation already")
		}
	}
	pl.Folder = c.Folder
	if pl.Folder == "" && there.Project != "" && p.Folder != nil {
		pl.Folder = p.Folder(there.Project)
	}
	switch {
	case pl.Folder == "" && code == 200 && err == nil:
		refuse(400, clean(there.Project, "its project")+" has no folder here: give the folder here with --folder")
	case pl.Folder != "" && p.Mover.Busy(pl.Folder):
		refuse(409, "an agent here is working in "+pl.Folder+": stop it first, or give another folder")
	}
	if dir != "" {
		if free, ferr := p.Files.Free(dir); ferr == nil {
			pl.Free = free
			if code == 200 && err == nil {
				// The conversation unpacked and its archive beside it, on
				// top of what moves arriving now hold.
				m.mu.Lock()
				held := m.promised
				m.mu.Unlock()
				if rerr := handover.Room(handover.Needs(pl.Bytes, pl.Estimate), free-held); rerr != nil {
					why := rerr.Error()
					if held > 0 {
						why += ", with " + handover.Size(held) + " held for other handovers arriving here now"
					}
					refuse(507, why)
				}
			}
		}
	}
	return pl, nil
}

// Here moves another machine's agent to this one. The archive is fetched,
// checked and unpacked first; the folder's git changes only after the
// files are all in place; a move that fails after that takes them out
// again.
func (m *Moves) Here(ctx context.Context, c agenthandover.MoveHereCommand) (Moved, error) {
	p := m.parts()
	if p.Mover == nil || p.Files == nil || p.Remote == nil {
		return Moved{}, errNoMoves
	}
	if !strings.Contains(c.AgentID, "@") {
		return Moved{}, apperrors.Refuse(400, "that agent runs here already: name another machine's agent, as <id>@<tag>")
	}
	if c.Caller.FromMachine {
		return Moved{}, errGoesOn
	}
	if c.Folder == "" && !c.Yes {
		return Moved{}, apperrors.Refuse(400, "say which folder here it resumes in (folder), or confirm its project's folder here (yes)")
	}
	state := p.Mover
	busy := func(folder string) error {
		if !filepath.IsAbs(folder) {
			return apperrors.Refuse(400, "the folder must be a full path")
		}
		if state.Busy(folder) {
			return apperrors.Refuse(409, "an agent here is working in "+folder+": stop it first, or give another folder")
		}
		return nil
	}
	if c.Folder != "" {
		if err := busy(c.Folder); err != nil {
			return Moved{}, err
		}
	}
	// Everything that would refuse the move and can be known now refuses it
	// before the other machine stops anything.
	pl, err := m.Plan(ctx, c)
	if err != nil {
		return Moved{}, err
	}
	if err := pl.refusal(); err != nil {
		return Moved{}, err
	}
	dir, account, err := p.Mover.ArriveIn(c.Account)
	if err != nil {
		return Moved{}, apperrors.Refuse(400, err.Error())
	}
	step := m.stepper(c.AgentID)
	step(func(g *Progress) { g.From, g.Step, g.Total = pl.From, stepAsking, pl.Estimate })
	defer step(nil)
	body, _ := json.Marshal(map[string]bool{"force": c.Force, "archive": true})
	from, code, out, err := p.Remote(ctx, c.Caller, c.AgentID, "handover/export", body)
	if err != nil {
		return Moved{}, err
	}
	if code != 200 {
		return Moved{}, apperrors.Refuse(code, from+": "+remoteError(out))
	}
	// From here, a move that fails tells the other machine, which drops
	// its export and its archive; the agent stays on its deck under the
	// same id, ended and resumable.
	cancel := func() {
		b, _ := json.Marshal(map[string]bool{"cancel": true})
		_, _, _, _ = p.Remote(context.WithoutCancel(ctx), c.Caller, c.AgentID, "handover/done", b)
	}
	// What the refusal says of the agent there: it stays there, unless
	// that machine refused a call for the move. 410: its handover ended
	// there (taken off its deck, or resumed there), nothing to add. 409:
	// that machine no longer holds the move (it restarted, or the export
	// expired), so whether the agent is still there is for it to say.
	var refused atomic.Int32
	stays := func() string {
		switch refused.Load() {
		case 410:
			return ""
		case 409:
			return "; check agentctl ls on " + from + " for " + c.AgentID
		}
		return "; the agent stays on " + from + "'s deck as " + c.AgentID + ", ended: agentctl resume " + c.AgentID + " brings it back there"
	}
	var mf handover.Manifest
	if err := json.Unmarshal(out, &mf); err != nil {
		cancel()
		return Moved{}, apperrors.Refuse(502, from+" sent a move this machine can't read"+stays())
	}
	step(func(g *Progress) { g.Step = stepPacking })
	// The archive is being made there: ask again until it is ready.
	again, _ := json.Marshal(map[string]bool{"force": c.Force, "archive": true, "again": true})
	// Until the move ends, the other machine hears from this one at least
	// every keepAlive, so its export can't run out while this machine
	// unpacks or starts the agent (reads keep it while they run).
	alive, stopAlive := context.WithCancel(ctx)
	every := m.keepAlive
	defer stopAlive()
	go func() {
		for {
			select {
			case <-alive.Done():
				return
			case <-time.After(every):
				_, _, _, _ = p.Remote(alive, c.Caller, c.AgentID, "handover/export", again)
			}
		}
	}()
	for waited := time.Duration(0); mf.Packing; waited += packPoll {
		if waited >= packWait {
			cancel()
			return Moved{}, apperrors.Refuse(504, from+" took too long to pack the conversation"+stays())
		}
		select {
		case <-ctx.Done():
			cancel()
			return Moved{}, ctx.Err()
		case <-time.After(packPoll):
		}
		_, code, out, err := p.Remote(ctx, c.Caller, c.AgentID, "handover/export", again)
		if err == nil && code != 200 {
			err = errors.New(from + ": " + remoteError(out))
			refused.Store(int32(code))
		}
		mf = handover.Manifest{}
		if err == nil && json.Unmarshal(out, &mf) != nil {
			err = errors.New(from + " sent a move this machine can't read")
		}
		if err != nil {
			cancel()
			return Moved{}, apperrors.Refuse(502, err.Error()+stays())
		}
	}
	if err := handover.Check(mf); err != nil {
		cancel()
		return Moved{}, apperrors.Refuse(502, from+" sent a move this machine refuses: "+err.Error()+stays())
	}
	// The conversation unpacked and its archive beside it, held until this
	// move ends, so two moves arriving at once can't each pass alone.
	if free, err := p.Files.Free(dir); err == nil {
		release, err := m.reserve(mf.Bytes+mf.Archive.Size, free)
		if err != nil {
			cancel()
			return Moved{}, apperrors.Refuse(507, err.Error()+stays())
		}
		defer release()
	}
	folder := c.Folder
	if folder == "" && mf.Project != "" && p.Folder != nil {
		folder = p.Folder(mf.Project)
		if folder != "" {
			if err := busy(folder); err != nil {
				cancel()
				return Moved{}, err
			}
		}
	}
	if folder == "" {
		cancel()
		return Moved{}, apperrors.Refuse(400, fmt.Sprintf("%s has no folder here: give the folder here with --folder%s", clean(mf.Project, "its project"), stays()))
	}

	m.mu.Lock()
	if m.arriving[mf.SessionID] {
		m.mu.Unlock()
		cancel()
		return Moved{}, apperrors.Refuse(409, "this conversation is arriving here already"+stays())
	}
	m.arriving[mf.SessionID] = true
	m.mu.Unlock()
	defer func() { m.mu.Lock(); delete(m.arriving, mf.SessionID); m.mu.Unlock() }()

	here := state.HasSession(mf.SessionID)
	if here {
		cancel()
		return Moved{}, apperrors.Refuse(409, "an agent here holds this conversation already"+stays())
	}
	fb := p.Files
	write := p.Files.Write
	if p.Away != nil && p.Away.Was(mf.SessionID, from) { // only back from the machine it went to
		write = fb.WriteBack // moving back: this machine's old copy is set aside
	}
	fetch := func(off int64) ([]byte, error) {
		b, _ := json.Marshal(map[string]any{"archive": true, "offset": off, "max": handover.MaxChunk})
		_, code, out, err := p.Remote(ctx, c.Caller, c.AgentID, "handover/read", b)
		// 503: that machine sends as many parts as it can now (it limits
		// how many run at once); ask again after a short wait.
		for tries := 1; err == nil && code == 503 && tries < readTries; tries++ {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(readBusyWait):
			}
			_, code, out, err = p.Remote(ctx, c.Caller, c.AgentID, "handover/read", b)
		}
		if err != nil {
			return nil, err
		}
		if code != 200 {
			refused.Store(int32(code))
			return nil, errors.New(from + ": " + remoteError(out))
		}
		var ch Chunk
		if err := json.Unmarshal(out, &ch); err != nil || len(ch.Data) > handover.MaxChunk {
			return nil, errors.New(from + " sent a part this machine can't read")
		}
		got := off + int64(len(ch.Data))
		step(func(g *Progress) {
			g.Sent, g.Step = got, stepSending
			if got >= mf.Archive.Size {
				g.Step = stepUnpacking
			}
		})
		return ch.Data, nil
	}
	step(func(g *Progress) { g.Step, g.Total = stepSending, mf.Archive.Size })
	transcript, err := write(dir, folder, mf, fetch)
	if err != nil {
		cancel()
		return Moved{}, apperrors.Refuse(502, "the conversation didn't arrive ("+err.Error()+")"+stays())
	}
	undo := func() {
		_ = fb.Undo(dir, folder, mf.SessionID)
		cancel()
	}
	// From here until the agent runs, the folder's repository is this
	// handover's alone, and no agent of this deck may work in it.
	release, ok := p.Mover.Land(folder)
	if !ok {
		undo()
		return Moved{}, apperrors.Refuse(409, "another handover is putting an agent in "+folder+" now"+stays())
	}
	defer release()
	if state.Busy(folder) {
		undo()
		return Moved{}, apperrors.Refuse(409, "an agent here is working in "+folder+" now: stop it first, or give another folder"+stays())
	}
	step(func(g *Progress) { g.Step = stepStarting })
	work := ""
	if p.Work != nil {
		// Checked again before each git run: git stops if an agent got in.
		work = p.Work.Sync(handover.WithBusy(ctx, func() bool { return state.Busy(folder) }), folder, mf.Work, from)
	}
	id, err := p.Mover.Arrive(controller.Arriving{SessionID: mf.SessionID, Transcript: transcript, Account: account, Cwd: folder,
		Title: clean(mf.Title, ""), AITitle: clean(mf.AITitle, ""), LastPrompt: clean(mf.LastPrompt, "")})
	if err != nil {
		undo()
		return Moved{}, apperrors.Refuse(500, "Claude didn't start on the conversation here ("+err.Error()+"), so its files here were taken out again"+stays())
	}
	_ = fb.Keep(dir, folder, mf.SessionID)
	if p.Away != nil {
		p.Away.Clear(mf.SessionID)
	}
	res := Moved{ID: id, From: from, Work: work}
	done, _ := json.Marshal(map[string]string{"to": "", "id": id})
	if _, code, out, err := p.Remote(ctx, c.Caller, c.AgentID, "handover/done", done); err != nil || code >= 300 {
		why := remoteError(out)
		if err != nil {
			why = err.Error()
		}
		res.Left = "it still shows on " + from + ", ended (" + why + "): dismiss it there"
	}
	return res, nil
}

// remoteError is the error another machine answered, cleaned to print.
func remoteError(out []byte) string {
	var e struct{ Error string }
	_ = json.Unmarshal(out, &e)
	if s := clean(e.Error, ""); s != "" {
		return s
	}
	return "it didn't say why"
}

// clean is words from another machine made safe to show (no control
// characters, at most 512 bytes); or else when that leaves nothing.
func clean(s, or string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r >= 0x80 && r <= 0x9f || r == 0xfffd {
			continue
		}
		if b.Len()+len(string(r)) > 512 {
			break
		}
		b.WriteRune(r)
	}
	if b.Len() == 0 {
		return or
	}
	return b.String()
}
