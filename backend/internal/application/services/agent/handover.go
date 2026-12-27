package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agenthandover"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

// Moving a Claude agent between the machines of a workspace (domain/handover).
// The move is asked on the machine the agent goes to (MoveHere); every
// call between the two is direct, over the node link, with who asked and
// their scope (admin on both), so it never goes on to a third machine.
//
//  1. move/export: the machine the agent leaves checks it (a Claude agent
//     it started), refuses while its work isn't pushed (unless forced),
//     stops its Claude and gives the conversation's manifest;
//  2. move/read: the files, a part at a time, by their place in that
//     manifest, never by a path the other machine names;
//  3. the conversation is written into this machine's Claude account and
//     the folder put on the agent's commit through git;
//  4. the agent resumes here as a new agent, and move/done takes it off
//     the machine it left. Until then it stays there, ended and
//     resumable: a move that fails takes the files it wrote here out
//     again and tells the other machine (move/done with cancel), which
//     drops the export. Work that wasn't pushed stays on the machine it
//     left (and moves only with --force).
//
// An export is the asking machine's alone: only it reads the files and
// finishes it, one at a time per agent, and only while the agent is still
// ended there (resumed or restarted, the export is gone). A session that
// is on this machine already isn't written over, except an agent moving
// back: this machine handed that session away earlier (Away), and no agent
// here holds it now; its old copy is set aside and put back if the move
// fails.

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
	Now  func() time.Time
}

// HandedAway is the sessions this machine handed over, and the machine
// each went to, kept on this machine.
type HandedAway interface {
	Mark(session, machine string)
	Was(session, machine string) bool
	Clear(session string)
}

// SessionFiles reads and writes conversations' files (sessionfiles).
type SessionFiles interface {
	List(dir, transcript, session string) ([]handover.File, error)
	Read(dir, transcript string, f handover.File, off int64) ([]byte, error)
	// Write refuses a session that is here already.
	Write(dir, cwd string, m handover.Manifest, fetch func(i int, off int64) ([]byte, error)) (string, error)
	// WriteBack writes over a copy of the session here, set aside first
	// (an agent moving back); Undo takes a written conversation out again
	// and puts a copy set aside back; Keep drops the copy set aside.
	WriteBack(dir, cwd string, m handover.Manifest, fetch func(i int, off int64) ([]byte, error)) (string, error)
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
	exported map[string]exported
	arriving map[string]bool // sessions being written here now
	folders  map[string]bool // folder keys (Mover.FolderKey) a handover is putting an agent in now
}

type exported struct {
	by              string // the machine that asked for it: only it reads and finishes it
	session         string
	dir, transcript string
	files           []handover.File
	until           time.Time
	ready           bool // false while Export still runs
}

// exportFor is how long a conversation stays readable after its export.
const exportFor = 10 * time.Minute

// NewMoves is the moves over the parts parts gives when one runs.
func NewMoves(parts func() MoveParts) *Moves {
	return &Moves{parts: parts, exported: map[string]exported{}, arriving: map[string]bool{}, folders: map[string]bool{}}
}

// RegisterMoveCalls puts the calls another machine sends on b (export,
// read, done).
func RegisterMoveCalls(b *bus.Bus, m *Moves) {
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
		return mv.Here(ctx, c)
	})
}

var errNoMoves = apperrors.Refuse(501, "moving agents between machines isn't available here (no workspace)")

func (m *Moves) now() time.Time {
	if p := m.parts(); p.Now != nil {
		return p.Now()
	}
	return time.Time{} // no clock: an export is readable until it is done
}

// stillEnded: agent id hasn't been resumed or restarted here.
func stillEnded(p MoveParts, id string) bool { return p.Mover.StillEnded(id) }

// live is the export of agent id, while it holds: not past its time and
// the agent still ended (else it is dropped).
func (m *Moves) live(p MoveParts, id string) (exported, bool) {
	m.mu.Lock()
	x, ok := m.exported[id]
	m.mu.Unlock()
	if !ok {
		return x, false
	}
	if now := m.now(); !now.IsZero() && now.After(x.until) || x.ready && !stillEnded(p, id) {
		m.drop(id, x)
		return x, false
	}
	return x, true
}

// drop forgets the export x of agent id, unless another took its place.
func (m *Moves) drop(id string, x exported) {
	m.mu.Lock()
	if y, ok := m.exported[id]; ok && y.by == x.by && y.until.Equal(x.until) {
		delete(m.exported, id)
	}
	m.mu.Unlock()
}

var errNotMoving = apperrors.Refuse(409, "this agent isn't being handed over to this machine now")

