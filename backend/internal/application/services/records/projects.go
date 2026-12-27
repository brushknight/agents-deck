package records

import (
	"cmp"
	"encoding/json"
	"log"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/project"
)

// Projects is the project list on the feed (repository.ProjectRepository).
// Each project is a few registers and two sets in the collection
// "project", under its id:
//
//	<id>/name, <id>/tool, <id>/account   strings
//	<id>/hat                             {"shape", "color"} or null
//	<id>/made                            Unix milliseconds: the list's order
//	<id>/folders                         set of "<machine>:<folder>"
//	<id>/tags                            set of tags
//	alias/<old id>                       the id a project with the same name became
//
// A project is there while its name is. Every field is its own register,
// so a rename on one machine and a new tool on another both stay. A folder
// is kept with the machine it is on: List gives this machine's as Folders
// and the others' as Elsewhere, and an edit here changes this machine's
// only.
//
// Two machines can make a project with the same name while apart (or
// both bring in their projects.json): Settle makes them one, the same way
// on every machine. The one made first (then the lower id) stays, the
// other's id becomes its alias: its folders and tags count as the
// project's, and an agent set to the old id is in the project.
//
// What another machine wrote is read with care, since agents start in a
// project's folders: a folder counts only when the machine it is on added
// it (`<me>:` elements another machine added are left out), this
// machine's own only while it is a full path to a folder on this computer
// (IsDir), and at most project.MaxFolders of each machine's and
// project.MaxTags valid tags count; the rest stays on the feed, unseen.
type Projects struct {
	feed Feed
	me   string
	now  func() time.Time

	// IsDir says whether a full path is a folder on this computer; nil:
	// any full path counts. Set it before the list is used.
	IsDir func(path string) bool
	// Home is this computer's home folder: a folder this machine writes
	// with a leading ~ is kept in full, with ~ as Home (own). "": kept as
	// written, and shown as a folder that can't be used (Unusable).
	Home string

	mu sync.Mutex // one edit at a time

	gen   atomic.Uint64 // counts invalidations
	begun atomic.Uint64 // resets of the feed begun (resetting)
	done  atomic.Uint64 // the count of begun when the last reset's records were back (resetDone)
	cmu   sync.Mutex
	cache []project.Project
	cgen  uint64
	fresh bool
}

var _ repository.ProjectRepository = (*Projects)(nil)

// NewProjects is the project list on f, seen from the machine called me.
func NewProjects(f Feed, me string, now func() time.Time) *Projects {
	return &Projects{feed: f, me: me, now: now}
}

// rec is one project as the feed has it, every machine's folders.
type rec struct {
	id, name, tool, account string
	hat                     *project.Hat
	made                    int64
	folders                 []feed.Member // set elements, oldest first, with who added them
	tags                    []string      // set elements, oldest first
	aliases                 []string      // ids that became this project, not live themselves
}

func folderElem(machine, folder string) string { return machine + ":" + folder }

// projectKey is the key of a project's field.
func projectKey(id, field string) string { return id + "/" + field }

// state is every live project and the alias registers.
type state struct {
	recs    map[string]*rec
	aliases map[string]string // old id -> the id it became
}

// read reads the projects from the feed.
func (p *Projects) read() (state, error) {
	regs, err := p.feed.List(CollProjects)
	if err != nil {
		return state{}, err
	}
	all := map[string]*rec{}
	aliases := map[string]string{}
	get := func(id string) *rec {
		r := all[id]
		if r == nil {
			r = &rec{id: id}
			all[id] = r
		}
		return r
	}
	for key, raw := range regs {
		if old, ok := strings.CutPrefix(key, "alias/"); ok {
			var to string
			if json.Unmarshal(raw, &to) == nil && to != "" {
				aliases[old] = to
			}
			continue
		}
		id, field, ok := strings.Cut(key, "/")
		if !ok || id == "" {
			continue
		}
		r := get(id)
		switch field {
		case "name":
			_ = json.Unmarshal(raw, &r.name)
		case "tool":
			_ = json.Unmarshal(raw, &r.tool)
		case "account":
			_ = json.Unmarshal(raw, &r.account)
		case "hat":
			var h *project.Hat
			if json.Unmarshal(raw, &h) == nil {
				r.hat = h
			}
		case "made":
			_ = json.Unmarshal(raw, &r.made)
		}
	}
	live := map[string]*rec{}
	for id, r := range all {
		if r.name != "" {
			live[id] = r
		}
	}
	st := state{recs: live, aliases: aliases}
	// An alias counts while its own id is no live project (one renamed
	// on a machine that hadn't seen it merged is its own project again).
	for old := range aliases {
		if live[old] != nil {
			continue
		}
		if to := st.resolve(old); to != "" {
			live[to].aliases = append(live[to].aliases, old)
		}
	}
	for _, r := range live {
		slices.Sort(r.aliases)
		for _, id := range append([]string{r.id}, r.aliases...) {
			fs, err := p.feed.MembersBy(CollProjects, projectKey(id, "folders"))
			if err != nil {
				return state{}, err
			}
			ts, err := p.feed.Members(CollProjects, projectKey(id, "tags"))
			if err != nil {
				return state{}, err
			}
			r.folders = appendMembers(r.folders, fs...)
			r.tags = appendNew(r.tags, ts...)
		}
	}
	return st, nil
}

