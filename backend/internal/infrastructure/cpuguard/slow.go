package cpuguard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/cpuguard"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/proc"
)

// Slowing the heaviest agent while the computer is busy (macOS only): the
// rules are domain/cpuguard's (which agent, which processes, never the
// deck's own or pid 1); the Slower keeps the state, reads the processes
// (List) and takes the action (Prio, proc.Priority). Never a nice value, a
// stop signal or a kill.

// osPriority is background mode on macOS, nothing elsewhere.
type osPriority = proc.Priority

// Spell is the guard as the slower sees it (*Guard).
type Spell interface {
	Busy() bool
	Setting() cpuguard.Setting
}

// Slower slows the heaviest agents while the guard is busy, and undoes it.
type Slower struct {
	Guard  Spell
	Agents func() []cpuguard.Terminal         // agents with a terminal the deck knows
	List   func() ([]cpuguard.Process, error) // every process (proc.Processes)
	Prio   cpuguard.Priority                  // nil: background mode on macOS, nothing elsewhere
	// File records every slowed process (pid and start time), so a start
	// after a crash puts them back to full speed (Recover). "": not kept.
	File    string
	Self    int // this service's pid: never slowed, nor its children
	Cores   int // 0: runtime.NumCPU
	Now     func() time.Time
	Logf    func(format string, args ...any)
	Changed func() // what is slowed, or an agent's CPU use, changed

	mu       sync.Mutex
	busy     bool
	stopped  bool
	next     time.Time          // the next look while busy
	picks    int                // agents the guard slowed this busy spell
	lastPick time.Time          // when it slowed the last one
	slowed   map[string]*slowed // by agent id
	full     map[string]bool    // Full speed for the rest of this busy spell
	cpu      map[string]float64 // each agent's CPU use at the last look, while busy
	left     map[int]string     // slowed processes not undone yet (ps failed): pid to start
	listErr  string
	saved    string
}

type slowed struct {
	title  string
	byHand bool
	pids   map[int]string // pid to its start time
}

// view is one look at the processes.
type view = cpuguard.View

func (s *Slower) can() bool { return s.Prio != nil || proc.CanSlow }

func (s *Slower) prio() cpuguard.Priority {
	if s.Prio != nil {
		return s.Prio
	}
	return osPriority{}
}

func (s *Slower) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Slower) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf("cpu guard: "+format, args...)
	}
}

func (s *Slower) changed() {
	if s.Changed != nil {
		s.Changed()
	}
}

// look lists the agents and every process, outside the lock.
func (s *Slower) look() (*view, error) {
	var agents []cpuguard.Terminal
	if s.Agents != nil {
		agents = s.Agents()
	}
	list, err := s.List()
	if err != nil {
		return nil, err
	}
	cores := s.Cores
	if cores <= 0 {
		cores = runtime.NumCPU()
	}
	v := cpuguard.Group(agents, list, s.Self, cores)
	return &v, nil
}

// Run looks every 5 s until ctx ends, as the guard does.
func (s *Slower) Run(ctx context.Context) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Step()
		}
	}
}

// Step follows the guard: on entering busy, and every 30 s while busy, it
// looks at the agents' CPU use, slows the next agent when it is time, and
// puts each slowed agent's new processes in background mode too. On
// leaving busy it undoes it all.
func (s *Slower) Step() {
	busy, set, now := s.Guard.Busy(), s.Guard.Setting(), s.now()
	s.mu.Lock()
	switch {
	case s.stopped:
		s.mu.Unlock()
		return
	case !busy:
		was, left := s.busy, len(s.left) > 0
		s.busy = false
		s.mu.Unlock()
		if was || left {
			s.undoAll(fmt.Sprintf("the %s is calm", cpuguard.Machine()))
		}
		return
	}
	s.startSpell(now)
	due := !now.Before(s.next)
	if due {
		s.next = now.Add(cpuguard.SlowEvery)
	}
	s.mu.Unlock()
	if due {
		s.apply(set, now)
	}
}

// startSpell begins a busy spell: nobody is at Full speed, nothing picked.
func (s *Slower) startSpell(now time.Time) {
	if !s.busy {
		s.busy, s.next, s.picks, s.full = true, now, 0, map[string]bool{}
	}
	if s.slowed == nil {
		s.slowed = map[string]*slowed{}
	}
}