// Export: the agent leaves this machine (move/export).
func (m *Moves) Export(ctx context.Context, c agenthandover.ExportCommand) (handover.Manifest, error) {
	p := m.parts()
	if p.Mover == nil || p.Files == nil {
		return handover.Manifest{}, errNoMoves
	}
	if !c.Caller.FromMachine || c.Caller.Name == "" {
		return handover.Manifest{}, apperrors.Refuse(403, "only another machine of the workspace asks for this")
	}
	if x, ok := m.live(p, c.AgentID); ok {
		return handover.Manifest{}, apperrors.Refuse(409, "this agent is being handed over to "+x.by+" already")
	}
	// The export is held from now, so a second one waits its turn.
	hold := exported{by: c.Caller.Name, until: m.now().Add(exportFor)}
	m.mu.Lock()
	if _, ok := m.exported[c.AgentID]; ok {
		m.mu.Unlock()
		return handover.Manifest{}, apperrors.Refuse(409, "this agent is being handed over already")
	}
	m.exported[c.AgentID] = hold
	m.mu.Unlock()
	mf, x, err := m.export(ctx, p, c)
	if err != nil {
		m.drop(c.AgentID, hold)
		return handover.Manifest{}, err
	}
	m.mu.Lock()
	m.exported[c.AgentID] = x
	m.mu.Unlock()
	return mf, nil
}

// export checks and stops the agent and lists its conversation.
func (m *Moves) export(ctx context.Context, p MoveParts, c agenthandover.ExportCommand) (handover.Manifest, exported, error) {
	l, err := p.Mover.Leaving(c.AgentID)
	if err != nil {
		return handover.Manifest{}, exported{}, err
	}
	var w handover.Work
	if p.Work != nil {
		if w, err = p.Work.State(ctx, l.Cwd); err != nil {
			return handover.Manifest{}, exported{}, apperrors.Refuse(409, "git can't say where its work stands: "+err.Error())
		}
	}
	if w.Unpushed != "" && !c.Force {
		return handover.Manifest{}, exported{}, apperrors.Refuse(409, "its work isn't all pushed ("+w.Unpushed+"): commit and push it first, or move it with --force and leave that work behind")
	}
	if _, err := p.Files.List(l.ProjectsDir, l.Transcript, l.SessionID); err != nil {
		return handover.Manifest{}, exported{}, apperrors.Refuse(422, err.Error())
	}
	if err := p.Mover.StopForMove(c.AgentID); err != nil {
		return handover.Manifest{}, exported{}, err
	}
	files, err := p.Files.List(l.ProjectsDir, l.Transcript, l.SessionID) // again: its last lines are in now
	if err != nil {
		return handover.Manifest{}, exported{}, apperrors.Refuse(422, err.Error())
	}
	mf := handover.Manifest{SessionID: l.SessionID, Title: l.Title, AITitle: l.AITitle, LastPrompt: l.LastPrompt,
		Folder: filepath.Base(l.Cwd), Work: w, Files: files}
	if p.Project != nil {
		mf.Project = p.Project(l.Cwd)
	}
	return mf, exported{by: c.Caller.Name, session: l.SessionID, dir: l.ProjectsDir, transcript: l.Transcript, files: files,
		until: m.now().Add(exportFor), ready: true}, nil
}

// Chunk is a part of a file: its bytes, base64 in JSON.
type Chunk struct {
	Data []byte `json:"data"`
}

// Read is a part of a file of an agent exported in the last minutes
// (move/read).
func (m *Moves) Read(_ context.Context, c agenthandover.ReadCommand) (Chunk, error) {
	p := m.parts()
	if p.Files == nil || !c.Caller.FromMachine {
		return Chunk{}, errNoMoves
	}
	x, ok := m.live(p, c.AgentID)
	if !ok || !x.ready || x.by != c.Caller.Name {
		return Chunk{}, errNotMoving
	}
	if c.File < 0 || c.File >= len(x.files) {
		return Chunk{}, apperrors.Refuse(400, "no such file in the move")
	}
	b, err := p.Files.Read(x.dir, x.transcript, x.files[c.File], c.Offset)
	if err != nil {
		return Chunk{}, apperrors.Refuse(422, err.Error())
	}
	return Chunk{Data: b}, nil
}

// Done takes a moved agent off this machine's deck (move/done).
func (m *Moves) Done(_ context.Context, c agenthandover.DoneCommand) (struct{}, error) {
	p := m.parts()
	if p.Mover == nil || !c.Caller.FromMachine {
		return struct{}{}, errNoMoves
	}
	x, ok := m.live(p, c.AgentID)
	if !ok || !x.ready || x.by != c.Caller.Name {
		return struct{}{}, errNotMoving
	}
	m.drop(c.AgentID, x)
	if c.Cancel {
		return struct{}{}, nil
	}
	if p.Away != nil {
		p.Away.Mark(x.session, x.by)
	}
	return struct{}{}, p.Mover.Dismiss(c.AgentID)
}

// Moved is a move's answer: the agent's id here, the machine it left,
// and what happened to its folder (git).
type Moved struct {
	ID   string `json:"id"`
	From string `json:"from"`
	Work string `json:"work"`
	// Left is set when the machine it left couldn't take it off its deck:
	// it shows there ended, and dismissing it there is safe.
	Left string `json:"left,omitempty"`
}