// resolve is the live project an old id became, following aliases; ""
// for none.
func (st state) resolve(id string) string {
	for range 16 {
		if st.recs[id] != nil {
			return id
		}
		to, ok := st.aliases[id]
		if !ok {
			return ""
		}
		id = to
	}
	return ""
}

// appendMembers adds the elements not in list yet, and who added them to
// those that are.
func appendMembers(list []feed.Member, add ...feed.Member) []feed.Member {
	for _, a := range add {
		i := slices.IndexFunc(list, func(m feed.Member) bool { return m.Elem == a.Elem })
		if i < 0 {
			list = append(list, feed.Member{Elem: a.Elem, By: slices.Clone(a.By)})
			continue
		}
		for _, by := range a.By {
			if !slices.Contains(list[i].By, by) {
				list[i].By = append(list[i].By, by)
			}
		}
	}
	return list
}

// has: elem is one of list's elements.
func has(list []feed.Member, elem string) bool {
	return slices.ContainsFunc(list, func(m feed.Member) bool { return m.Elem == elem })
}

func appendNew(list []string, add ...string) []string {
	for _, a := range add {
		if !slices.Contains(list, a) {
			list = append(list, a)
		}
	}
	return list
}

// sorted is the live projects in the order they were made.
func (st state) sorted() []*rec {
	out := make([]*rec, 0, len(st.recs))
	for _, r := range st.recs {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b *rec) int {
		if c := cmp.Compare(a.made, b.made); c != 0 {
			return c
		}
		return cmp.Compare(a.id, b.id)
	})
	return out
}

// maxElsewhere bounds the other machines' folders a project shows.
const maxElsewhere = 4 * project.MaxFolders

// view is the list as this machine shows it: a folder only from the
// machine it is on, this machine's only where they are folders here, and
// no more folders and tags than an edit may keep (see Projects).
func (p *Projects) view(st state) []project.Project {
	out := []project.Project{}
	for _, r := range st.sorted() {
		q := project.Project{ID: r.id, Name: r.name, Tool: r.tool, Account: r.account, Hat: r.hat,
			Tags: readTags(r.tags), Aliases: slices.Clone(r.aliases), Folders: []string{}}
		perMachine := map[string]int{}
		for _, e := range r.folders {
			m, f, ok := strings.Cut(e.Elem, ":")
			if !ok || f == "" || !slices.Contains(e.By, m) {
				continue // added by another machine than the one it is on
			}
			if perMachine[m] >= project.MaxFolders {
				continue
			}
			if m == p.me {
				if !p.isDir(f) {
					continue
				}
				q.Folders = append(q.Folders, f)
			} else {
				if len(q.Elsewhere) >= maxElsewhere {
					continue
				}
				q.Elsewhere = append(q.Elsewhere, project.Folder{Machine: m, Folder: f})
			}
			perMachine[m]++
		}
		slices.SortStableFunc(q.Elsewhere, func(a, b project.Folder) int { return cmp.Compare(a.Machine, b.Machine) })
		if len(q.Folders) > 0 {
			q.Folder = q.Folders[0]
		}
		out = append(out, q)
	}
	return out
}

