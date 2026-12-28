package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/herdr"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/term"
)

// herdrWatch mirrors agents running in herdr's panes onto the board: status
// from herdr (it reads their screens), numbers from a Claude agent's
// transcript, and focus / answer / interrupt through herdr's panes.
type herdrWatch struct {
	mu     sync.Mutex
	dial   func(socket string) herdrAPI // herdr.Client; a fake in tests
	hidden map[string]int64             // agent id -> its state_change_seq when you hid it
	// machines are the herdr machines read through the herdr CLI, by
	// profile id ("herdrMachines": true; herdrmachines.go).
	machines map[string]*herdrMachine
}

// herdrAPI is what the deck asks of one herdr session.
type herdrAPI interface {
	Read() (herdr.Snapshot, error)
	PID(pane string) int
	Screen(pane string) (string, error)
	SendText(pane, text string) error
	SendKeys(pane string, keys ...string) error
	Focus(pane string) error
}

func herdrAgentID(socket, terminal string) string {
	sum := sha256.Sum256([]byte("herdr:" + socket + ":" + terminal))
	return "h" + hex.EncodeToString(sum[:])[:5]
}

// WatchHerdr polls every running herdr session every 2 seconds (no-op with
// "herdr": false in config.json), and with "herdrMachines": true the
// machines saved in herdr too, through the herdr CLI (herdrmachines.go).
func (d *Daemon) WatchHerdr(ctx context.Context) {
	if d.Isolated { // a test deck: never other apps' sessions
		return
	}
	if d.Cfg.Herdr != nil && !*d.Cfg.Herdr {
		return
	}
	if d.herdrMachinesOn() {
		var wg sync.WaitGroup
		wg.Add(1)
		go func() { defer wg.Done(); d.watchHerdrMachines(ctx) }()
		defer wg.Wait()
	}
	logged := map[string]string{}
	for {
		snaps := map[string]herdr.Snapshot{}
		for _, sock := range herdr.Sockets() {
			snap, err := d.herdrClient(sock).Read()
			if err != nil {
				// A socket left behind by a stopped server is normal.
				if !stale(err) && logged[sock] != err.Error() {
					log.Printf("herdr: %v", err)
				}
				logged[sock] = err.Error()
				continue
			}
			delete(logged, sock)
			snaps[sock] = snap
		}
		d.syncHerdrAll(snaps, d.herdrRemote(time.Now()))
		if !wait(ctx, 2*time.Second) {
			return
		}
	}
}

func stale(err error) bool {
	return errors.Is(err, os.ErrNotExist) || strings.Contains(err.Error(), "connection refused")
}

func (d *Daemon) herdrClient(socket string) herdrAPI {
	d.herdr.mu.Lock()
	defer d.herdr.mu.Unlock()
	if d.herdr.dial != nil {
		return d.herdr.dial(socket)
	}
	if id, ok := herdr.MachineOf(socket); ok {
		return herdr.CLIClient{Bin: herdr.Bin(), Machine: id}
	}
	return herdr.Client{Socket: socket}
}

type herdrRow struct {
	socket  string
	a       herdr.Agent
	label   string // its workspace's label
	machine string // the herdr machine's label; "" for this computer's herdr
	// screen is the agent's screen read with its machine's snapshot, for a
	// new question (herdr machines only).
	screen string
}

// syncHerdr puts the agents of every running herdr session (socket ->
// snapshot) on the board, and takes off the ones that are gone.
func (d *Daemon) syncHerdr(snaps map[string]herdr.Snapshot) { d.syncHerdrAll(snaps, nil) }

