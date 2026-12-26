package machine

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentdismiss"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentinterrupt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentprompt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentrank"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/queuecancel"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/queuelist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// fakeMachines is a workspace of one other machine, attic (tag a), that
// answers or keeps what it is sent.
type fakeMachines struct {
	away  bool      // attic can't be reached: a call that may wait waits, the rest fail
	since time.Time // since when, while away
	fail  error     // the outbox can't keep the call either
	sent  []machines.Call
	reply machines.Answer
}

func (f *fakeMachines) Self() string { return "studio" }

func (f *fakeMachines) States() []machines.State {
	return []machines.State{{Name: "attic", Reachable: !f.away, Version: "0.8.0"}}
}

func (f *fakeMachines) RemoteOwner(id string) (string, string, bool) {
	local, tag, ok := strings.Cut(id, "@")
	if !ok || tag != "a" {
		return "", "", false
	}
	return "attic", local, true
}

func (f *fakeMachines) Forward(_ context.Context, machine string, c machines.Call, wait bool) (machines.Answer, *machines.Call, int, error) {
	if machine != "attic" {
		return machines.Answer{}, nil, 0, errors.New("no such machine")
	}
	c.Key = "k" + string(rune('0'+len(f.sent)))
	f.sent = append(f.sent, c)
	switch {
	case f.fail != nil:
		return machines.Answer{}, nil, 0, f.fail
	case !f.away:
		a := f.reply
		a.Key = c.Key
		return a, nil, 0, nil
	case !wait:
		return machines.Answer{}, nil, 0, &machines.OutOfReach{Machine: "attic", Since: f.since}
	}
	return machines.Answer{}, &c, len(f.sent), nil
}

func (f *fakeMachines) Act(_ context.Context, machine string, c machines.Call) (machines.Answer, error) {
	if machine != "attic" {
		return machines.Answer{}, errors.New("no such machine")
	}
	c.Key = "k" + string(rune('0'+len(f.sent)))
	f.sent = append(f.sent, c)
	if f.away || f.fail != nil {
		return machines.Answer{}, errors.New("attic didn't answer")
	}
	a := f.reply
	a.Key = c.Key
	return a, nil
}

func (f *fakeMachines) SelfTags() []string { return nil }

func (f *fakeMachines) Tag(machine string) string {
	if machine == "attic" {
		return "a"
	}
	return ""
}

// localFocus is a command that works on this computer only, under an
// agent call's name (none is today: it proves the check holds if one is).
type localFocus struct{}

func (localFocus) Name() string            { return "POST /v1/agents/{id}/focus" }
func (localFocus) Need() access.Scope      { return access.View }
func (localFocus) Surface() access.Surface { return access.Local }
func (localFocus) By() access.Caller       { return access.Caller{} }

// commands are some of the bus's agent commands, as their zero values.
func commands() []bus.Message {
	out := []bus.Message{agentprompt.AgentPromptCommand{}, agentdismiss.AgentDismissCommand{}, agentrank.AgentRankCommand{},
		queuecancel.QueueCancelCommand{}, agentinterrupt.AgentInterruptCommand{}, queuelist.QueueListQuery{}, localFocus{}}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out
}

func service(f *fakeMachines) *Service {
	return NewService(func() Parts {
		p := Parts{Commands: commands}
		if f != nil {
			p.Machines = f
		}
		return p
	})
}
