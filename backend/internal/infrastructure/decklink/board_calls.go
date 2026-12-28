package decklink

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	machinerule "github.com/brushknight/agents-deck/backend/internal/domain/machine"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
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
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	queuesvc "github.com/brushknight/agents-deck/backend/internal/application/services/queue"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/links"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// How a Deck Link board's command reaches the deck: the board's session
// builds the command or query from its frame and hands it here, with the
// body the frame stands for. It goes on the bus with the board as the
// caller, and is answered, audited and recorded as the web API's route for
// it answered the board when frames were replayed through the API: the route's audit line
// (its method and path, the HTTP status, the detail) and traffic, its body
// limits and words, a call for another machine's agent sent there, and the
// answer as the route's status and JSON body, which the session turns into
// its reply frame.

// boardRoute is the web API route a board's command stands for.
type boardRoute struct {
	method  string
	path    string // as the route was called: each id escaped (url.PathEscape)
	body    any    // the body as the frame gave it; nil: none
	limit   int    // the most of the body the route read (0: no limit)
	tooLong string // the route's answer to a body past limit
}

// BoardCall runs board d's command or query m, with the body its frame
// stands for (the route's JSON body; nil: none), and answers as the route
// answered: its status, and its JSON body (an "error" on failure). A
// message no frame sends is 400 "not a command".
func (s deckCalls) call(d devices.Device, m bus.Message, body any) (int, []byte) {
	if m.By() != d.Caller() {
		// The bus checks the message's caller: it must be the board, with
		// the scope the registry gives it, never one the frame names.
		return errorBody(http.StatusInternalServerError, "the command's caller isn't the board")
	}
	switch m := m.(type) {
	case deckstate.DeckStateQuery:
		return boardAsk(s, d, "/v1/state", m, func(model.State) any { return nil })
	case hatlist.HatListQuery:
		return boardAsk(s, d, "/v1/hats", m, hatsBody)
	case sessionlist.SessionListQuery:
		return boardAsk(s, d, "/v1/live", m, func(l any) any { return map[string]any{"sessions": l} })
	case linklist.LinkListQuery:
		return boardAsk(s, d, "/v1/links", m, func(ls []links.Pair) any { return map[string]any{"links": ls} })
	case queuelist.QueueListQuery:
		return boardAsk(s, d, agentRoute(m.AgentID, "queue"), m, queueBody)
	case agentanswer.AgentAnswerCommand:
		return boardSend[agentanswer.AgentAnswerCommand, agentsvc.Done](s, d, boardRoute{method: http.MethodPost,
			path: agentRoute(m.AgentID, "answer"), body: body, limit: 4096, tooLong: apperrors.BadJSON}, m, nil, nil)
	case agentprompt.AgentPromptCommand:
		return boardPrompt(s, d, m, body)
	case queuecancel.QueueCancelCommand:
		return boardSend(s, d, boardRoute{method: http.MethodPost,
			path: agentRoute(m.AgentID, "queue/"+url.PathEscape(m.QueueID)+"/cancel")}, m, nil,
			func(struct{}) (int, any, string) { return http.StatusNoContent, nil, "cancelled " + m.QueueID })
	case agentfocus.AgentFocusCommand:
		return boardSend[agentfocus.AgentFocusCommand, agentsvc.Done](s, d, postTo(agentRoute(m.AgentID, "focus")), m, nil, nil)
	case agentinterrupt.AgentInterruptCommand:
		return boardSend[agentinterrupt.AgentInterruptCommand, agentsvc.Done](s, d, postTo(agentRoute(m.AgentID, "interrupt")), m, nil, nil)
	case agentdismiss.AgentDismissCommand:
		return boardSend[agentdismiss.AgentDismissCommand, agentsvc.Done](s, d, postTo(agentRoute(m.AgentID, "dismiss")), m, nil, nil)
	case agentresume.AgentResumeCommand:
		return boardSend[agentresume.AgentResumeCommand, agentsvc.Done](s, d, postTo(agentRoute(m.AgentID, "resume")), m, nil, nil)
	case pethatch.PetHatchCommand:
		return boardSend[pethatch.PetHatchCommand, agentsvc.Done](s, d, postTo(agentRoute(m.AgentID, "pet/hatch")), m, nil, nil)
	case agenthandoff.AgentHandoffCommand:
		return boardSend(s, d, boardRoute{method: http.MethodPost, path: agentRoute(m.AgentID, "handoff"), body: body,
			limit: 1024, tooLong: apperrors.HandoffBodyHelp}, m,
			func(m *agenthandoff.AgentHandoffCommand) error {
				return wordsIf(m.Account == "", apperrors.HandoffBodyHelp)
			},
			func(id string) (int, any, string) { return http.StatusOK, map[string]string{"id": id}, "" })
	case agentmove.AgentMoveCommand:
		return boardSend[agentmove.AgentMoveCommand, agentsvc.Done](s, d, boardRoute{method: http.MethodPost,
			path: agentRoute(m.AgentID, "move"), body: body, limit: 1024, tooLong: apperrors.MoveBodyHelp}, m,
			func(m *agentmove.AgentMoveCommand) error {
				return wordsIf(m.Slot < 0 || m.Slot > store.MaxSlot, apperrors.MoveBodyHelp)
			}, nil)
	case agentattention.AgentAttentionCommand:
		return boardSend[agentattention.AgentAttentionCommand, agentsvc.Done](s, d, boardRoute{method: http.MethodPost,
			path: agentRoute(m.AgentID, "attention"), body: body, limit: 1024, tooLong: apperrors.AttentionBodyHelp}, m,
			func(m *agentattention.AgentAttentionCommand) error {
				return wordsIf(m.Spot < 1 || m.Spot > store.AttentionSpots, apperrors.AttentionBodyHelp)
			}, nil)
	case deckorder.DeckOrderCommand:
		return boardSend[deckorder.DeckOrderCommand, agentsvc.Done](s, d, boardRoute{method: http.MethodPost,
			path: "/v1/order", body: body, limit: 16384, tooLong: apperrors.OrderBodyHelp}, m,
			func(m *deckorder.DeckOrderCommand) error { return wordsIf(len(m.IDs) == 0, apperrors.OrderBodyHelp) }, nil)
	case magicview.MagicViewCommand:
		return boardSend[magicview.MagicViewCommand, agentsvc.Done](s, d, boardRoute{method: http.MethodPost,
			path: "/v1/magic/view", body: body, limit: 4096, tooLong: apperrors.MagicBodyHelp}, m,
			func(m *magicview.MagicViewCommand) error {
				if m.IDs == nil {
					return errors.New(apperrors.MagicBodyHelp)
				}
				if len(m.IDs) > apperrors.StashMax {
					m.IDs = m.IDs[:apperrors.StashMax]
				}
				return nil
			}, nil)
	case stashtake.StashTakeCommand:
		return boardSend[stashtake.StashTakeCommand, agentsvc.Done](s, d, boardRoute{method: http.MethodPost,
			path: "/v1/stash", body: body, limit: 4096, tooLong: apperrors.StashBodyHelp}, m,
			func(m *stashtake.StashTakeCommand) error {
				if m.IDs == nil && !m.All {
					return errors.New(apperrors.StashBodyHelp)
				}
				return wordsIf(len(m.IDs) > apperrors.StashMax, apperrors.StashTooMany)
			}, nil)
	case hatset.HatSetCommand:
		return boardSend[hatset.HatSetCommand, agentsvc.Done](s, d, boardRoute{method: http.MethodPost,
			path: "/v1/hats", body: body, limit: 4096, tooLong: apperrors.FolderHatBodyHelp}, m,
			func(m *hatset.HatSetCommand) error { return wordsIf(m.Folder == "", apperrors.FolderHatBodyHelp) }, nil)
	case hatset.AgentHatSetCommand:
		return boardSend[hatset.AgentHatSetCommand, agentsvc.Done](s, d, boardRoute{method: http.MethodPost,
			path: agentRoute(m.AgentID, "hat"), body: body, limit: 4096, tooLong: apperrors.AgentHatBodyHelp}, m, nil, nil)
	case sessionadd.SessionAddCommand:
		// The body is optional and only ever {"slot": n}, well inside the
		// 1 KiB the route reads.
		return boardSend[sessionadd.SessionAddCommand, agentsvc.Done](s, d, boardRoute{method: http.MethodPost,
			path: "/v1/live/" + url.PathEscape(m.SessionID) + "/add", body: body}, m,
			func(m *sessionadd.SessionAddCommand) error {
				if m.Slot < 0 || m.Slot > store.MaxSlot {
					m.Slot = -1 // the slot is optional: one out of range is none
				}
				return nil
			}, nil)
	case agentstart.AgentStartCommand:
		return boardSend(s, d, boardRoute{method: http.MethodPost, path: "/v1/agents", body: body,
			limit: apperrors.StartBodyMax, tooLong: apperrors.StartBodyHelp}, m, nil,
			func(r agentsvc.Started) (int, any, string) {
				out := map[string]any{"id": r.ID, "tool": r.Tool, "folder": r.Folder, "prompted": r.Prompted}
				note := "started " + r.ID
				if r.Machine != "" {
					out["machine"], note = r.Machine, note+" on "+r.Machine
				}
				if r.Why != "" {
					out["why"], note = r.Why, note+" ("+r.Why+")"
				}
				return http.StatusAccepted, out, note
			})
	case sessionsrestore.SessionsRestoreCommand:
		// The body is optional; one past the limit is refused, as the route
		// refuses it, never read as none (every lost agent).
		return boardSend(s, d, boardRoute{method: http.MethodPost, path: "/v1/restore", body: body,
			limit: apperrors.RestoreBodyMax, tooLong: apperrors.RestoreBodyHelp}, m, nil,
			func(res any) (int, any, string) { return http.StatusOK, map[string]any{"results": res}, "" })
	}
	return errorBody(http.StatusBadRequest, "not a command")
}

