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
//     resumable, so a move that fails loses nothing.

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
	Now     func() time.Time
}

// SessionFiles reads and writes conversations' files (sessionfiles).
type SessionFiles interface {
	List(dir, transcript, session string) ([]handover.File, error)
	Read(dir, transcript string, f handover.File, off int64) ([]byte, error)
	Write(dir, cwd string, m handover.Manifest, fetch func(i int, off int64) ([]byte, error)) (string, error)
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
}

type exported struct {
	dir, transcript string
	files           []handover.File
	until           time.Time
}

// exportFor is how long a conversation stays readable after its export.
const exportFor = 10 * time.Minute

// NewMoves is the moves over the parts parts gives when one runs.
func NewMoves(parts func() MoveParts) *Moves {
	return &Moves{parts: parts, exported: map[string]exported{}}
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

// Export: the agent leaves this machine (move/export).
func (m *Moves) Export(ctx context.Context, c agenthandover.ExportCommand) (handover.Manifest, error) {
	p := m.parts()
	if p.Mover == nil || p.Files == nil {
		return handover.Manifest{}, errNoMoves
	}
	if !c.Caller.FromMachine {
		return handover.Manifest{}, apperrors.Refuse(403, "only another machine of the workspace asks for this")
	}
	l, err := p.Mover.Leaving(c.AgentID)
	if err != nil {
		return handover.Manifest{}, err
	}
	var w handover.Work
	if p.Work != nil {
		if w, err = p.Work.State(ctx, l.Cwd); err != nil {
			return handover.Manifest{}, apperrors.Refuse(409, "git can't say where its work stands: "+err.Error())
		}
	}
	if w.Unpushed != "" && !c.Force {
		return handover.Manifest{}, apperrors.Refuse(409, "its work isn't all pushed ("+w.Unpushed+"): commit and push it first, or move it with --force and leave that work behind")
	}
	if _, err := p.Files.List(l.ProjectsDir, l.Transcript, l.SessionID); err != nil {
		return handover.Manifest{}, apperrors.Refuse(422, err.Error())
	}
	if err := p.Mover.StopForMove(c.AgentID); err != nil {
		return handover.Manifest{}, err
	}
	files, err := p.Files.List(l.ProjectsDir, l.Transcript, l.SessionID) // again: its last lines are in now
	if err != nil {
		return handover.Manifest{}, apperrors.Refuse(422, err.Error())
	}
	mf := handover.Manifest{SessionID: l.SessionID, Title: l.Title, AITitle: l.AITitle, LastPrompt: l.LastPrompt,
		Folder: filepath.Base(l.Cwd), Work: w, Files: files}
	if p.Project != nil {
		mf.Project = p.Project(l.Cwd)
	}
	m.mu.Lock()
	m.exported[c.AgentID] = exported{dir: l.ProjectsDir, transcript: l.Transcript, files: files, until: m.now().Add(exportFor)}
	m.mu.Unlock()
	return mf, nil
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
	m.mu.Lock()
	x, ok := m.exported[c.AgentID]
	m.mu.Unlock()
	if now := m.now(); !ok || !now.IsZero() && now.After(x.until) {
		return Chunk{}, apperrors.Refuse(409, "this agent isn't being moved now")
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
	m.mu.Lock()
	_, ok := m.exported[c.AgentID]
	delete(m.exported, c.AgentID)
	m.mu.Unlock()
	if !ok {
		return struct{}{}, apperrors.Refuse(409, "this agent isn't being moved now")
	}
	dis, ok := p.Mover.(interface{ Dismiss(string) error })
	if !ok {
		return struct{}{}, nil
	}
	return struct{}{}, dis.Dismiss(c.AgentID)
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

// Here moves another machine's agent to this one.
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
	var mf handover.Manifest
	if err := json.Unmarshal(out, &mf); err != nil {
		return Moved{}, apperrors.Refuse(502, from+" sent a move this machine can't read")
	}
	if err := handover.Check(mf); err != nil {
		return Moved{}, apperrors.Refuse(502, from+" sent a move this machine refuses: "+err.Error())
	}
	folder := c.Folder
	if folder == "" && mf.Project != "" && p.Folder != nil {
		folder = p.Folder(mf.Project)
	}
	if folder == "" {
		return Moved{}, apperrors.Refuse(400, fmt.Sprintf("%s has no folder of %s here: give the folder here with --folder (the agent stays ended on %s, resumable)",
			clean(mf.Project, "its project"), clean(mf.Project, "its project"), from))
	}
	if !filepath.IsAbs(folder) {
		return Moved{}, apperrors.Refuse(400, "the folder must be a full path")
	}
	work := ""
	if p.Work != nil {
		work = p.Work.Sync(ctx, folder, mf.Work, from)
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
	transcript, err := p.Files.Write(dir, folder, mf, fetch)
	if err != nil {
		return Moved{}, apperrors.Refuse(502, "the conversation didn't arrive ("+err.Error()+"); the agent stays ended on "+from+", resumable")
	}
	id, err := p.Mover.Arrive(controller.Arriving{SessionID: mf.SessionID, Transcript: transcript, Account: account, Cwd: folder,
		Title: clean(mf.Title, ""), AITitle: clean(mf.AITitle, ""), LastPrompt: clean(mf.LastPrompt, "")})
	if err != nil {
		return Moved{}, apperrors.Refuse(500, "the conversation is here, but Claude didn't start on it ("+err.Error()+"); the agent stays ended on "+from+", resumable")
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