func (s *Slower) apply(set cpuguard.Setting, now time.Time) {
	v, err := s.look()
	s.mu.Lock()
	if err != nil {
		if e := err.Error(); e != s.listErr {
			s.listErr = e
			s.mu.Unlock()
			s.logf("can't list processes: %v", err)
			return
		}
		s.mu.Unlock()
		return
	}
	s.listErr = ""
	if !s.busy || s.stopped { // calm, or stopping, while we looked
		s.mu.Unlock()
		return
	}
	var msgs []string
	s.cpu = v.CPU
	s.undoLeft(v)
	for id, sa := range s.slowed {
		if _, ok := v.Agents[id]; !ok {
			s.undo(id, v)
			msgs = append(msgs, fmt.Sprintf("%q ended: background mode undone", sa.title))
		}
	}
	if !set.Slow {
		for id, sa := range s.slowed {
			if !sa.byHand {
				s.undo(id, v)
				msgs = append(msgs, fmt.Sprintf("%q back to full speed (Slow is off)", sa.title))
			}
		}
	} else if id := s.pick(set, now, v); id != "" && s.can() {
		s.picks, s.lastPick = s.picks+1, now
		s.slowed[id] = &slowed{title: v.Agents[id].Title, pids: map[int]string{}}
		msgs = append(msgs, fmt.Sprintf("background mode for %q (%.0f%% of the CPU): efficiency cores and slower disk until the %s is calm",
			v.Agents[id].Title, v.CPU[id], cpuguard.Machine()))
	}
	for id, sa := range s.slowed {
		s.background(sa, v.Procs[id], v)
	}
	s.save()
	s.mu.Unlock()
	for _, m := range msgs {
		s.logf("%s", m)
	}
	s.changed()
}

// pick is the next agent to slow, or "" (cpuguard.Pick): not one slowed
// already or at Full speed this spell.
func (s *Slower) pick(set cpuguard.Setting, now time.Time, v *view) string {
	return cpuguard.Pick(set, now, s.picks, s.lastPick, v.CPU, func(id string) bool { return s.slowed[id] != nil || s.full[id] })
}

// background puts an agent's processes in background mode and records
// them; it forgets the ones that have ended.
func (s *Slower) background(sa *slowed, procs []cpuguard.Process, v *view) {
	cpuguard.Forget(sa.pids, v.Alive)
	for _, p := range procs {
		if err := s.prio().Background(p.PID, true); err == nil {
			sa.pids[p.PID] = p.Start
		}
	}
}

// undo puts an agent back to full speed (cpuguard.Resume). With no look
// (ps failed) its processes wait in left.
func (s *Slower) undo(id string, v *view) {
	sa := s.slowed[id]
	delete(s.slowed, id)
	if sa == nil {
		return
	}
	if v == nil {
		if s.left == nil {
			s.left = map[int]string{}
		}
		for pid, start := range sa.pids {
			s.left[pid] = start
		}
		return
	}
	for _, pid := range cpuguard.Resume(sa.pids, *v, id) {
		_ = s.prio().Background(pid, false)
	}
}

// undoLeft undoes what a failed look left: the processes that still run.
func (s *Slower) undoLeft(v *view) {
	for _, pid := range cpuguard.Running(s.left, v.Alive) {
		_ = s.prio().Background(pid, false)
	}
	s.left = nil
}

// undoAll puts every slowed agent back to full speed (calm, or the service
// stops), and anything left from a failed undo.
func (s *Slower) undoAll(why string) {
	v, err := s.look()
	if err != nil {
		v = nil
	}
	s.mu.Lock()
	var names []string
	for id, sa := range s.slowed {
		names = append(names, fmt.Sprintf("%q", sa.title))
		s.undo(id, v)
	}
	if v != nil {
		s.undoLeft(v)
	}
	s.cpu, s.full = nil, nil
	s.save()
	s.mu.Unlock()
	sort.Strings(names)
	if len(names) > 0 {
		s.logf("%s back to full speed (%s)", strings.Join(names, ", "), why)
	}
	if err != nil && len(names) > 0 {
		s.logf("can't list processes (%v): their background mode is undone at the next look", err)
	}
	s.changed()
}

// SlowNow is Slow it: the agent goes in background mode now, by hand,
// while the computer is busy, until it is calm (or Full speed).
func (s *Slower) SlowNow(id string) error {
	if !s.can() {
		return cpuguard.ErrCantSlow
	}
	if !s.Guard.Busy() {
		return cpuguard.ErrNotBusy
	}
	v, err := s.look()
	if err != nil {
		return err
	}
	s.mu.Lock()
	a, ok := v.Agents[id]
	if !ok || s.stopped {
		s.mu.Unlock()
		return cpuguard.ErrNoTerminal
	}
	s.startSpell(s.now())
	delete(s.full, id)
	sa := s.slowed[id]
	if sa == nil {
		sa = &slowed{title: a.Title, byHand: true, pids: map[int]string{}}
		s.slowed[id] = sa
	}
	s.cpu = v.CPU
	s.background(sa, v.Procs[id], v)
	s.save()
	s.mu.Unlock()
	s.logf("Slow it: background mode for %q until the %s is calm", a.Title, cpuguard.Machine())
	s.changed()
	return nil
}