// BoardRead answers board d's read of a route with no query on the bus
// yet (GET /v1/machines, GET /v1/accounts), as the route answered it.
func (s deckCalls) read(d devices.Device, route string) (int, []byte) {
	var v any
	switch route {
	case "/v1/machines":
		v = s.Machines()
	case "/v1/accounts":
		v = map[string]any{"accounts": accountList()}
	default:
		return errorBody(http.StatusBadRequest, "not a command")
	}
	if need := s.Need(http.MethodGet, route); !d.Scope.Allows(need) {
		return s.boardRefused(d, http.MethodGet, route, need)
	}
	defer s.seen(d)
	return jsonBody(http.StatusOK, v)
}

// boardPrompt sends a prompt as POST /v1/agents/{id}/prompt read it: the
// mode the frame gave (c.Mode: "", queue or type), with "interrupt" from
// the body; the text checked once the caller is.
func boardPrompt(s deckCalls, d devices.Device, c agentprompt.AgentPromptCommand, body any) (int, []byte) {
	route := boardRoute{method: http.MethodPost, path: agentRoute(c.AgentID, "prompt"), body: body,
		limit: 3 * prompt.MaxBytes, tooLong: apperrors.PromptBodyHelp}
	raw, _ := json.Marshal(body)
	var in struct {
		Interrupt bool `json:"interrupt"`
	}
	_ = json.Unmarshal(raw, &in)
	var sent agentprompt.AgentPromptCommand
	return boardSend(s, d, route, c,
		func(c *agentprompt.AgentPromptCommand) (err error) {
			switch {
			case c.Mode == "" && in.Interrupt:
				c.Mode = prompt.Interrupt
			case c.Mode == "":
				c.Mode = prompt.Now
			case !c.Mode.Valid():
				return errors.New(apperrors.ModeHelp)
			case in.Interrupt && c.Mode != prompt.Interrupt:
				return errors.New(apperrors.InterruptModeHelp)
			}
			c.Text, err = cleanPrompt(c.Text)
			sent = *c
			return err
		},
		func(r queuesvc.Sent) (int, any, string) {
			code, note := promptAnswer(sent, r)
			switch code {
			case http.StatusOK:
				return code, map[string]any{"status": "sent"}, note
			case http.StatusAccepted:
				return code, map[string]any{"status": "queued", "id": r.ID, "position": r.Position}, note
			}
			return code, nil, note
		})
}

