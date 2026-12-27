package records

import (
	"slices"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/links"
	"github.com/brushknight/agents-deck/backend/internal/domain/project"
)

// Legacy is what a deck kept in its own files before the feed, as the
// caller read them.
type Legacy struct {
	Projects  []project.Project // projects.json, each with its id
	Links     []links.Pair      // links.json, in this machine's ids
	Positions []byte            // positions.json; nil: none
	OnAway    string            // config.json's "onAway"; "": none
}

// Imported is what Migrate brought onto the feed.
type Imported struct {
	Projects int // projects added
	Merged   int // projects that joined one with the same name already there
	Folders  int // this machine's folders added to projects already there
	Links    int
	Spots    int
	Skipped  int  // links and spots of agents on machines this machine doesn't know now
	OnAway   bool // config.json's onAway became the workspace's
}

// Migrate brings what in holds onto the feed, adding only what isn't there
// yet, so a second run adds nothing, and two machines bringing in the same
// project (by name, without case) end with one project holding both
// machines' folders. Nothing is removed from the feed, and the files are
// not touched: the caller keeps them as they are, and marks the import
// done once Migrate returns no error. Any part may be nil.
func Migrate(p *Projects, l *Links, pos *Positions, s *Settings, in Legacy) (Imported, error) {
	var out Imported
	if p != nil {
		var err error
		if out.Projects, out.Merged, out.Folders, err = p.Import(in.Projects); err != nil {
			return out, err
		}
	}
	if l != nil {
		n, skipped, err := l.Import(in.Links)
		out.Links, out.Skipped = n, out.Skipped+skipped
		if err != nil {
			return out, err
		}
		if err := l.Reload(); err != nil {
			return out, err
		}
	}
	if pos != nil && in.Positions != nil {
		n, skipped, err := pos.Import(in.Positions)
		out.Spots, out.Skipped = n, out.Skipped+skipped
		if err != nil {
			return out, err
		}
		if err := pos.Reload(); err != nil {
			return out, err
		}
	}
	if s != nil && (in.OnAway == OnAwayAsk || in.OnAway == OnAwayNothing) && s.OnAway() == "" {
		if err := s.SetOnAway(in.OnAway); err != nil {
			return out, err
		}
		out.OnAway = true
	}
	return out, nil
}

// Import adds projects kept before the feed (projects.json), or carried
// across a reset (Watch), with this machine's folders:
//
//   - one whose id is on the feed already (imported before) gets the
//     folders it lacks;
//   - one with the name of a project on the feed joins it: its folders and
//     tags go there, and its id becomes an alias, so an agent set to it is
//     in that project;
//   - any other is added with its id, after the projects there.
//
// A project's Aliases (ids that became it before a reset) become aliases
// of the project it ends up as, so agents set to them stay in it. A tool,
// account or hat the project on the feed lacks is taken. It says
// how many projects it added and merged, and how many folders it added to
// projects already there.
func (p *Projects) Import(list []project.Project) (added, merged, folders int, err error) {
	if len(list) == 0 {
		return 0, 0, 0, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	st, err := p.read()
	if err != nil {
		return 0, 0, 0, err
	}
	byName := map[string]*rec{}
	var latest int64
	for _, r := range st.sorted() {
		if _, ok := byName[strings.ToLower(r.name)]; !ok {
			byName[strings.ToLower(r.name)] = r
		}
		latest = max(latest, r.made)
	}
	var ops []feed.Op
	for _, q := range list {
		q.Name = strings.TrimSpace(q.Name)
		if q.ID == "" || strings.ContainsAny(q.ID, "/:") || q.Name == "" {
			continue
		}
		if len(q.Folders) == 0 && q.Folder != "" {
			q.Folders = []string{q.Folder}
		}
		q.Folders = p.ownFolders(q.Folders) // projects.json keeps them as written (~/…)
		target := st.recs[st.resolve(q.ID)]
		if target == nil {
			target = byName[strings.ToLower(q.Name)]
			if target != nil {
				ops = append(ops, feed.PutOp(CollProjects, "alias/"+q.ID, target.id))
				merged++
			}
		}
		if target == nil {
			latest = max(latest+1, p.now().UnixMilli())
			tags, _ := project.CleanTags(q.Tags)
			q.Tags = tags
			ops = append(ops, p.create(q, latest)...)
			r := &rec{id: q.ID, name: q.Name, tool: q.Tool, account: q.Account, hat: q.Hat, made: latest, tags: q.Tags}
			for _, f := range q.Folders {
				r.folders = append(r.folders, feed.Member{Elem: folderElem(p.me, f), By: []string{p.me}})
			}
			st.recs[q.ID] = r
			byName[strings.ToLower(q.Name)] = r
			ops = append(ops, p.keepAliases(st, q, r)...)
			added++
			continue
		}
		ops = append(ops, p.keepAliases(st, q, target)...)
		for _, f := range q.Folders {
			if e := folderElem(p.me, f); !has(target.folders, e) {
				target.folders = append(target.folders, feed.Member{Elem: e, By: []string{p.me}})
				ops = append(ops, feed.AddOp(CollProjects, projectKey(target.id, "folders"), e))
				folders++
			}
		}
		tags, _ := project.CleanTags(q.Tags)
		for _, t := range tags {
			if !slices.Contains(target.tags, t) {
				target.tags = append(target.tags, t)
				ops = append(ops, feed.AddOp(CollProjects, projectKey(target.id, "tags"), t))
			}
		}
		if target.tool == "" && q.Tool != "" {
			target.tool = q.Tool
			ops = append(ops, feed.PutOp(CollProjects, projectKey(target.id, "tool"), q.Tool))
		}
		if target.account == "" && q.Account != "" {
			target.account = q.Account
			ops = append(ops, feed.PutOp(CollProjects, projectKey(target.id, "account"), q.Account))
		}
		if target.hat == nil && q.Hat != nil {
			target.hat = q.Hat
			ops = append(ops, feed.PutOp(CollProjects, projectKey(target.id, "hat"), q.Hat))
		}
	}
	if err := p.feed.Do(ops...); err != nil {
		return 0, 0, 0, err
	}
	p.invalidate()
	return added, merged, folders, nil
}

// keepAliases is the alias registers that make q's aliases (and q's own
// id, when it joined another project) lead to r: none for an id that is a
// project itself, or leads to r already.
func (p *Projects) keepAliases(st state, q project.Project, r *rec) []feed.Op {
	var ops []feed.Op
	for _, a := range q.Aliases {
		if a == "" || a == r.id || strings.ContainsAny(a, "/:") || st.recs[a] != nil || st.resolve(a) == r.id {
			continue
		}
		st.aliases[a] = r.id
		ops = append(ops, feed.PutOp(CollProjects, "alias/"+a, r.id))
	}
	return ops
}
