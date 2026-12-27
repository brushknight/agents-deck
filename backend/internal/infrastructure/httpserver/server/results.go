package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/resultdiff"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/resultfile"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/resultget"
	resultsport "github.com/brushknight/agents-deck/backend/internal/application/ports/out/results"
	resultsvc "github.com/brushknight/agents-deck/backend/internal/application/services/results"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/machine"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/results"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// resultsService reads agents' results: this machine's from their folders
// (ResultsFolder), other machines' over the node link.
func (s *Server) resultsService() *resultsvc.Service {
	return resultsvc.NewService(func() resultsvc.Parts {
		p := resultsvc.Parts{
			Agents: func(by access.Caller) []model.Agent { // as GET /v1/state gives them to by
				viewer := by.String()
				if viewer == "" {
					viewer = "local"
				}
				d := s.DeckModel()
				return d.View(d.Snapshot(), viewer).Agents
			},
			Folder: s.ResultsFolder,
			Audit: func(who, action string, status int, detail string) {
				if s.Audit != nil {
					s.Audit.Log(devices.AuditEntry{Device: who, Action: action, Status: status, Detail: detail})
				}
			},
		}
		if s.Node != nil {
			p.Remote = s.Node
		}
		return p
	})
}

// readForMachine answers a read of one of this machine's agents' results
// that another machine (from) sent: who asked there holds no more here
// than their scope there and what this machine lets from do
// (machine.Scope), the query checks that scope as any other caller's, and
// the read never goes on to a third machine (FromMachine). A line says who
// asked; the service writes what was read.
func (s *Server) readForMachine(ctx context.Context, from devices.Device, r resultsport.Request) (int, []byte) {
	action := "results " + r.What + " for " + r.Agent
	if s.Audit != nil {
		s.Audit.Log(devices.AuditEntry{Device: from.Name, Action: action, Detail: "from " + from.Name + ", asked by " + r.By})
	}
	scope, ok := machine.Scope(r.Scope, from.Scope)
	if !ok {
		return httpapi.ErrorBody(http.StatusBadRequest, "no such scope")
	}
	from.Scope = scope
	by := deviceCaller(from).Holding(scope, access.Network)
	by.FromMachine = true
	ctx, cancel := context.WithTimeout(ctx, 55*time.Second)
	defer cancel()
	var ans resultsport.Answer
	var err error
	switch r.What {
	case resultsport.WhatSummary:
		var v results.Summary
		v, err = bus.Ask[resultget.ResultGetQuery, results.Summary](ctx, s.Commands(), resultget.ResultGetQuery{AgentID: r.Agent, Caller: by})
		ans.Summary = &v
	case resultsport.WhatDiff:
		var v results.Diff
		v, err = bus.Ask[resultdiff.ResultDiffQuery, results.Diff](ctx, s.Commands(), resultdiff.ResultDiffQuery{AgentID: r.Agent, Caller: by})
		ans.Diff = &v
	case resultsport.WhatFile:
		var v results.File
		v, err = bus.Ask[resultfile.ResultFileQuery, results.File](ctx, s.Commands(), resultfile.ResultFileQuery{AgentID: r.Agent, Path: r.Path, Caller: by})
		ans.File = &v
	default:
		return httpapi.ErrorBody(http.StatusBadRequest, "no such read")
	}
	if err != nil {
		var refused *bus.RefusedError
		detail := "not read: " + err.Error()
		if errors.As(err, &refused) {
			detail = "refused: " + string(refused.By.Scope) + ", needs " + string(refused.Need)
		}
		if s.Audit != nil {
			s.Audit.Log(devices.AuditEntry{Device: from.Name, Action: action, Status: httpapi.StatusOf(err), Detail: detail})
		}
		return httpapi.ErrorBody(httpapi.StatusOf(err), err.Error())
	}
	return httpapi.JSONBody(http.StatusOK, ans)
}