// boardSend sends board d's command m as route, in the order the replayed
// route took for it: the caller's scope, another machine's agent (the
// call goes there), a path the API's mux sends elsewhere, the body as the
// route read it, ready (what the route checks before it sends, a 400),
// then the command, under the route's one audit line. reply is the
// status, JSON body and audit detail of a command that went through (nil:
// 204, none).
func boardSend[M bus.Message, R any](s deckCalls, d devices.Device, route boardRoute, m M,
	ready func(*M) error, reply func(R) (int, any, string)) (int, []byte) {
	p, code, out, done := s.boardCheck(d, route.method, route.path, m)
	if done {
		return code, out
	}
	defer s.seen(d)
	raw, _ := json.Marshal(route.body)
	if route.body == nil {
		raw = nil
	}
	if code, out, ok := s.boardElsewhere(d, route.method, route.path, p, raw); ok {
		return code, out
	}
	who := d.Caller().String()
	if route.limit > 0 && len(raw) > route.limit {
		s.LogCall(who, route.method, p, http.StatusBadRequest, "")
		return errorBody(http.StatusBadRequest, route.tooLong)
	}
	if ready != nil {
		if err := ready(&m); err != nil {
			s.LogCall(who, route.method, p, http.StatusBadRequest, "")
			return errorBody(http.StatusBadRequest, err.Error())
		}
	}
	// The line is the route's, written here; the bus leaves it to its
	// caller, as it does for the API's own requests.
	ctx := bus.WithAudited(bus.WithLockWait(context.Background(), s.LockWait()))
	r, err := bus.Send[M, R](ctx, s.Commands(), m)
	if err != nil {
		code, out := errorBody(statusOf(err), err.Error())
		s.LogCall(who, route.method, p, code, "")
		return code, out
	}
	code, v, note := http.StatusNoContent, any(nil), ""
	if reply != nil {
		code, v, note = reply(r)
	}
	s.LogCall(who, route.method, p, code, note)
	if v == nil {
		return code, nil
	}
	return jsonBody(code, v)
}

