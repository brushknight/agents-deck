package decklink

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentanswer"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentattention"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentdismiss"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentfocus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agenthandoff"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentinterrupt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentmove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentprompt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentresume"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentstart"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/deckorder"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/hatset"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/magicview"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/pethatch"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/queuecancel"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/sessionadd"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/sessionsrestore"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/stashtake"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/deckstate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/hatlist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/linklist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/queuelist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/sessionlist"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
	"github.com/brushknight/agents-deck/backend/internal/domain/redact"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/decklink/linkpb"
)

// ---- commands -------------------------------------------------------------

// Commands are the commands and queries on the bus behind each Deck Link
// command (Frame field name). Each one's Name is the web API route it
// stands for: the parity test checks them against docs/protocol.md and
// link.proto, and checks that each frame sends what is listed here.
var Commands = map[string][]bus.Message{
	"get_state":      {deckstate.DeckStateQuery{}},
	"list_hats":      {hatlist.HatListQuery{}},
	"list_live":      {sessionlist.SessionListQuery{}},
	"answer":         {agentanswer.AgentAnswerCommand{}},
	"focus":          {agentfocus.AgentFocusCommand{}},
	"interrupt":      {agentinterrupt.AgentInterruptCommand{}},
	"send_prompt":    {agentprompt.AgentPromptCommand{}},
	"queue":          {queuelist.QueueListQuery{}, queuecancel.QueueCancelCommand{}},
	"get_links":      {linklist.LinkListQuery{}},
	"dismiss":        {agentdismiss.AgentDismissCommand{}},
	"resume":         {agentresume.AgentResumeCommand{}},
	"move":           {agentmove.AgentMoveCommand{}},
	"move_attention": {agentattention.AgentAttentionCommand{}},
	"stash":          {stashtake.StashTakeCommand{}},
	"magic_view":     {magicview.MagicViewCommand{}},
	"order":          {deckorder.DeckOrderCommand{}},
	"restore":        {sessionsrestore.SessionsRestoreCommand{}},
	"set_hat":        {hatset.AgentHatSetCommand{}, hatset.HatSetCommand{}},
	"add_live":       {sessionadd.SessionAddCommand{}},
	"handoff":        {agenthandoff.AgentHandoffCommand{}},
	"hatch_pet":      {pethatch.PetHatchCommand{}},
	"start_agent":    {agentstart.AgentStartCommand{}},
}

// Reads are the Deck Link commands whose web API route has no query on the
// bus yet, and that route: a read every scope may make. The machines get
// their query with the node behind the bus, the accounts with the
// settings.
var Reads = map[string]string{
	"list_machines": "GET /v1/machines",
	"list_accounts": "GET /v1/accounts",
}

