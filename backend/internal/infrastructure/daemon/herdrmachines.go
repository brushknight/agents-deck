package daemon

import (
	"context"
	"log"
	"sort"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/herdr"
)

// herdr machines: the SSH machines you added to herdr (herdr machine add).
// herdr's socket API shows only its own server's panes, so the agents on
// those machines are read through the local herdr CLI, `herdr --machine
// <id> api snapshot`, which goes over herdr's own SSH. Off unless
// config.json has "herdrMachines": true; never on a test deck.

// How often, tunable for tests: the machine list is read again every
// herdrMachinesEvery; each machine is read every herdrMachineEvery (an SSH
// round trip each time); after a failed read it waits herdrMachineBackoff;
// its agents stay herdrMachineWindow after its last good read.
var (
	herdrMachinesEvery  = 30 * time.Second
	herdrMachineEvery   = 5 * time.Second
	herdrMachineBackoff = 30 * time.Second
	herdrMachineWindow  = 30 * time.Second
)

// herdrMachine is what the deck knows of one herdr machine.
type herdrMachine struct {
	label   string
	snap    herdr.Snapshot
	okAt    time.Time // the last good read
	err     string    // the last read's error; "" after a good one
	checked time.Time // the last read
	next    time.Time // no read before
	// screens are the visible screens of its blocked agents (pane ->
	// screen), read once per question (seqs: terminal -> its
	// state_change_seq then): a question's options are on the screen.
	screens map[string]string
	seqs    map[string]int64
}

// herdrMachinesOn: config.json turns herdr machines on, herdr is on, and
// this isn't a test deck.
func (d *Daemon) herdrMachinesOn() bool {
	if d.Isolated || d.Cfg.Herdr != nil && !*d.Cfg.Herdr {
		return false
	}
	return d.Cfg.HerdrMachines != nil && *d.Cfg.HerdrMachines
}

// watchHerdrMachines reads herdr's machine list and each enabled machine's
// server, in turn, until ctx ends. WatchHerdr puts what it read on the
// board (herdrRemote).
func (d *Daemon) watchHerdrMachines(ctx context.Context) {
	var listed time.Time
	var bin, listErr string
	for {
		now := time.Now()
		if listed.IsZero() || now.Sub(listed) >= herdrMachinesEvery {
			listed = now
			bin = herdr.Bin()
			ms, err := herdr.Machines(ctx, bin)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				if err.Error() != listErr {
					log.Printf("herdr machines: %v", err)
				}
				listErr = err.Error()
			} else {
				if listErr != "" {
					log.Printf("herdr machines: herdr's machine list read again")
				}
				listErr = ""
				d.setHerdrMachines(ms)
			}
		}
		var wg sync.WaitGroup
		for _, id := range d.herdrMachinesDue(now) {
			wg.Add(1)
			go func(id string) {
				defer wg.Done()
				d.readHerdrMachine(ctx, bin, id)
			}(id)
		}
		wg.Wait()
		if !wait(ctx, herdrMachineEvery) {
			return
		}
	}
}

// setHerdrMachines keeps the enabled machines herdr lists, with their
// labels; a machine removed or disabled in herdr goes, with its agents.
func (d *Daemon) setHerdrMachines(ms []herdr.Machine) {
	d.herdr.mu.Lock()
	defer d.herdr.mu.Unlock()
	keep := map[string]*herdrMachine{}
	for _, m := range ms {
		x := d.herdr.machines[m.ID]
		if x == nil {
			x = &herdrMachine{}
		}
		x.label = m.Label
		keep[m.ID] = x
	}
	d.herdr.machines = keep
}