// boardAsk runs board d's query m as GET route ran it; body is the route's
// JSON answer (nil: none). A read writes no audit line.
func boardAsk[M bus.Message, R any](s deckCalls, d devices.Device, route string, m M, body func(R) any) (int, []byte) {
	p, code, out, done := s.boardCheck(d, http.MethodGet, route, m)
	if done {
		return code, out
	}
	defer s.seen(d)
	if code, out, ok := s.boardElsewhere(d, http.MethodGet, route, p, nil); ok {
		return code, out
	}
	r, err := bus.Ask[M, R](bus.WithLockWait(context.Background(), s.LockWait()), s.Commands(), m)
	if err != nil {
		return errorBody(statusOf(err), err.Error())
	}
	if v := body(r); v != nil {
		return jsonBody(http.StatusOK, v)
	}
	return http.StatusOK, nil
}

// boardCheck checks board d's call before anything it sent is read: the
// path as the route read it (decoded, p), and the board's scope. When every
// id in the path is one the deck makes, the bus checks the board's caller
// against what m needs (the same as the route needs); otherwise the path
// gets the scope the API read from it, so a "/" in an id still asks for
// admin. done: refused (one audit line), or a path that doesn't read.
func (s deckCalls) boardCheck(d devices.Device, method, route string, m bus.Message) (p string, code int, out []byte, done bool) {
	u, err := url.ParseRequestURI(route)
	if err != nil {
		out, _ = json.Marshal(map[string]string{"error": "bad path"})
		return "", http.StatusBadRequest, out, true
	}
	p = u.Path
	if !machinerule.ShapedPath(p) {
		if need := s.Need(method, p); !d.Scope.Allows(need) {
			code, out = s.boardRefused(d, method, p, need)
			return p, code, out, true
		}
	}
	var refused *bus.RefusedError
	if err := bus.Check(m); errors.As(err, &refused) {
		code, out = s.boardRefused(d, method, p, refused.Need)
		return p, code, out, true
	}
	return p, 0, nil, false
}

// boardRefused refuses board d a call beyond its scope, as the route did:
// one audit line, and the board's name and scope in the words.
func (s deckCalls) boardRefused(d devices.Device, method, p string, need access.Scope) (int, []byte) {
	s.AuditRefused(d, method, p, need)
	b, _ := json.Marshal(map[string]string{"error": d.Name + " may " + string(d.Scope) + ", this needs " + string(need)})
	return http.StatusForbidden, b
}

// boardElsewhere answers a call the API's mux didn't send to its route:
// one for another machine's agent goes there (ForwardCall sends only the
// calls the deck makes, and refuses the rest with "bad path"), and a path
// with an empty, "." or ".." id was redirected (307 since Go 1.27, 301
// before) to its cleaned path
// (the redirect's HTML page, which a board never read, isn't kept), and one
// with an id of just "/" matched no route (404, nothing ran: the mux's
// text page has no error a board reads either).
// Either way the route's line is written, as audited wrote it. ok: answered.
func (s deckCalls) boardElsewhere(d devices.Device, method, route, p string, raw []byte) (code int, out []byte, ok bool) {
	if id, rest, remote := s.RemoteAgent(p); remote {
		code, out = s.RemoteCall(d, method, p, id, rest, raw)
		return code, out, true
	}
	code = http.StatusTemporaryRedirect // what net/http's mux answers since Go 1.27
	switch {
	case slices.Contains(strings.Split(route, "/"), "%2F"):
		code = http.StatusNotFound
	case path.Clean(route) == route:
		return 0, nil, false
	}
	if method != http.MethodGet {
		s.LogCall(d.Caller().String(), method, p, code, "")
	}
	return code, nil, true
}

func postTo(path string) boardRoute { return boardRoute{method: http.MethodPost, path: path} }

// agentRoute is the path of an agent's call, its id escaped as a board's
// frame named it to the API.
func agentRoute(id, call string) string { return "/v1/agents/" + url.PathEscape(id) + "/" + call }

func wordsIf(bad bool, words string) error {
	if bad {
		return errors.New(words)
	}
	return nil
}
