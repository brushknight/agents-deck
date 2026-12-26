package server

// Starting an agent (POST /v1/agents, MCP start_agent, Deck Link
// StartAgent): its first prompt once it is ready, and a start or a restore
// on another machine of the workspace (multi-node), which the machine
// service sends there now, with who asked and their scope.

import (
	"context"
	"errors"
	"log"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentprompt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/queuecancel"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	queuesvc "github.com/brushknight/agents-deck/backend/internal/application/services/queue"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// startMachines is the workspace as a start or a restore sees it: the
// machine service, over this server's node.
type startMachines struct{ s *Server }

func (m startMachines) Self() string { return m.s.machineService().Self() }

func (m startMachines) Where(name string) (agentsvc.Machine, bool) {
	ms := m.s.machineService()
	t, ok := ms.Lookup(name)
	if !ok && ms.IsSelf(name) {
		// This machine, by its name or a tag the others give it.
		return agentsvc.Machine{Name: ms.Self(), Reachable: true}, true
	}
	return agentsvc.Machine{Name: t.Name, Tag: t.Tag, Reachable: t.Reachable, AwaySince: t.AwaySince}, ok
}

// Send sends the call there and writes the forward's audit line, as a
// call for another machine's agent has one.
func (m startMachines) Send(ctx context.Context, by access.Caller, machine, method, path string, body []byte) (int, []byte, error) {
	a, err := m.s.machineService().Send(ctx, by, machine, method, path, body)
	entry := auditForward(by, method, path, machine, a.Code, err)
	if m.s.Audit != nil {
		m.s.Audit.Log(entry)
	}
	if err != nil {
		return 0, nil, err
	}
	return a.Code, a.Body, nil
}

// machinesPart is the workspace for the start and deck services; nil
// where this machine runs no node.
func (s *Server) machinesPart() agentsvc.Machines {
	if s.Node == nil {
		return nil
	}
	return startMachines{s}
}

// firstLater sends a new agent its first prompt as by's, once it is ready
// (agentsvc.SendFirst), after the start answered: kept in its queue file at
// once, so a deck restart meanwhile doesn't lose it, and typed in through
// the bus, audited, under the agent's lock.
func (s *Server) firstLater(id, text string, by access.Caller) {
	st, _ := s.Ctl.(controller.Starter)
	if st == nil {
		return
	}
	send1 := func(mode prompt.SendMode, keep bool) (string, error) {
		sent, err := bus.Send[agentprompt.AgentPromptCommand, queuesvc.Sent](context.Background(), s.Commands(),
			agentprompt.AgentPromptCommand{AgentID: id, Text: text, Mode: mode, Keep: keep, Caller: by})
		return sent.ID, err
	}
	q := agentsvc.FirstQueue{
		Keep: func() (string, error) { return send1(prompt.Queue, true) },
		TakeBack: func(qid string) (bool, error) {
			_, err := bus.Send[queuecancel.QueueCancelCommand, struct{}](context.Background(), s.Commands(),
				queuecancel.QueueCancelCommand{AgentID: id, QueueID: qid, Caller: by})
			if errors.Is(err, apperrors.ErrNoQueued) {
				return false, nil
			}
			return err == nil, err
		},
	}
	go func() {
		f, err := agentsvc.SendFirst(st, id, func(mode prompt.SendMode) (string, error) { return send1(mode, false) }, q)
		switch {
		case err != nil:
			log.Printf("agent %s: first prompt not sent: %v", id, err)
		case !f.Prompted:
			log.Printf("agent %s: first prompt queued: %s", id, f.Note())
		}
	}()
}