// syncHerdrAll is syncHerdr with the herdr machines' agents too (remote,
// by herdr.MachineSocket).
func (d *Daemon) syncHerdrAll(snaps map[string]herdr.Snapshot, remote map[string]herdrRemoteSnap) {
	d.herdr.mu.Lock()
	hidden := d.herdr.hidden
	d.herdr.mu.Unlock()
	want := map[string]herdrRow{}
	add := func(sock string, snap herdr.Snapshot, machine string, screens map[string]string) {
		labels := map[string]string{}
		for _, w := range snap.Workspaces {
			labels[w.ID] = w.Label
		}
		for _, a := range snap.Agents {
			if a.Agent == "" {
				continue
			}
			id := herdrAgentID(sock, a.TerminalID)
			if h, ok := hidden[id]; ok && h >= a.StateChangeSeq {
				continue
			}
			want[id] = herdrRow{socket: sock, a: a, label: labels[a.WorkspaceID], machine: machine, screen: screens[a.PaneID]}
		}
	}
	for sock, snap := range snaps {
		add(sock, snap, "", nil)
	}
	for sock, r := range remote {
		add(sock, r.snap, r.label, r.screens)
	}
	for _, e := range d.Store.Entries() {
		if e.HerdrPane != "" {
			if _, ok := want[e.A.ID]; !ok {
				d.Store.Remove(e.A.ID)
			}
		}
	}
	for id, r := range want {
		dir := r.a.Dir()
		if _, ok := d.Store.Get(id); !ok {
			e := &sessions.Entry{External: true, Session: sessions.Herdr(r.socket, r.a.PaneID)}
			e.A = model.Agent{ID: id, Tool: herdrTool(r.a.Agent), External: true, App: "herdr", Status: model.Idle,
				Title: herdrTitle(r), Cwd: dir, Folder: filepath.Base(dir)}
			d.Store.Add(e)
		}
		cur, _ := d.Store.Get(id)
		session := claude.Live{}
		if cur.A.Tool == "claude" && r.machine == "" { // a herdr machine's transcript is on that machine
			session = d.herdrSession(r)
		}
		// A new question: its options are on the agent's screen. Read it
		// outside the store's lock (a herdr machine's came with its read).
		var screen string
		if r.a.Status == "blocked" && cur.HerdrTurn != r.a.StateChangeSeq {
			if r.machine != "" {
				screen = r.screen
			} else {
				screen, _ = d.herdrClient(r.socket).Screen(r.a.PaneID)
			}
		}
		// The transcript too, as it will be once the session is set below.
		path, tail := cur.Transcript, cur.TranscriptTail
		if session.SessionID != "" && cur.SessionID != session.SessionID {
			path, tail = session.Transcript, sessions.TranscriptTail{}
		}
		rep := herdr.Report{Agent: r.a, Title: herdrTitle(r), SessionID: session.SessionID,
			Transcript: session.Transcript, Screen: screen}
		if path != "" && cur.A.Tool == "claude" {
			rep.Tail = d.source().Read(path, tail)
			_, rep.Tool = claude.TranscriptTurn(path, 10*time.Minute)
		}
		d.Store.Update(id, rep.Apply)
	}
}

// herdrSession is the Claude session running in an agent's pane: the one
// herdr's own Claude hook reported, else the one Claude Code lists for the
// pane's process (which follows /clear to the new session).
func (d *Daemon) herdrSession(r herdrRow) claude.Live {
	sid := ""
	if s := r.a.Session; s != nil && s.Kind == "id" {
		sid = s.Value
	}
	d.live.mu.Lock()
	reported := d.live.reported
	d.live.mu.Unlock()
	pid := 0
	if sid == "" {
		pid = d.herdrClient(r.socket).PID(r.a.PaneID)
	}
	for _, l := range reported {
		if sid != "" && l.SessionID == sid || pid != 0 && l.PID == pid {
			return l
		}
	}
	return claude.Live{}
}

func herdrTool(agent string) string {
	if agent == "" {
		return "claude"
	}
	return strings.ToLower(agent)
}

// herdrTitle is the agent's title: its name in herdr, else its workspace's
// label, else its folder; with the herdr machine's label after it, for an
// agent on a herdr machine ("review · Build machine").
func herdrTitle(r herdrRow) string {
	t := filepath.Base(r.a.Dir())
	switch {
	case r.a.Name != "":
		t = r.a.Name
	case r.label != "":
		t = r.label
	}
	if r.machine != "" {
		t += " · " + r.machine
	}
	return t
}

// ---- actions --------------------------------------------------------------

// herdrRaise brings up the terminal tab herdr runs in, once herdr shows the
// agent's pane.
func (d *Daemon) herdrRaise(e sessions.Entry) error {
	if _, ok := herdr.MachineOf(e.HerdrSocket); ok {
		// It runs on another machine: herdr shows it there; no tab here to raise.
		log.Printf("focus %s (herdr machine %s): shown in herdr there", e.A.ID, d.herdrMachineLabel(e.HerdrSocket))
		return nil
	}
	ttys := herdr.ClientTTYs(herdr.SessionName(e.HerdrSocket))
	if len(ttys) == 0 {
		return errors.New("herdr isn't open in a terminal: run herdr to see it")
	}
	how := "tab selected"
	if err := d.iterm.selectTTY(ttys[0]); err != nil {
		how = "window only (" + err.Error() + ")"
	}
	if err := term.StealFocus(ttys[0]); err != nil {
		return err
	}
	log.Printf("focus %s (herdr): %s", e.A.ID, how)
	return nil
}

// herdrHide keeps a herdr agent off the board until its state changes.
func (d *Daemon) herdrHide(e sessions.Entry) {
	seq := int64(1 << 62)
	if _, ok := herdr.MachineOf(e.HerdrSocket); ok {
		// A herdr machine: its last read, not another SSH round trip.
		if a, ok := d.herdrRemoteAgent(e.HerdrSocket, e.HerdrPane); ok {
			seq = a.StateChangeSeq
		}
	} else if snap, err := d.herdrClient(e.HerdrSocket).Read(); err == nil {
		for _, a := range snap.Agents {
			if a.PaneID == e.HerdrPane {
				seq = a.StateChangeSeq
			}
		}
	}
	d.herdr.mu.Lock()
	if d.herdr.hidden == nil {
		d.herdr.hidden = map[string]int64{}
	}
	d.herdr.hidden[e.A.ID] = seq
	d.herdr.mu.Unlock()
	d.Store.Remove(e.A.ID)
}