// Routes are the web API routes behind the Deck Link commands, sorted.
func Routes() []string {
	var out []string
	for _, ms := range Commands {
		for _, m := range ms {
			out = append(out, m.Name())
		}
	}
	for _, r := range Reads {
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}

// command runs a board's command: it builds the command or query from the
// frame, with the board as the caller, and the deck runs it on its bus as
// the web API's route for it; the answer becomes a Result or a typed reply.
func (s *Session) command(f *linkpb.Frame) error {
	by := s.dev.Caller()
	var m bus.Message
	var body any // the route's body the frame stands for
	switch b := f.Body.(type) {
	case *linkpb.Frame_GetState:
		if code, out := s.Deck.Call(s.dev, deckstate.DeckStateQuery{Caller: by}, nil); code != http.StatusOK {
			return s.result(f.Seq, code, errText(out))
		}
		if s.sub != nil {
			if err := s.push(true); err != nil {
				return err
			}
		}
		return s.result(f.Seq, http.StatusNoContent, "")
	case *linkpb.Frame_ListHats:
		return s.typed(f.Seq, hatlist.HatListQuery{Caller: by}, func(raw []byte) *linkpb.Frame {
			var r struct {
				Shapes, Colors []string
				Overrides      map[string]struct{ Shape, Color string }
			}
			_ = json.Unmarshal(raw, &r)
			h := &linkpb.HatList{Shapes: r.Shapes, Colors: r.Colors}
			folders := make([]string, 0, len(r.Overrides))
			for k := range r.Overrides {
				folders = append(folders, k)
			}
			sort.Strings(folders)
			for _, k := range folders {
				h.Overrides = append(h.Overrides, &linkpb.HatOverride{Folder: k, Shape: r.Overrides[k].Shape, Color: r.Overrides[k].Color})
			}
			return &linkpb.Frame{Body: &linkpb.Frame_HatList{HatList: h}}
		})
	case *linkpb.Frame_ListLive:
		return s.typed(f.Seq, sessionlist.SessionListQuery{Caller: by}, func(raw []byte) *linkpb.Frame {
			var r struct {
				Sessions []struct {
					SessionID, Title, Cwd, Folder string
					Started                       time.Time
					OnBoard, Background           bool
				}
			}
			_ = json.Unmarshal(raw, &r)
			l := &linkpb.LiveSessions{}
			for _, x := range r.Sessions {
				l.Sessions = append(l.Sessions, &linkpb.LiveSession{SessionId: x.SessionID, Title: x.Title, Cwd: x.Cwd,
					Folder: x.Folder, StartedMs: ms(x.Started), OnBoard: x.OnBoard, Background: x.Background})
			}
			return &linkpb.Frame{Body: &linkpb.Frame_LiveSessions{LiveSessions: l}}
		})
	case *linkpb.Frame_GetLinks:
		return s.typed(f.Seq, linklist.LinkListQuery{Caller: by}, func(raw []byte) *linkpb.Frame {
			var r struct{ Links [][2]string }
			_ = json.Unmarshal(raw, &r)
			l := &linkpb.LinkList{Total: uint32(len(r.Links))}
			for _, x := range r.Links[:min(len(r.Links), 16)] {
				a, at, _ := strings.Cut(x[0], "@")
				b, bt, _ := strings.Cut(x[1], "@")
				l.Links = append(l.Links, &linkpb.AgentLink{A: a, B: b, ATag: at, BTag: bt})
			}
			return &linkpb.Frame{Body: &linkpb.Frame_LinkList{LinkList: l}}
		})
	case *linkpb.Frame_ListMachines:
		return s.read(f.Seq, "/v1/machines", func(raw []byte) *linkpb.Frame {
			var r struct {
				Machines []struct {
					Name, Version     string
					Reachable, OneWay bool
					AwaySince         time.Time
					RttMs, Waiting    int
					Color             int
				}
			}
			_ = json.Unmarshal(raw, &r)
			l := &linkpb.MachineList{}
			for _, x := range r.Machines {
				l.Machines = append(l.Machines, &linkpb.MachineInfo{Name: x.Name, Reachable: x.Reachable,
					AwaySinceMs: uint64(max(ms(x.AwaySince), 0)), RttMs: uint32(x.RttMs), Version: x.Version, Waiting: uint32(x.Waiting), OneWay: x.OneWay, Color: uint32(max(x.Color, 0))})
			}
			return &linkpb.Frame{Body: &linkpb.Frame_MachineList{MachineList: l}}
		})
	case *linkpb.Frame_ListAccounts:
		return s.read(f.Seq, "/v1/accounts", func(raw []byte) *linkpb.Frame {
			var r struct {
				Accounts []struct {
					Name, Color string
					Default     bool
				}
			}
			_ = json.Unmarshal(raw, &r)
			l := &linkpb.AccountList{}
			for _, x := range r.Accounts {
				l.Accounts = append(l.Accounts, &linkpb.AccountInfo{Name: x.Name, Color: x.Color, IsDefault: x.Default})
			}
			return &linkpb.Frame{Body: &linkpb.Frame_AccountList{AccountList: l}}
		})
	case *linkpb.Frame_Restore:
		c := sessionsrestore.SessionsRestoreCommand{Caller: by}
		var in any
		if ids := b.Restore.AgentIds; len(ids) > 0 {
			c.IDs, in = ids, map[string][]string{"ids": ids}
		}
		code, out := s.Deck.Call(s.dev, c, in)
		if code != http.StatusOK {
			return s.result(f.Seq, code, errText(out))
		}
		var r struct {
			Results []struct{ ID, Title, Action, Error string }
		}
		_ = json.Unmarshal(out, &r)
		rr := &linkpb.RestoreResult{}
		for _, x := range r.Results {
			rr.Results = append(rr.Results, &linkpb.Restored{Id: x.ID, Title: x.Title, Action: x.Action, Error: x.Error})
		}
		return s.sendReply(f.Seq, &linkpb.Frame{Body: &linkpb.Frame_RestoreResult{RestoreResult: rr}})
	case *linkpb.Frame_Answer:
		a := b.Answer
		m, body = agentanswer.AgentAnswerCommand{AgentID: a.AgentId, PromptID: a.PromptId, Key: a.Key, Caller: by},
			map[string]string{"promptId": a.PromptId, "key": a.Key}
	case *linkpb.Frame_SendPrompt:
		sp := b.SendPrompt
		c := agentprompt.AgentPromptCommand{AgentID: sp.AgentId, Text: sp.Text, Caller: by} // no mode: now, or interrupt
		pb := map[string]any{"text": sp.Text, "interrupt": sp.Interrupt}
		switch sp.Mode {
		case linkpb.SendMode_SEND_INTERRUPT:
			pb["interrupt"] = true
		case linkpb.SendMode_SEND_QUEUE:
			c.Mode, pb["mode"] = prompt.Queue, "queue"
			if sp.Front {
				c.Front, pb["position"] = true, "front"
			}
		case linkpb.SendMode_SEND_TYPE:
			c.Mode, pb["mode"] = prompt.Type, "type"
		}
		m, body = c, pb
	case *linkpb.Frame_Queue:
		if b.Queue.CancelId != "" {
			m = queuecancel.QueueCancelCommand{AgentID: b.Queue.AgentId, QueueID: b.Queue.CancelId, Caller: by}
			break
		}
		return s.typed(f.Seq, queuelist.QueueListQuery{AgentID: b.Queue.AgentId, Caller: by}, func(raw []byte) *linkpb.Frame {
			var r struct {
				Queue []struct {
					ID, Text, By string
					QueuedAt     time.Time
				}
			}
			_ = json.Unmarshal(raw, &r)
			l := &linkpb.QueueList{Total: uint32(len(r.Queue))}
			for _, x := range r.Queue {
				l.Prompts = append(l.Prompts, &linkpb.QueuedPrompt{Id: x.ID, Text: redact.String(x.Text), By: x.By, QueuedAtMs: ms(x.QueuedAt)})
			}
			return &linkpb.Frame{Body: &linkpb.Frame_QueueList{QueueList: l}}
		})
	case *linkpb.Frame_Focus:
		m = agentfocus.AgentFocusCommand{AgentID: b.Focus.AgentId, Caller: by}
	case *linkpb.Frame_Interrupt:
		m = agentinterrupt.AgentInterruptCommand{AgentID: b.Interrupt.AgentId, Caller: by}
	case *linkpb.Frame_Dismiss:
		m = agentdismiss.AgentDismissCommand{AgentID: b.Dismiss.AgentId, Caller: by}
	case *linkpb.Frame_HatchPet:
		m = pethatch.PetHatchCommand{AgentID: b.HatchPet.AgentId, Caller: by}
	case *linkpb.Frame_Resume:
		m = agentresume.AgentResumeCommand{AgentID: b.Resume.AgentId, Caller: by}
	case *linkpb.Frame_Handoff:
		m, body = agenthandoff.AgentHandoffCommand{AgentID: b.Handoff.AgentId, Account: b.Handoff.Account, Caller: by},
			map[string]string{"account": b.Handoff.Account}
	case *linkpb.Frame_Move:
		slot := int(b.Move.Slot)
		m, body = agentmove.AgentMoveCommand{AgentID: b.Move.AgentId, Slot: slot, Caller: by}, map[string]int{"slot": slot}
	case *linkpb.Frame_MoveAttention:
		spot := int(b.MoveAttention.Slot)
		m, body = agentattention.AgentAttentionCommand{AgentID: b.MoveAttention.AgentId, Spot: spot, Caller: by}, map[string]int{"slot": spot}
	case *linkpb.Frame_Order:
		m, body = deckorder.DeckOrderCommand{IDs: b.Order.AgentIds, Caller: by}, map[string][]string{"ids": b.Order.AgentIds}
	case *linkpb.Frame_MagicView:
		ids := b.MagicView.AgentIds
		if ids == nil {
			ids = []string{}
		}
		m, body = magicview.MagicViewCommand{IDs: ids, Caller: by}, map[string][]string{"ids": ids}
	case *linkpb.Frame_Stash:
		ids := b.Stash.AgentIds
		if ids == nil {
			ids = []string{} // none: give them back
		}
		m, body = stashtake.StashTakeCommand{IDs: ids, All: b.Stash.All, Caller: by}, map[string]any{"ids": ids, "all": b.Stash.All}
	case *linkpb.Frame_SetHat:
		h := b.SetHat
		hb := map[string]any{"shape": h.Shape, "color": h.Color, "auto": h.Automatic}
		if h.AgentId != "" {
			m = hatset.AgentHatSetCommand{AgentID: h.AgentId, Shape: h.Shape, Color: h.Color, Auto: h.Automatic, Caller: by}
		} else {
			m = hatset.HatSetCommand{Folder: h.Folder, Shape: h.Shape, Color: h.Color, Auto: h.Automatic, Caller: by}
			hb["folder"] = h.Folder
		}
		body = hb
	case *linkpb.Frame_StartAgent:
		sa := b.StartAgent
		m = agentstart.AgentStartCommand{Project: sa.Project, Folder: sa.Folder, Tool: sa.Tool, Account: sa.Account,
			Title: sa.Title, Prompt: sa.Prompt, Machine: sa.Machine, SendFirst: true, Caller: by}
		body = map[string]string{"project": sa.Project, "folder": sa.Folder, "tool": sa.Tool, "account": sa.Account,
			"title": sa.Title, "prompt": sa.Prompt, "machine": sa.Machine}
	case *linkpb.Frame_AddLive:
		c := sessionadd.SessionAddCommand{SessionID: b.AddLive.SessionId, Slot: -1, Caller: by}
		if b.AddLive.Slot >= 0 {
			c.Slot, body = int(b.AddLive.Slot), map[string]int{"slot": int(b.AddLive.Slot)}
		}
		m = c
	default:
		return s.result(f.Seq, http.StatusBadRequest, "not a command")
	}
	code, out := s.Deck.Call(s.dev, m, body)
	return s.result(f.Seq, code, errText(out))
}

// typed runs a query and sends its typed reply (or a Result on failure).
func (s *Session) typed(seq uint32, q bus.Message, build func([]byte) *linkpb.Frame) error {
	code, out := s.Deck.Call(s.dev, q, nil)
	if code != http.StatusOK {
		return s.result(seq, code, errText(out))
	}
	return s.sendReply(seq, build(out))
}

// read is typed for a route with no query on the bus yet (Reads).
func (s *Session) read(seq uint32, route string, build func([]byte) *linkpb.Frame) error {
	code, out := s.Deck.Read(s.dev, route)
	if code != http.StatusOK {
		return s.result(seq, code, errText(out))
	}
	return s.sendReply(seq, build(out))
}