// FullSpeed takes the agent out of background mode for the rest of this
// busy spell.
func (s *Slower) FullSpeed(id string) error {
	s.mu.Lock()
	sa := s.slowed[id]
	s.mu.Unlock()
	if sa == nil {
		return cpuguard.ErrNotSlowed
	}
	v, err := s.look()
	if err != nil {
		v = nil
	}
	s.mu.Lock()
	if s.full == nil {
		s.full = map[string]bool{}
	}
	s.full[id] = true
	s.undo(id, v)
	s.save()
	s.mu.Unlock()
	s.logf("Full speed: %q out of background mode until the next busy spell", sa.title)
	if err != nil {
		s.logf("can't list processes (%v): undone at the next look", err)
	}
	s.changed()
	return nil
}

// Stop undoes everything, when the service stops.
func (s *Slower) Stop() {
	s.mu.Lock()
	s.stopped = true
	s.mu.Unlock()
	s.undoAll("the service stops")
}

// Recover, on start, puts back to full speed every process the file says
// is slowed (the service stopped without undoing it), if it still runs:
// same pid and start time, so a reused pid is left alone.
func (s *Slower) Recover() {
	if s.File == "" {
		return
	}
	b, err := os.ReadFile(s.File)
	if err != nil {
		return
	}
	var f slowedFile
	if err := json.Unmarshal(b, &f); err != nil {
		// The one record of what the deck put in background mode: kept for
		// a look, and said, not deleted without a word.
		s.logf("%v; processes it slowed stay slowed until they end", filestore.SetAside(s.File, err))
		return
	}
	if len(f.Slowed) == 0 {
		_ = os.Remove(s.File)
		return
	}
	list, err := s.List()
	if err != nil {
		s.logf("can't list processes (%v): %d slowed processes stay as they are", err, len(f.Slowed))
		return
	}
	records := make([]cpuguard.Record, 0, len(f.Slowed))
	for _, r := range f.Slowed {
		records = append(records, cpuguard.Record{PID: r.PID, Start: r.Start})
	}
	n := 0
	for _, pid := range cpuguard.Recover(records, list, s.Self) {
		if s.prio().Background(pid, false) == nil {
			n++
		}
	}
	_ = os.Remove(s.File)
	if n > 0 {
		s.logf("%d processes back to full speed: the service stopped while they were slowed", n)
	}
}

type slowedFile struct {
	Slowed []slowedPID `json:"slowed"`
}

type slowedPID struct {
	PID   int    `json:"pid"`
	Start string `json:"start"`
	Agent string `json:"agent,omitempty"`
}

// save writes the slowed processes to File, or removes it when there are
// none. Under the lock.
func (s *Slower) save() {
	if s.File == "" {
		return
	}
	var f slowedFile
	for id, sa := range s.slowed {
		for pid, start := range sa.pids {
			f.Slowed = append(f.Slowed, slowedPID{pid, start, id})
		}
	}
	for pid, start := range s.left {
		f.Slowed = append(f.Slowed, slowedPID{PID: pid, Start: start})
	}
	sort.Slice(f.Slowed, func(i, j int) bool { return f.Slowed[i].PID < f.Slowed[j].PID })
	b, _ := json.Marshal(f)
	if string(b) == s.saved {
		return
	}
	if len(f.Slowed) == 0 {
		if err := os.Remove(s.File); err == nil || errors.Is(err, os.ErrNotExist) {
			s.saved = string(b)
		}
		return
	}
	if filestore.Write(s.File, b) == nil {
		s.saved = string(b)
	}
}

// Slowed are the ids of the agents in background mode now, sorted.
func (s *Slower) Slowed() []string { return s.ids(false) }

// SlowedByYou are the ids of the agents slowed with Slow it, sorted: a
// subset of Slowed.
func (s *Slower) SlowedByYou() []string { return s.ids(true) }

func (s *Slower) ids(byHand bool) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := []string{}
	for id, sa := range s.slowed {
		if sa.byHand || !byHand {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// Use says which agents are slowed and by whom (ByGuard or ByYou), and
// each agent's CPU use at the last look (only while the computer is busy),
// for /v1 Agent.slowed, slowedByYou and cpu.
func (s *Slower) Use() (slowedBy map[string]string, cpu map[string]float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	slowedBy = map[string]string{}
	for id, sa := range s.slowed {
		slowedBy[id] = cpuguard.ByGuard
		if sa.byHand {
			slowedBy[id] = cpuguard.ByYou
		}
	}
	cpu = map[string]float64{}
	for id, c := range s.cpu {
		cpu[id] = c
	}
	return slowedBy, cpu
}