// own is a folder of this machine as the feed keeps it: in full, with a
// leading ~ ("~" alone, "~/…") turned into Home, and cleaned (no trailing
// slash, no "..", no doubled separators). The machine a folder is on is
// the only one that writes it, so the home is always the right one; a
// folder another machine wrote is never expanded here. One that is still
// not a full path is kept as written, and shown as one that can't be used.
func (p *Projects) own(f string) string {
	f = strings.TrimSpace(f)
	if p.Home != "" && (f == "~" || strings.HasPrefix(f, "~/") || strings.HasPrefix(f, "~"+string(filepath.Separator))) {
		f = filepath.Join(p.Home, f[1:])
	}
	if filepath.IsAbs(f) {
		f = filepath.Clean(f)
	}
	return f
}

// ownFolders is fs as the feed keeps them (own), without empty ones and
// without the same folder twice (written once with ~/ and once in full).
func (p *Projects) ownFolders(fs []string) []string {
	out := make([]string, 0, len(fs))
	for _, f := range fs {
		if f = p.own(f); f != "" && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

// isDir: f is a full path to a folder on this computer.
func (p *Projects) isDir(f string) bool {
	return filepath.IsAbs(f) && (p.IsDir == nil || p.IsDir(f))
}

// readTags is the valid tags of a project, at most project.MaxTags: two
// machines adding tags at once can add up to more, and an edit keeps no
// more than that.
func readTags(tags []string) []string {
	out := []string{}
	for _, t := range tags {
		if len(out) == project.MaxTags {
			break
		}
		if project.ValidTag(t) {
			out = append(out, t)
		}
	}
	return out
}

func clone(list []project.Project) []project.Project {
	out := make([]project.Project, len(list))
	for i, q := range list {
		q.Folders, q.Tags = slices.Clone(q.Folders), slices.Clone(q.Tags)
		q.Elsewhere, q.Aliases, q.Paths = slices.Clone(q.Elsewhere), slices.Clone(q.Aliases), slices.Clone(q.Paths)
		if q.Hat != nil {
			h := *q.Hat
			q.Hat = &h
		}
		out[i] = q
	}
	return out
}

// invalidate drops the list kept in memory: the feed changed.
func (p *Projects) invalidate() { p.gen.Add(1) }

// List is the list as it is on the feed now, in the order the projects
// were made. A feed that can't be read gives an empty list, and says so in
// the log.
func (p *Projects) List() []project.Project {
	p.cmu.Lock()
	defer p.cmu.Unlock()
	gen := p.gen.Load()
	if p.fresh && p.cgen == gen {
		return clone(p.cache)
	}
	st, err := p.read()
	if err != nil {
		log.Printf("projects: reading the shared feed: %v", err)
		return []project.Project{}
	}
	p.cache, p.cgen, p.fresh = p.view(st), gen, true
	return clone(p.cache)
}

// Edit changes the list: fn gets it as it is on the feed and returns the
// list to keep. What changed is written, field by field, in one go: a
// project not in the old list is new, one missing from the new list is
// removed (on every machine, its folders everywhere too), and for the
// others each field that changed. Only this machine's folders (Folders)
// are compared; Elsewhere and Aliases are left as they are.
//
// A reset of the feed (this machine leaving its workspace, or removed)
// can come between the read and the write: the write then lands on the
// emptied feed, and the records the reset carries are put back after it
// (Watch). So when a reset came meanwhile, the edit is done again on the
// list as it is now, for the projects it changed only: what it removed
// stays removed, what it changed stays changed.
func (p *Projects) Edit(fn func(list []project.Project) ([]project.Project, error)) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	begun, done := p.begun.Load(), p.done.Load()
	st, err := p.read()
	if err != nil {
		return err
	}
	old := p.view(st)
	next, err := fn(clone(old))
	if err != nil {
		return err
	}
	for i := range next { // as the feed keeps them: ~ expanded, cleaned
		next[i].Folders = p.ownFolders(next[i].Folders)
		next[i].Folder = ""
		if len(next[i].Folders) > 0 {
			next[i].Folder = next[i].Folders[0]
		}
	}
	ops := p.diff(st, old, next)
	if err := p.feed.Do(ops...); err != nil {
		return err
	}
	for range 3 {
		// Done again unless no reset began or ended since the read, and
		// none is under way.
		nowBegun, nowDone := p.begun.Load(), p.done.Load()
		if nowBegun == begun && nowDone == done && nowBegun == nowDone {
			break
		}
		begun, done = nowBegun, nowDone
		st, err = p.read() // waits for a reset's records to be back
		if err != nil {
			return err
		}
		cur := p.view(st)
		if err := p.feed.Do(p.diff(st, cur, again(cur, old, next))...); err != nil {
			return err
		}
	}
	p.invalidate()
	return nil
}

// resetting is told that the feed is about to be emptied (Watch, before
// the reset), resetDone that the records it carries are back (after it):
// an edit in flight meanwhile is done again (Edit).
func (p *Projects) resetting() { p.begun.Add(1) }
func (p *Projects) resetDone() { p.done.Store(p.begun.Load()) }

// again is the edit that turned old into next, done on cur: each project
// it added, changed or removed is as next has it (with cur's Elsewhere
// and Aliases); the others stay as cur has them, and one the reset didn't
// carry stays gone.
func again(cur, old, next []project.Project) []project.Project {
	find := func(list []project.Project, id string) (project.Project, bool) {
		for _, q := range list {
			if q.ID == id {
				return q, true
			}
		}
		return project.Project{}, false
	}
	touched := map[string]bool{}
	for _, n := range next {
		if o, ok := find(old, n.ID); !ok || !reflect.DeepEqual(o, n) {
			touched[n.ID] = true
		}
	}
	for _, o := range old {
		if _, ok := find(next, o.ID); !ok {
			touched[o.ID] = true
		}
	}
	out := []project.Project{}
	for _, c := range cur {
		if !touched[c.ID] {
			out = append(out, c)
		}
	}
	for id := range touched {
		n, ok := find(next, id)
		if !ok {
			continue // removed
		}
		c, inCur := find(cur, id)
		if _, inOld := find(old, id); inOld && !inCur {
			continue // the reset didn't carry it (no folder here): it went with the workspace
		}
		n.Elsewhere, n.Aliases = c.Elsewhere, c.Aliases
		out = append(out, n)
	}
	return out
}

func (p *Projects) diff(st state, old, next []project.Project) []feed.Op {
	var ops []feed.Op
	byID := map[string]project.Project{}
	var latest int64
	for _, q := range old {
		byID[q.ID] = q
	}
	for _, r := range st.recs {
		latest = max(latest, r.made)
	}
	kept := map[string]bool{}
	for _, n := range next {
		if n.ID == "" || strings.ContainsAny(n.ID, "/:") {
			continue
		}
		kept[n.ID] = true
		o, ok := byID[n.ID]
		if !ok {
			latest = max(latest+1, p.now().UnixMilli())
			ops = append(ops, p.create(n, latest)...)
			continue
		}
		ops = append(ops, p.change(st.recs[n.ID], o, n)...)
	}
	for _, o := range old {
		if !kept[o.ID] {
			ops = append(ops, p.remove(st.recs[o.ID])...)
		}
	}
	return ops
}

func (p *Projects) create(n project.Project, made int64) []feed.Op {
	ops := []feed.Op{
		feed.PutOp(CollProjects, projectKey(n.ID, "name"), n.Name),
		feed.PutOp(CollProjects, projectKey(n.ID, "tool"), n.Tool),
		feed.PutOp(CollProjects, projectKey(n.ID, "account"), n.Account),
		feed.PutOp(CollProjects, projectKey(n.ID, "hat"), n.Hat),
		feed.PutOp(CollProjects, projectKey(n.ID, "made"), made),
	}
	for _, f := range n.Folders {
		ops = append(ops, feed.AddOp(CollProjects, projectKey(n.ID, "folders"), folderElem(p.me, f)))
	}
	for _, t := range n.Tags {
		ops = append(ops, feed.AddOp(CollProjects, projectKey(n.ID, "tags"), t))
	}
	return ops
}

// change is what turns project o into n. r is how the feed has it, with
// its aliases: a folder or tag that goes is removed from whichever of
// their sets holds it; one that comes goes in the project's own.
func (p *Projects) change(r *rec, o, n project.Project) []feed.Op {
	var ops []feed.Op
	put := func(field string, now any, same bool) {
		if !same {
			ops = append(ops, feed.PutOp(CollProjects, projectKey(n.ID, field), now))
		}
	}
	put("name", n.Name, o.Name == n.Name)
	put("tool", n.Tool, o.Tool == n.Tool)
	put("account", n.Account, o.Account == n.Account)
	put("hat", n.Hat, sameHat(o.Hat, n.Hat))

	sets := append([]string{n.ID}, r.aliases...)
	removeEverywhere := func(field, elem string) {
		for _, id := range sets {
			ops = append(ops, feed.RemoveOp(CollProjects, projectKey(id, field), elem))
		}
	}
	add := func(field, elem string) {
		ops = append(ops, feed.AddOp(CollProjects, projectKey(n.ID, field), elem))
	}
	if !slices.Equal(o.Folders, n.Folders) {
		if inOrder(o.Folders, n.Folders) {
			for _, f := range o.Folders {
				if !slices.Contains(n.Folders, f) {
					removeEverywhere("folders", folderElem(p.me, f))
				}
			}
			for _, f := range n.Folders {
				if !slices.Contains(o.Folders, f) {
					add("folders", folderElem(p.me, f))
				}
			}
		} else { // the order changed (the first is where agents start): all again, in the new order
			for _, f := range o.Folders {
				removeEverywhere("folders", folderElem(p.me, f))
			}
			for _, f := range n.Folders {
				add("folders", folderElem(p.me, f))
			}
		}
	}
	for _, t := range o.Tags {
		if !slices.Contains(n.Tags, t) {
			removeEverywhere("tags", t)
		}
	}
	for _, t := range n.Tags {
		if !slices.Contains(o.Tags, t) {
			add("tags", t)
		}
	}
	return ops
}

// inOrder: the folders kept in next are in the order they were in old,
// and the new ones come after them.
func inOrder(old, next []string) bool {
	var keptOld, keptNext []string
	for _, f := range old {
		if slices.Contains(next, f) {
			keptOld = append(keptOld, f)
		}
	}
	seenNew := false
	for _, f := range next {
		if slices.Contains(old, f) {
			if seenNew {
				return false
			}
			keptNext = append(keptNext, f)
		} else {
			seenNew = true
		}
	}
	return slices.Equal(keptOld, keptNext)
}

func sameHat(a, b *project.Hat) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// remove takes a project off the list on every machine: its registers,
// and every folder and tag, its aliases' too.
func (p *Projects) remove(r *rec) []feed.Op {
	if r == nil {
		return nil
	}
	var ops []feed.Op
	for _, field := range []string{"name", "tool", "account", "hat", "made"} {
		ops = append(ops, feed.DeleteOp(CollProjects, projectKey(r.id, field)))
	}
	for _, id := range append([]string{r.id}, r.aliases...) {
		for _, e := range r.folders {
			ops = append(ops, feed.RemoveOp(CollProjects, projectKey(id, "folders"), e.Elem))
		}
		for _, t := range r.tags {
			ops = append(ops, feed.RemoveOp(CollProjects, projectKey(id, "tags"), t))
		}
	}
	return ops
}

// Settle makes projects with the same name (without case) one: the one
// made first, then the lower id, stays; each other one's id becomes its
// alias (its folders and tags count as the project's), and the project's
// tool, account and hat, where it has none, are taken from it. Every
// machine settles the same way, so they agree whichever does it first.
func (p *Projects) Settle() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	st, err := p.read()
	if err != nil {
		return err
	}
	groups := map[string][]*rec{}
	var names []string
	for _, r := range st.sorted() {
		k := strings.ToLower(r.name)
		if groups[k] == nil {
			names = append(names, k)
		}
		groups[k] = append(groups[k], r)
	}
	var ops []feed.Op
	for _, k := range names {
		g := groups[k]
		if len(g) < 2 {
			continue
		}
		keep := g[0]
		tool, account, hat := keep.tool, keep.account, keep.hat
		for _, dup := range g[1:] {
			if tool == "" && dup.tool != "" {
				tool = dup.tool
				ops = append(ops, feed.PutOp(CollProjects, projectKey(keep.id, "tool"), tool))
			}
			if account == "" && dup.account != "" {
				account = dup.account
				ops = append(ops, feed.PutOp(CollProjects, projectKey(keep.id, "account"), account))
			}
			if hat == nil && dup.hat != nil {
				hat = dup.hat
				ops = append(ops, feed.PutOp(CollProjects, projectKey(keep.id, "hat"), hat))
			}
			ops = append(ops, feed.PutOp(CollProjects, "alias/"+dup.id, keep.id))
			for _, field := range []string{"name", "tool", "account", "hat", "made"} {
				ops = append(ops, feed.DeleteOp(CollProjects, projectKey(dup.id, field)))
			}
		}
	}
	if len(ops) == 0 {
		return nil
	}
	if err := p.feed.Do(ops...); err != nil {
		return err
	}
	p.invalidate()
	return nil
}
