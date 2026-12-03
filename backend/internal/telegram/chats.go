package telegram

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Chat kinds and what the bot can read in one.
const (
	KindDM         = "dm"
	KindGroup      = "group"
	KindSupergroup = "supergroup"

	AnswersTelegram = "telegram" // the default: a chat gets answers to what it sent
	AnswersMirror   = "mirror"   // also the turns typed in the deck, as You: and Agent:

	ReadAll      = "all"      // every message: a private chat, or a group where the bot is an admin
	ReadCommands = "commands" // a group where the bot isn't an admin (any more): only commands reach it
	ReadUnknown  = "unknown"
)

// ChatLink is one chat the bridge's bot serves: the private chat with the
// paired account, or a group it linked with /link. Each goes to its own
// agent. An entry is only ever made by the paired account (pairing, or
// /link in a group where the bot is an admin), never because someone added
// the bot somewhere.
type ChatLink struct {
	ChatID     int64     `json:"chatId"`
	Kind       string    `json:"kind"`
	Title      string    `json:"title,omitempty"` // cleaned: a group's title is anyone's text
	Agent      string    `json:"agent,omitempty"`
	AgentTitle string    `json:"agentTitle,omitempty"` // last known, kept after it ends
	LinkedAt   time.Time `json:"linkedAt,omitzero"`
	Left       bool      `json:"left,omitempty"`      // the bot was removed: its batches are held
	ReadState  string    `json:"readState,omitempty"` // all, commands or unknown
	Answers    string    `json:"answers,omitempty"`   // telegram (""), or mirror
}

// chat is the entry for a chat id, or nil.
func (c Config) chat(id int64) *ChatLink {
	for i := range c.Chats {
		if c.Chats[i].ChatID == id {
			return &c.Chats[i]
		}
	}
	return nil
}

// clone is a copy with its own chats, safe to read after the lock is let go.
func (c Config) clone() Config {
	c.Chats = append([]ChatLink(nil), c.Chats...)
	return c
}

// ensureDM: once paired, the private chat is an entry (its id is the user's),
// and an agent linked before pairing moves into it.
func (c *Config) ensureDM(now time.Time) {
	if c.UserID == 0 {
		return
	}
	d := c.chat(c.UserID)
	if d == nil {
		c.Chats = append(c.Chats, ChatLink{ChatID: c.UserID, Kind: KindDM, LinkedAt: now, ReadState: ReadAll})
		d = &c.Chats[len(c.Chats)-1]
	}
	if t := clip(clean(c.UserName), 128); t != "" {
		d.Title = t
	}
	if c.Agent != "" {
		d.Agent, d.AgentTitle = c.Agent, c.AgentTitle
	}
	c.Agent, c.AgentTitle = "", ""
}

// DMAgent is the agent the private chat goes to (before pairing: the one
// linked ahead of it) and its title.
func (c Config) DMAgent() (string, string) {
	if d := c.chat(c.UserID); c.UserID != 0 && d != nil {
		return d.Agent, d.AgentTitle
	}
	return c.Agent, c.AgentTitle
}

// setDM links the private chat (or, before pairing, the bridge) to agent.
func (c *Config) setDM(agent, title string) {
	if d := c.chat(c.UserID); c.UserID != 0 && d != nil {
		d.Agent, d.AgentTitle = agent, title
		return
	}
	c.Agent, c.AgentTitle = agent, title
}

// unpair keeps the private chat's agent for whoever pairs next.
func (c *Config) unpair() {
	c.Agent, c.AgentTitle = c.DMAgent()
	c.UserID, c.UserName = 0, ""
}

// retitle keeps agent's title in every chat linked to it.
func (c *Config) retitle(agent, title string) {
	if c.Agent == agent {
		c.AgentTitle = title
	}
	for i := range c.Chats {
		if c.Chats[i].Agent == agent {
			c.Chats[i].AgentTitle = title
		}
	}
}

