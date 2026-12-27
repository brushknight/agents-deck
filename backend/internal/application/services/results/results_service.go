// Package results is the results service: what an agent left (its
// folder's git state, the diff, a file from its folder), read on the
// machine that runs it and given to whoever asked, here or on another
// machine of the workspace.
//
// A read of another machine's agent goes over the node link to that
// machine, with who asked and the scope they hold here; that machine reads
// with no more than that and no more than it lets this machine do, refuses
// what the rules refuse before it reads anything, writes the audit line,
// and never sends the read on to a third machine. What comes back is
// cleaned here (domain/results) before anything shows it.
package results

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/resultdiff"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/resultfile"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/resultget"
	port "github.com/brushknight/agents-deck/backend/internal/application/ports/out/results"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/results"
)

// Parts is what the service works on.
type Parts struct {
	// Agents is the deck as by sees it (GET /v1/state), other machines'
	// agents included.
	Agents func(by access.Caller) []model.Agent
	Folder port.Folder // nil: this machine reads no folders
	Remote port.Remote // nil: this machine is in no workspace
	// Audit writes a line for a read of this machine's agent's folder
	// that went through: who, the route, the status and the detail.
	Audit func(who, action string, status int, detail string)
}

// Service reads agents' results.
type Service struct{ parts func() Parts }

// NewService is the service over the parts parts gives, asked for on every
// call.
func NewService(parts func() Parts) *Service { return &Service{parts: parts} }

// Register puts the results queries on b.
func Register(b *bus.Bus, s *Service) {
	bus.Register(b, s.Summary)
	bus.Register(b, s.Diff)
	bus.Register(b, s.File)
}

// ErrGoesOn: a read another machine sent for an agent that isn't this
// machine's: it never goes on to a third machine.
var ErrGoesOn = apperrors.With(apperrors.ErrInvalid, "a read from another machine is for this machine's own agents only: it never goes on to a third machine")

// ErrNoFolder: this machine doesn't read folders (a demo deck).
var ErrNoFolder = apperrors.With(apperrors.ErrUnavailable, "this deck reads no agent folders")

// where is the agent id as by sees it: this machine's (a, with its folder)
// or another machine's (machine and its id there).
type where struct {
	a       model.Agent
	machine string
	localID string
}

func (s *Service) find(p Parts, by access.Caller, id string) (where, error) {
	var w where
	found := false
	if p.Agents != nil {
		for _, a := range p.Agents(by) {
			if a.ID == id {
				w.a, found = a, true
				break
			}
		}
	}
	if !found {
		return w, apperrors.ErrAgentNotFound
	}
	if p.Remote != nil {
		if m, l, ok := p.Remote.RemoteOwner(id); ok {
			if by.FromMachine {
				return w, ErrGoesOn
			}
			w.machine, w.localID = m, l
		}
	}
	return w, nil
}

func (s *Service) remote(ctx context.Context, p Parts, by access.Caller, w where, what, path string) (port.Answer, error) {
	return p.Remote.Read(ctx, w.machine, port.Request{By: by.String(), Scope: string(by.Scope), Agent: w.localID, What: what, Path: path})
}

// audit writes the line for a read that went through (a refused or failed
// one has the bus's line, or another machine's request line).
func (s *Service) audit(p Parts, by access.Caller, action string, err error, detail string) {
	if p.Audit == nil || err != nil {
		return
	}
	p.Audit(by.String(), action, 200, detail)
}

// Summary answers the resultget query.
func (s *Service) Summary(ctx context.Context, q resultget.ResultGetQuery) (results.Summary, error) {
	p := s.parts()
	w, err := s.find(p, q.Caller, q.AgentID)
	if err != nil {
		return results.Summary{}, err
	}
	if w.machine != "" {
		ans, err := s.remote(ctx, p, q.Caller, w, port.WhatSummary, "")
		if err != nil {
			return results.Summary{}, err
		}
		if ans.Summary == nil {
			return results.Summary{}, badAnswer(w.machine)
		}
		sum := results.CleanSummary(*ans.Summary)
		sum.Agent, sum.Machine = q.AgentID, w.machine
		return sum, nil
	}
	if p.Folder == nil {
		return results.Summary{}, ErrNoFolder
	}
	sum, err := p.Folder.Summary(ctx, w.a.Cwd)
	if q.Caller.FromMachine {
		s.audit(p, q.Caller, route(q, q.AgentID), err, "results summary")
	}
	if err != nil {
		return results.Summary{}, notThere(err)
	}
	sum.Agent = q.AgentID
	sum.Answer, sum.At, sum.Links = w.a.LastAnswer, w.a.LastAnswerAt, w.a.Results
	return sum, nil
}

