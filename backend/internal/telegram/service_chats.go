package telegram

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// resolveChat finds a bridge's chat by its Telegram id or its title (any
// case). A title must match one chat exactly; otherwise the error names
// the chats it could mean.
func resolveChat(cfg Config, q string) (*ChatLink, error) {
	q = strings.TrimSpace(q)
	if id, err := strconv.ParseInt(q, 10, 64); err == nil {
		if l := cfg.chat(id); l != nil {
			return l, nil
		}
		return nil, fmt.Errorf("No chat with the id %d. Run agentctl telegram chats for the list.", id)
	}
	var exact, close []*ChatLink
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

func ambiguous(q string, ls []*ChatLink) error {
	var names []string
	for _, l := range ls {
		names = append(names, fmt.Sprintf("%s (%s, %d)", l.Title, KindLabel(l.Kind), l.ChatID))
	}
	return fmt.Errorf("%q matches %d chats: %s.\nUse the full title or the id: --chat %d", q, len(ls), strings.Join(names, ", "), ls[0].ChatID)
}

// KindLabel is how a chat's kind shows: direct or group.
func KindLabel(kind string) string {
	if kind == KindDM {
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
	var l *ChatLink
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
	set := func(f func(*ChatLink)) error {
		return s.update(id, func(c *Config) {
			if l := c.chat(chat); l != nil {
				f(l)
			}
		})
	}
	switch req.Op {
	case "answers":
		mode := strings.ToLower(strings.TrimSpace(req.Answers))
		if mode != AnswersTelegram && mode != AnswersMirror {
			return http.StatusBadRequest, `answers is "telegram" (replies to what the chat sent) or "mirror" (everything)`, *x
		}
		if mode == AnswersTelegram {
			mode = ""
		}
		if err := set(func(l *ChatLink) { l.Answers = mode }); err != nil {
			return http.StatusInternalServerError, err.Error(), *x
		}
		s.logf("telegram %s: chat %d answers %s", id, chat, req.Answers)
	case "unlink":
		x.unlinked = l.Agent
		if r != nil {
			if _, err := r.bridge.LinkChat(chat, "", ""); err != nil {
				return http.StatusInternalServerError, err.Error(), *x
			}
		} else if err := set(func(l *ChatLink) { l.Agent, l.AgentTitle = "", "" }); err != nil {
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
		if l.Kind != KindDM {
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
		} else if err := set(func(l *ChatLink) { l.Agent, l.AgentTitle = req.Agent, title }); err != nil {
			return http.StatusInternalServerError, err.Error(), *x
		}
		s.logf("telegram %s: chat %d linked to %s", id, chat, req.Agent)
	}
	return http.StatusOK, "", *x
}

// checkAdmin: a group's chat can only get an agent while the bot is an
// admin there. With the bridge running, Telegram is asked now.
func (s *Service) checkAdmin(ctx context.Context, id string, r *run, l *ChatLink) (int, string) {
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
	case ReadAll:
		return http.StatusOK, ""
	case ReadUnknown:
		return http.StatusServiceUnavailable, "Couldn't ask Telegram whether " + bot + " is an admin in " + l.Title + ". Try again in a moment."
	}
	return http.StatusConflict, bot + " isn't an admin in " + l.Title + ", so it would only see commands.\n" +
		"Make it an admin: the group › Edit › Administrators › Add administrator › " + bot + ". Then run this again."
}