// herdrMachinesDue are the machines to read now.
func (d *Daemon) herdrMachinesDue(now time.Time) []string {
	d.herdr.mu.Lock()
	defer d.herdr.mu.Unlock()
	var ids []string
	for id, x := range d.herdr.machines {
		if !now.Before(x.next) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// readHerdrMachine reads one machine's server, and the screens of its
// agents with a new question. A failure is logged when it differs from the
// last one; a good read after failures is logged once. When ctx ends, the
// herdr call under way is killed and nothing is kept.
func (d *Daemon) readHerdrMachine(ctx context.Context, bin, id string) {
	c := herdr.CLIClient{Bin: bin, Machine: id, Ctx: ctx}
	snap, err := c.Read()
	if ctx.Err() != nil {
		return // the service stops: not the machine's failure
	}
	now := time.Now()
	d.herdr.mu.Lock()
	x := d.herdr.machines[id]
	if x == nil { // gone from herdr's list meanwhile
		d.herdr.mu.Unlock()
		return
	}
	label := x.label
	x.checked = now
	if err != nil {
		changed := x.err != err.Error()
		x.err, x.next = err.Error(), now.Add(herdrMachineBackoff)
		d.herdr.mu.Unlock()
		if changed {
			log.Printf("herdr machine %s: %v (trying again in %s)", label, err, herdrMachineBackoff)
		}
		return
	}
	recovered := x.err != ""
	oldSeqs, oldScreens := x.seqs, x.screens
	d.herdr.mu.Unlock()
	if recovered {
		log.Printf("herdr machine %s: reachable again", label)
	}
	screens, seqs := map[string]string{}, map[string]int64{}
	for _, a := range snap.Agents {
		if ctx.Err() != nil {
			return
		}
		if a.Status != "blocked" {
			continue
		}
		if s, ok := oldSeqs[a.TerminalID]; ok && s == a.StateChangeSeq {
			seqs[a.TerminalID], screens[a.PaneID] = s, oldScreens[a.PaneID] // read already for this question
			continue
		}
		if s, err := c.Screen(a.PaneID); err == nil {
			seqs[a.TerminalID], screens[a.PaneID] = a.StateChangeSeq, s
		}
	}
	d.herdr.mu.Lock()
	if x := d.herdr.machines[id]; x != nil {
		x.snap, x.okAt, x.err, x.next = snap, now, "", now.Add(herdrMachineEvery)
		x.screens, x.seqs = screens, seqs
	}
	d.herdr.mu.Unlock()
}

// herdrRemote is what WatchHerdr puts on the board from herdr machines:
// each machine read well within herdrMachineWindow, by its socket
// (herdr.MachineSocket). A machine that stopped answering keeps its agents
// that long, so a short SSH drop doesn't empty the board.
func (d *Daemon) herdrRemote(now time.Time) map[string]herdrRemoteSnap {
	d.herdr.mu.Lock()
	defer d.herdr.mu.Unlock()
	out := map[string]herdrRemoteSnap{}
	for id, x := range d.herdr.machines {
		if x.okAt.IsZero() || now.Sub(x.okAt) > herdrMachineWindow {
			continue
		}
		out[herdr.MachineSocket(id)] = herdrRemoteSnap{snap: x.snap, label: x.label, screens: x.screens}
	}
	return out
}

// herdrRemoteSnap is one herdr machine's last good read.
type herdrRemoteSnap struct {
	snap    herdr.Snapshot
	label   string
	screens map[string]string // pane -> screen, for a new question
}

// herdrRemoteAgent is a herdr machine's last read of a pane's agent.
func (d *Daemon) herdrRemoteAgent(socket, pane string) (herdr.Agent, bool) {
	id, _ := herdr.MachineOf(socket)
	d.herdr.mu.Lock()
	defer d.herdr.mu.Unlock()
	if x := d.herdr.machines[id]; x != nil {
		for _, a := range x.snap.Agents {
			if a.PaneID == pane {
				return a, true
			}
		}
	}
	return herdr.Agent{}, false
}

// herdrMachineLabel is a herdr machine's label ("" when it isn't known).
func (d *Daemon) herdrMachineLabel(socket string) string {
	id, _ := herdr.MachineOf(socket)
	d.herdr.mu.Lock()
	defer d.herdr.mu.Unlock()
	if x := d.herdr.machines[id]; x != nil {
		return x.label
	}
	return ""
}

// HerdrMachine is how the deck's last read of a herdr machine went, for
// agentctl doctor.
type HerdrMachine struct {
	Label     string
	Reachable bool   // the last read worked
	Checked   bool   // it was read at least once
	Error     string // the last read's error
}

// HerdrMachines are the herdr machines the deck reads, by label; nil
// while herdr machines are off.
func (d *Daemon) HerdrMachines() []HerdrMachine {
	if !d.herdrMachinesOn() {
		return nil
	}
	d.herdr.mu.Lock()
	defer d.herdr.mu.Unlock()
	out := []HerdrMachine{}
	for _, x := range d.herdr.machines {
		out = append(out, HerdrMachine{Label: x.label, Reachable: !x.checked.IsZero() && x.err == "",
			Checked: !x.checked.IsZero(), Error: x.err})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out
}