// Lines: none here; the HTTP adapter writes the call's line.
func (Moved) Lines() []bus.Line { return nil }

// Here moves another machine's agent to this one. The files are fetched
// and checked first; the folder's git changes only after they are all in
// place; a move that fails after that takes them out again.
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
	dir, account, err := p.Mover.ArriveIn(c.Account)
	if err != nil {
		return Moved{}, apperrors.Refuse(400, err.Error())
	}
	body, _ := json.Marshal(map[string]bool{"force": c.Force})
	from, code, out, err := p.Remote(ctx, c.Caller, c.AgentID, "handover/export", body)
	if err != nil {
		return Moved{}, err
	}
	if code != 200 {
		return Moved{}, apperrors.Refuse(code, from+": "+remoteError(out))
	}
	// From here, a move that fails tells the other machine, which drops
	// its export; the agent stays there, ended and resumable.
	cancel := func() {
		b, _ := json.Marshal(map[string]bool{"cancel": true})
		_, _, _, _ = p.Remote(context.WithoutCancel(ctx), c.Caller, c.AgentID, "handover/done", b)
	}
	stays := "; the agent stays ended on " + from + ", resumable"
	var mf handover.Manifest
	if err := json.Unmarshal(out, &mf); err != nil {
		cancel()
		return Moved{}, apperrors.Refuse(502, from+" sent a move this machine can't read"+stays)
	}
	if err := handover.Check(mf); err != nil {
		cancel()
		return Moved{}, apperrors.Refuse(502, from+" sent a move this machine refuses: "+err.Error()+stays)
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
		return Moved{}, apperrors.Refuse(400, fmt.Sprintf("%s has no folder here: give the folder here with --folder%s", clean(mf.Project, "its project"), stays))
	}

	m.mu.Lock()
	if m.arriving[mf.SessionID] {
		m.mu.Unlock()
		cancel()
		return Moved{}, apperrors.Refuse(409, "this conversation is arriving here already"+stays)
	}
	m.arriving[mf.SessionID] = true
	m.mu.Unlock()
	defer func() { m.mu.Lock(); delete(m.arriving, mf.SessionID); m.mu.Unlock() }()

	here := state.HasSession(mf.SessionID)
	if here {
		cancel()
		return Moved{}, apperrors.Refuse(409, "an agent here holds this conversation already"+stays)
	}
	fb := p.Files
	write := p.Files.Write
	if p.Away != nil && p.Away.Was(mf.SessionID, from) { // only back from the machine it went to
		write = fb.WriteBack // moving back: this machine's old copy is set aside
	}
	fetch := func(i int, off int64) ([]byte, error) {
		b, _ := json.Marshal(map[string]any{"file": i, "offset": off})
		_, code, out, err := p.Remote(ctx, c.Caller, c.AgentID, "handover/read", b)
		if err != nil {
			return nil, err
		}
		if code != 200 {
			return nil, errors.New(from + ": " + remoteError(out))
		}
		var ch Chunk
		if err := json.Unmarshal(out, &ch); err != nil || len(ch.Data) > handover.Chunk {
			return nil, errors.New(from + " sent a part this machine can't read")
		}
		return ch.Data, nil
	}
	transcript, err := write(dir, folder, mf, fetch)
	if err != nil {
		cancel()
		return Moved{}, apperrors.Refuse(502, "the conversation didn't arrive ("+err.Error()+")"+stays)
	}
	undo := func() {
		_ = fb.Undo(dir, folder, mf.SessionID)
		cancel()
	}
	// From here until the agent runs, the folder's repository is this
	// handover's alone, and no agent of this deck may work in it.
	key := p.Mover.FolderKey(folder)
	m.mu.Lock()
	if m.folders[key] {
		m.mu.Unlock()
		undo()
		return Moved{}, apperrors.Refuse(409, "another handover is putting an agent in "+folder+" now"+stays)
	}
	m.folders[key] = true
	m.mu.Unlock()
	defer func() { m.mu.Lock(); delete(m.folders, key); m.mu.Unlock() }()
	if state.Busy(folder) {
		undo()
		return Moved{}, apperrors.Refuse(409, "an agent here is working in "+folder+" now: stop it first, or give another folder"+stays)
	}
	work := ""
	if p.Work != nil {
		work = p.Work.Sync(ctx, folder, mf.Work, from)
	}
	id, err := p.Mover.Arrive(controller.Arriving{SessionID: mf.SessionID, Transcript: transcript, Account: account, Cwd: folder,
		Title: clean(mf.Title, ""), AITitle: clean(mf.AITitle, ""), LastPrompt: clean(mf.LastPrompt, "")})
	if err != nil {
		undo()
		return Moved{}, apperrors.Refuse(500, "Claude didn't start on the conversation here ("+err.Error()+"), so its files here were taken out again"+stays)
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