// Diff answers the resultdiff query.
func (s *Service) Diff(ctx context.Context, q resultdiff.ResultDiffQuery) (results.Diff, error) {
	p := s.parts()
	w, err := s.find(p, q.Caller, q.AgentID)
	if err != nil {
		return results.Diff{}, err
	}
	if w.machine != "" {
		ans, err := s.remote(ctx, p, q.Caller, w, port.WhatDiff, "")
		if err != nil {
			return results.Diff{}, err
		}
		if ans.Diff == nil {
			return results.Diff{}, badAnswer(w.machine)
		}
		d := *ans.Diff
		if len(d.Text) > results.MaxDiff {
			d.Cut = true
		}
		d.Text = results.Clean(d.Text, results.MaxDiff, true)
		return d, nil
	}
	if p.Folder == nil {
		return results.Diff{}, ErrNoFolder
	}
	d, err := p.Folder.Diff(ctx, w.a.Cwd)
	s.audit(p, q.Caller, route(q, q.AgentID), err, fmt.Sprintf("diff, %d bytes", len(d.Text)))
	if err != nil {
		return results.Diff{}, notThere(err)
	}
	return d, nil
}

// File answers the resultfile query. The path is checked here before it
// goes anywhere, and again by the machine that reads it.
func (s *Service) File(ctx context.Context, q resultfile.ResultFileQuery) (results.File, error) {
	rel, err := results.CleanPath(q.Path)
	if err != nil {
		return results.File{}, apperrors.Invalid(err)
	}
	p := s.parts()
	w, err := s.find(p, q.Caller, q.AgentID)
	if err != nil {
		return results.File{}, err
	}
	if w.machine != "" {
		ans, err := s.remote(ctx, p, q.Caller, w, port.WhatFile, rel)
		if err != nil {
			return results.File{}, err
		}
		f := ans.File
		if f == nil || f.Path != rel || len(f.Data) > results.MaxFile || f.Size != int64(len(f.Data)) {
			return results.File{}, badAnswer(w.machine)
		}
		return *f, nil
	}
	if p.Folder == nil {
		return results.File{}, ErrNoFolder
	}
	f, err := p.Folder.File(w.a.Cwd, rel)
	s.audit(p, q.Caller, route(q, q.AgentID), err, fmt.Sprintf("%s, %d bytes", rel, len(f.Data)))
	if err != nil {
		return results.File{}, notThere(err)
	}
	return f, nil
}

// route is the query's route with the agent's id in it, as the audit log
// names a call.
func route(q interface{ Name() string }, id string) string {
	return strings.Replace(q.Name(), "{id}", id, 1)
}

func badAnswer(machine string) error {
	return apperrors.Refuse(502, machine+" sent an answer that isn't one")
}

// notThere is a folder read's error as the API says it: a path refused is
// a bad request, a file or folder that isn't there is missing, no git or a
// file too big can't be done now; anything else (git failed) as it is.
func notThere(err error) error {
	switch {
	case errors.Is(err, results.ErrBadPath), errors.Is(err, results.ErrSecret):
		return apperrors.Invalid(err)
	case errors.Is(err, port.ErrNoFolder), errors.Is(err, port.ErrNotFile):
		return apperrors.With(apperrors.ErrMissing, err.Error())
	case errors.Is(err, port.ErrNoRepo), errors.Is(err, port.ErrTooBig), errors.Is(err, port.ErrTooWide), errors.Is(err, port.ErrUnsafeRepo), errors.Is(err, port.ErrPathOutside):
		return apperrors.With(apperrors.ErrConflict, err.Error())
	}
	return err
}
