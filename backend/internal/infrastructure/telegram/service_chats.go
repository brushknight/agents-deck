package telegram

import (
	"context"
	"fmt"
	chatrule "github.com/brushknight/agents-deck/backend/internal/domain/chat"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// resolveChat finds a bridge's chat by its Telegram id or its title (any
// case). A title must match one chat exactly; otherwise the error names
// the chats it could mean.
func resolveChat(cfg Config, q string) (*chatrule.Link, error) {
	q = strings.TrimSpace(q)
	if id, err := strconv.ParseInt(q, 10, 64); err == nil {
		if l := cfg.chat(id); l != nil {
			return l, nil
		}
		return nil, fmt.Errorf("No chat with the id %d. Run agentctl telegram chats for the list.", id)
	}
	var exact, close []*chatrule.Link
	for i := range cfg.Chats {
		l := &cfg.Chats[i]
		t := strings.ToLower(l.Title)
		switch {
		case t == strings.ToLower(q):
			exact = append(exact, l)
		case q != "" && strings.Contains(t, strings.ToLower(q)):
			close = append(close, l)
		}
	}
	switch {
	case len(exact) == 1:
		return exact[0], nil
	case len(exact) > 1:
		return nil, ambiguous(q, exact)
	case len(close) > 1:
		return nil, ambiguous(q, close)
	case len(close) == 1:
		return nil, fmt.Errorf("No chat called %q. Close: %s. Run agentctl telegram chats for the list.", q, close[0].Title)
	}
	return nil, fmt.Errorf("No chat called %q. Run agentctl telegram chats for the list.", q)
}

func ambiguous(q string, ls []*chatrule.Link) error {
	var names []string
	for _, l := range ls {
		names = append(names, fmt.Sprintf("%s (%s, %d)", l.Title, KindLabel(l.Kind), l.ChatID))
	}
	return fmt.Errorf("%q matches %d chats: %s.\nUse the full title or the id: --chat %d", q, len(ls), strings.Join(names, ", "), ls[0].ChatID)
}

// KindLabel is how a chat's kind shows: direct or group.
func KindLabel(kind string) string {
	if kind == chatrule.KindDM {
		return "direct"
	}
	return "group"
}

// chatOp is link, unlink or answers for one chat.
func (s *Service) chatOp(ctx context.Context, id string, req Request, x *extra) (int, string, extra) {
	cfg, _ := s.config(id)
	r := s.runOf(id)
	if r != nil {
		cfg = r.bridge.Config()
	}
	var l *chatrule.Link
	var err error
	switch {
	case req.Chat != "":
		l, err = resolveChat(cfg, req.Chat)
	case len(cfg.Chats) == 1:
		l = &cfg.Chats[0]
	case len(cfg.Chats) == 0:
		err = fmt.Errorf("bridge %s has no chats yet: pair it (agentctl telegram pair), or send /link in a group", id)
	default:
		err = fmt.Errorf("bridge %s has %d chats: say which with --chat <title or id> (agentctl telegram chats lists them)", id, len(cfg.Chats))
	}
	if err != nil {
		return http.StatusBadRequest, err.Error(), *x
	}
	chat := l.ChatID
	x.chat = chat
	set := func(f func(*chatrule.Link)) error {
		return s.update(id, func(c *Config) {
			if l := c.chat(chat); l != nil {
				f(l)
			}
		})
	}
	switch req.Op {
	case "drop":
		b, err := s.bridgeFor(id)
		if err != nil {
			return http.StatusInternalServerError, err.Error(), *x
		}
		n, err := b.DropChat(chat)
		if err != nil {
			return http.StatusInternalServerError, err.Error(), *x
		}
		x.dropped = n
	case "forget":
		// A group the bot was removed from leaves the list; what it held
		// goes too. What was delivered stays in its inbox.
		if !l.Left {
			return http.StatusConflict, l.Title + " is still a chat of the bot: unlink it instead (forget is for a group the bot was removed from)", *x
		}
		b, err := s.bridgeFor(id)
		if err != nil {
			return http.StatusInternalServerError, err.Error(), *x
		}
		n, err := b.DropChat(chat)
		if err != nil {
			return http.StatusInternalServerError, err.Error(), *x
		}
		x.dropped = n
		if err := b.Update(func(c *Config) {
			c.Chats = slices.DeleteFunc(c.Chats, func(l chatrule.Link) bool { return l.ChatID == chat })
		}); err != nil {
			return http.StatusInternalServerError, err.Error(), *x
		}
		x.forgot = &ChatStatus{Link: *l}
		s.logf("telegram %s: chat %d forgotten", id, chat)
		s.changed()
	case "check":
		if l.Kind == chatrule.KindDM {
			return http.StatusBadRequest, "check is for a group: whether the bot is an admin there", *x
		}
		if r == nil {
			return http.StatusConflict, "the bridge isn't running, so Telegram can't be asked", *x
		}
		if r.bridge.Check(ctx, chat) == chatrule.ReadUnknown {
			return http.StatusServiceUnavailable, "Couldn't ask Telegram about " + l.Title + ". Try again in a moment.", *x
		}
	case "answers":
		mode := strings.ToLower(strings.TrimSpace(req.Answers))
		if mode != chatrule.AnswersTelegram && mode != chatrule.AnswersMirror {
			return http.StatusBadRequest, `answers is "telegram" (replies to what the chat sent) or "mirror" (everything)`, *x
		}
		if mode == chatrule.AnswersTelegram {
			mode = ""
		}
		if err := set(func(l *chatrule.Link) { l.Answers = mode }); err != nil {
			return http.StatusInternalServerError, err.Error(), *x
		}
		s.logf("telegram %s: chat %d answers %s", id, chat, req.Answers)
	case "unlink":
		x.unlinked = l.Agent
		if r != nil {
			if _, err := r.bridge.LinkChat(chat, "", ""); err != nil {
				return http.StatusInternalServerError, err.Error(), *x
			}
		} else if err := set(func(l *chatrule.Link) { l.Agent, l.AgentTitle = "", "" }); err != nil {
			return http.StatusInternalServerError, err.Error(), *x
		}
		s.logf("telegram %s: chat %d unlinked", id, chat)
	case "link":
		if req.Agent == "" {
			return http.StatusBadRequest, "which agent? agentctl telegram link <agent id> --chat <title or id>", *x
		}
		title := ""
		if s.Agent != nil {
			info, ok := s.Agent(req.Agent)
			if !ok {
				return http.StatusNotFound, "there's no agent " + req.Agent + " on the deck", *x
			}
			if info.Ended {
				return http.StatusConflict, req.Agent + " has ended: link an agent that runs", *x
			}
			title = info.Title
		}
		if !l.IsApproved() {
			return http.StatusConflict, l.Title + " is waiting for approval: approve it first (agentctl telegram approve --chat " + strconv.FormatInt(chat, 10) + ")", *x
		}
		if l.Kind != chatrule.KindDM {
			if code, msg := s.checkAdmin(ctx, id, r, l); code != http.StatusOK {
				return code, msg, *x
			}
		}
		if r != nil {
			n, err := r.bridge.LinkChat(chat, req.Agent, title)
			if err != nil {
				return http.StatusInternalServerError, err.Error(), *x
			}
			x.messages = n
		} else if err := set(func(l *chatrule.Link) { l.Agent, l.AgentTitle = req.Agent, title }); err != nil {
			return http.StatusInternalServerError, err.Error(), *x
		}
		s.logf("telegram %s: chat %d linked to %s", id, chat, req.Agent)
	}
	return http.StatusOK, "", *x
}

// checkAdmin: a group's chat can only get an agent while the bot is an
// admin there. With the bridge running, Telegram is asked now.
func (s *Service) checkAdmin(ctx context.Context, id string, r *run, l *chatrule.Link) (int, string) {
	read := l.ReadState
	bot := "The bot"
	if r != nil {
		read = r.bridge.AdminState(ctx, l.ChatID)
		s.mu.Lock()
		if r.name != "" {
			bot = r.name
		}
		s.mu.Unlock()
	}
	switch read {
	case chatrule.ReadAll:
		return http.StatusOK, ""
	case chatrule.ReadUnknown:
		return http.StatusServiceUnavailable, "Couldn't ask Telegram whether " + bot + " is an admin in " + l.Title + ". Try again in a moment."
	}
	return http.StatusConflict, bot + " isn't an admin in " + l.Title + ", so it would only see commands.\n" +
		"Make it an admin: the group › Edit › Administrators › Add administrator › " + bot + ". Then run this again."
}

// approval is approve or deny for a chat that waits. Only this computer
// can do either: the handler is served on the unix socket and on
// 127.0.0.1 with the session cookie, never on the device listener, and no
// MCP tool calls it.
func (s *Service) approval(ctx context.Context, id string, req Request, x *extra) (int, string, extra) {
	cfg, _ := s.config(id)
	r := s.runOf(id)
	if r != nil {
		cfg = r.bridge.Config()
	}
	var l *chatrule.Link
	if req.Chat != "" {
		var err error
		if l, err = resolveChat(cfg, req.Chat); err != nil {
			return http.StatusBadRequest, err.Error(), *x
		}
		if l.IsApproved() {
			return http.StatusConflict, l.Title + " is already approved", *x
		}
	} else {
		var waiting []*chatrule.Link
		for i := range cfg.Chats {
			if !cfg.Chats[i].IsApproved() {
				waiting = append(waiting, &cfg.Chats[i])
			}
		}
		switch len(waiting) {
		case 0:
			return http.StatusConflict, "no chat is waiting for approval", *x
		case 1:
			l = waiting[0]
		default:
			return http.StatusBadRequest, fmt.Sprintf("%d chats are waiting: say which with --chat <title or id> (agentctl telegram chats lists them)", len(waiting)), *x
		}
	}
	chat := *l
	x.chat = chat.ChatID
	if req.Op == "approve" && chat.Kind == chatrule.KindDM && cfg.UserID != 0 && cfg.UserID != chat.FromID {
		return http.StatusConflict, "this bridge is already paired with another account: pair again first (agentctl telegram pair)", *x
	}
	var err error
	switch {
	case r != nil && req.Op == "approve":
		err = r.bridge.Approve(ctx, chat.ChatID)
	case r != nil:
		err = r.bridge.Deny(ctx, chat.ChatID)
	case req.Op == "approve": // not running: the config only; the chat isn't told
		err = s.update(id, func(c *Config) { c.approveChat(chat.ChatID, time.Now()) })
	default:
		err = s.update(id, func(c *Config) { c.denyChat(chat.ChatID, time.Now()) })
	}
	if err != nil {
		return http.StatusInternalServerError, err.Error(), *x
	}
	if req.Op == "deny" {
		x.denied = &ChatStatus{Link: chat}
	}
	s.logf("telegram %s: chat %d %sd", id, chat.ChatID, req.Op)
	return http.StatusOK, "", *x
}