// chatQ is one chat's batches: the open one and those waiting, oldest
// first. A chat that holds never blocks another chat.
type chatQ struct {
	open    *Batch
	queue   []*Batch
	timer   *time.Timer
	retry   *time.Timer
	ignored int // messages from accounts that aren't paired, since the service started
}

func (b *Bridge) q(chat int64) *chatQ {
	if b.chats == nil {
		b.chats = map[int64]*chatQ{}
	}
	q := b.chats[chat]
	if q == nil {
		q = &chatQ{}
		b.chats[chat] = q
	}
	return q
}

// chatIDs is every chat with batches, in a stable order (b.mu held).
func (b *Bridge) chatIDs() []int64 {
	ids := make([]int64, 0, len(b.chats))
	for id := range b.chats {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (b *Bridge) chatInbox(chat int64) string {
	return filepath.Join(b.Inbox, strconv.FormatInt(chat, 10))
}

// SetBot tells the bridge its bot's id (from getMe), for asking whether it
// is an admin of a group.
func (b *Bridge) SetBot(me User) {
	b.mu.Lock()
	b.botID = me.ID
	b.mu.Unlock()
}

// readState asks whether the bot is an admin of a group: groups run with
// the bot as an admin, so it sees every message there.
func (b *Bridge) readState(ctx context.Context, chat int64) string {
	b.mu.Lock()
	bot := b.botID
	b.mu.Unlock()
	if bot == 0 {
		return ReadUnknown
	}
	st, err := b.API.ChatMember(ctx, chat, bot)
	switch {
	case err != nil:
		b.logf("chat %d: asking whether the bot is an admin: %v", chat, err)
		return ReadUnknown
	case st == "administrator" || st == "creator":
		return ReadAll
	}
	return ReadCommands
}

// notAdmin is what to do when the bot isn't an admin of a group.
const notAdmin = "I'm not an admin of this group, so I only see commands here. Make me an admin: group settings, Administrators, Add Admin, then pick me."

// group handles a message in a group or supergroup. Only the paired account
// counts; anyone else is counted and ignored without an answer, and their
// text is never kept or logged.
func (b *Bridge) group(ctx context.Context, m *Message, cmd, arg string) error {
	cfg := b.Config()
	if cfg.UserID == 0 || m.From.ID != cfg.UserID {
		b.stranger(m.Chat.ID)
		return nil
	}
	link := cfg.chat(m.Chat.ID)
	switch cmd {
	case "/start", "/help":
		if arg != "" && cmd == "/start" { // a pairing code shows to every member here
			b.reply(ctx, cfg.UserID, "Pairing works only in our private chat, not in a group: send /start <code> here.")
			return nil
		}
		if link != nil {
			b.reply(ctx, m.Chat.ID, "Messages here go to "+agentText(link.Agent)+". /status shows where things stand.")
		}
		return nil
	case "/link":
		return b.linkGroup(ctx, m)
	case "/status":
		if link != nil {
			b.reply(ctx, m.Chat.ID, b.statusText(m.Chat.ID))
		}
		return nil
	}
	if link == nil || link.Left {
		return nil // not linked: nothing kept
	}
	return b.add(m)
}

// linkGroup makes a group a chat of this bridge (the paired account sent
// /link there), or brings back one the bot had left.
func (b *Bridge) linkGroup(ctx context.Context, m *Message) error {
	kind := KindGroup
	if m.Chat.Type == "supergroup" {
		kind = KindSupergroup
	}
	read := b.readState(ctx, m.Chat.ID)
	if read == ReadUnknown {
		b.reply(ctx, m.Chat.ID, "I couldn't check whether I'm an admin here. Send /link again in a moment.")
		return nil
	}
	var agent string
	if err := b.Update(func(c *Config) {
		l := c.chat(m.Chat.ID)
		if l == nil {
			c.Chats = append(c.Chats, ChatLink{ChatID: m.Chat.ID, LinkedAt: b.now()})
			l = &c.Chats[len(c.Chats)-1]
		}
		l.Kind, l.Title, l.Left, l.ReadState = kind, clip(clean(m.Chat.Title), 128), false, read
		agent = l.Agent
	}); err != nil {
		return err
	}
	b.logf("chat %d: linked (%s, reads %s)", m.Chat.ID, kind, read)
	msg := "Linked. Messages here go to " + agentText(agent) + "."
	switch {
	case read != ReadAll:
		// Listed, so agentctl telegram chats shows it, but no agent can be
		// picked until the bot is an admin (my_chat_member says when).
		msg = notAdmin + " Then link it to an agent: agentctl telegram link <agent id> --chat " + strconv.FormatInt(m.Chat.ID, 10)
	case agent == "":
		msg = fmt.Sprintf("Linked. Point it at an agent: agentctl telegram link <agent id> --chat %d", m.Chat.ID)
	}
	b.reply(ctx, m.Chat.ID, msg)
	return nil
}

// stranger counts a message from an account that isn't paired, by chat;
// only the chat id and the count are logged.
func (b *Bridge) stranger(chat int64) {
	b.mu.Lock()
	if day := b.now().Format("2006-01-02"); day != b.ignoredDay {
		b.ignoredDay, b.ignoredToday = day, 0
	}
	b.ignoredToday++
	b.ignored++
	n := b.ignored
	q := b.q(chat)
	q.ignored++
	in := q.ignored
	b.mu.Unlock()
	if n == 1 || n%50 == 0 || in == 1 {
		b.logf("ignored %d message(s) from accounts that aren't paired (%d in chat %d)", n, in, chat)
	}
}

// member handles the bot's own membership of a chat changing. It only ever
// updates an existing entry. Added by anyone else to a group that isn't
// linked, the bot leaves at once.
func (b *Bridge) member(ctx context.Context, u *ChatMemberUpdated) error {
	if u.Chat.Type != "group" && u.Chat.Type != "supergroup" {
		return nil
	}
	cfg := b.Config()
	in := u.New.Status != "left" && u.New.Status != "kicked"
	if cfg.chat(u.Chat.ID) == nil {
		if in && (cfg.UserID == 0 || u.From.ID != cfg.UserID) {
			b.logf("chat %d: added by an account that isn't paired; leaving it", u.Chat.ID)
			if err := b.API.LeaveChat(ctx, u.Chat.ID); err != nil {
				b.logf("chat %d: leaving: %v", u.Chat.ID, err)
			}
		}
		return nil
	}
	read := ReadCommands
	if u.New.Status == "administrator" || u.New.Status == "creator" {
		read = ReadAll
	}
	err := b.Update(func(c *Config) {
		if l := c.chat(u.Chat.ID); l != nil {
			l.Left = !in
			if in {
				l.ReadState = read
			}
		}
	})
	if !in {
		b.logf("chat %d: the bot was removed; its messages are held", u.Chat.ID)
	} else {
		b.logf("chat %d: the bot is %s there (reads %s)", u.Chat.ID, u.New.Status, read)
		go b.process()
	}
	return err
}

// migrate follows a group that became a supergroup (a new chat id): its
// entry, its inbox and its waiting batches move to the new id.
func (b *Bridge) migrate(from, to int64) error {
	if from == to {
		return nil
	}
	b.work.Lock()
	defer b.work.Unlock()
	cfg := b.Config()
	if cfg.chat(from) == nil {
		return nil // already moved (both chats announce it)
	}
	if err := mergeDir(b.chatInbox(from), b.chatInbox(to)); err != nil {
		return err
	}
	b.mu.Lock()
	if q := b.chats[from]; q != nil {
		delete(b.chats, from)
		nq := b.q(to)
		if q.timer != nil {
			q.timer.Stop()
		}
		if q.retry != nil {
			q.retry.Stop()
		}
		for _, bt := range append(q.queue, q.open) {
			if bt != nil {
				bt.Chat = to
				// mergeDir's "-2" suffix on a name clash isn't followed here; a
				// clash needs the same second and message id in both chats.
				bt.dir = filepath.Join(b.chatInbox(to), filepath.Base(filepath.Dir(bt.dir)), filepath.Base(bt.dir))
			}
		}
		nq.queue = append(nq.queue, q.queue...)
		if q.open != nil {
			q.open.State = stateReady
			nq.queue = append(nq.queue, q.open)
		}
		nq.ignored += q.ignored
	}
	b.mu.Unlock()
	err := b.Update(func(c *Config) {
		if l := c.chat(from); l != nil {
			if c.chat(to) == nil {
				l.ChatID, l.Kind = to, KindSupergroup
				return
			}
			if n := c.chat(to); n.Agent == "" { // linked again before the move: keep the old link's agent
				n.Agent, n.AgentTitle = l.Agent, l.AgentTitle
			}
			kept := c.Chats[:0]
			for _, x := range c.Chats {
				if x.ChatID != from {
					kept = append(kept, x)
				}
			}
			c.Chats = kept
		}
	})
	b.logf("chat %d became supergroup %d: its link and inbox moved", from, to)
	go b.process()
	return err
}

// mergeDir moves everything in src into dst: whole day folders when dst has
// none, else batch by batch; a batch whose name dst has already gets a
// suffix (both are kept). src is removed when empty.
func mergeDir(src, dst string) error {
	days, err := os.ReadDir(src)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	for _, day := range days {
		if !day.IsDir() {
			continue
		}
		from, to := filepath.Join(src, day.Name()), filepath.Join(dst, day.Name())
		if _, err := os.Stat(to); os.IsNotExist(err) {
			if err := os.Rename(from, to); err != nil {
				return err
			}
			continue
		}
		batches, err := os.ReadDir(from)
		if err != nil {
			return err
		}
		for _, bt := range batches {
			target := filepath.Join(to, bt.Name())
			for i := 2; ; i++ {
				if _, err := os.Stat(target); os.IsNotExist(err) {
					break
				}
				target = filepath.Join(to, bt.Name()+"-"+strconv.Itoa(i))
			}
			if err := os.Rename(filepath.Join(from, bt.Name()), target); err != nil {
				return err
			}
		}
		os.Remove(from)
	}
	os.Remove(src)
	return nil
}

// AdminState asks Telegram whether the bot is an admin of a group now, and
// keeps the answer: all, commands or unknown (Telegram couldn't be asked).
func (b *Bridge) AdminState(ctx context.Context, chat int64) string {
	read := b.readState(ctx, chat)
	if read != ReadUnknown {
		if err := b.Update(func(c *Config) {
			if l := c.chat(chat); l != nil {
				l.ReadState = read
			}
		}); err != nil {
			b.logf("chat %d: %v", chat, err)
		}
	}
	return read
}

// LinkChat points one chat at an agent ("" unlinks it) and delivers what it
// held, in order. It returns how many messages went.
func (b *Bridge) LinkChat(chat int64, agent, title string) (int, error) {
	if err := b.Load(); err != nil {
		return 0, err
	}
	before := b.waitingMessages(chat)
	if err := b.Update(func(c *Config) {
		if l := c.chat(chat); l != nil {
			l.Agent, l.AgentTitle = agent, title
		}
	}); err != nil {
		return 0, err
	}
	b.process()
	return before - b.waitingMessages(chat), nil
}

func (b *Bridge) waitingMessages(chat int64) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	if q := b.chats[chat]; q != nil {
		for _, bt := range q.queue {
			n += len(bt.Messages)
		}
	}
	return n
}

// chatName is how a chat shows in answers and logs.
func chatName(l *ChatLink) string {
	if l == nil {
		return "this chat"
	}
	if l.Kind == KindDM {
		return "our private chat"
	}
	if t := strings.TrimSpace(l.Title); t != "" {
		return t
	}
	return strconv.FormatInt(l.ChatID, 10)
}
