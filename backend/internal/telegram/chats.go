package telegram

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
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

	// A chat's approval. Only an approved chat reaches an agent; a chat
	// with no mark is pending, so a mistake fails closed.
	Approved = "approved"
	Pending  = "pending"
)

// ChatLink is one chat the bridge's bot serves: the private chat with the
// paired account, or a group it linked with /link. Each goes to its own
// agent. An entry is only ever made by a right pairing code or by the
// paired account's /link, never because someone added the bot somewhere,
// and it waits (pending) until it is approved on this computer.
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
	// Members: a group's member count, the bot included, as Telegram said on
	// /link or the last check (0: not known).
	Members int `json:"members,omitempty"`
	// Approval: approved, else pending. RequestedAt: when it asked;
	// ApprovedAt: when it was approved. FromID and FromName: the account
	// that asked (the right code, or /link), its name cleaned.
	Approval    string    `json:"approval,omitempty"`
	RequestedAt time.Time `json:"requestedAt,omitzero"`
	ApprovedAt  time.Time `json:"approvedAt,omitzero"`
	FromID      int64     `json:"fromId,omitempty"`
	FromName    string    `json:"fromName,omitempty"`
}

// IsApproved: the chat may reach an agent.
func (l *ChatLink) IsApproved() bool { return l != nil && l.Approval == Approved }

func (l *ChatLink) approve(now time.Time) {
	if l.Approval != Approved {
		l.Approval, l.ApprovedAt = Approved, now
	}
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

// clone is a copy with its own chats and senders, safe to read after the
// lock is let go.
func (c Config) clone() Config {
	c.Chats = append([]ChatLink(nil), c.Chats...)
	c.Senders = append([]Sender(nil), c.Senders...)
	return c
}

// ensureDM: once paired, the private chat is an entry (its id is the user's),
// and an agent linked before pairing moves into it. It is approved: the
// user id is only ever set by an approval or by agentctl on this computer.
func (c *Config) ensureDM(now time.Time) {
	if c.UserID == 0 {
		return
	}
	d := c.chat(c.UserID)
	if d == nil {
		c.Chats = append(c.Chats, ChatLink{ChatID: c.UserID, Kind: KindDM, LinkedAt: now, ReadState: ReadAll})
		d = &c.Chats[len(c.Chats)-1]
	}
	d.approve(now)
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

// unpair keeps the private chat's agent for whoever pairs next, and drops
// a private chat still waiting for approval.
func (c *Config) unpair() {
	c.Agent, c.AgentTitle = c.DMAgent()
	c.UserID, c.UserName = 0, ""
	c.Chats = slices.DeleteFunc(c.Chats, func(l ChatLink) bool { return l.Kind == KindDM && !l.IsApproved() })
}

// pendingDM is the private chat waiting for approval from account id, or nil.
func (c Config) pendingDM(id int64) *ChatLink {
	if l := c.chat(id); l != nil && l.Kind == KindDM && !l.IsApproved() {
		return l
	}
	return nil
}

// approveChat approves a waiting chat; a private chat pairs the account
// that asked. It returns the chat's kind, "" when none was waiting.
func (c *Config) approveChat(chat int64, now time.Time) string {
	l := c.chat(chat)
	if l == nil || l.IsApproved() {
		return ""
	}
	if l.Kind == KindDM {
		c.UserID, c.UserName = l.FromID, l.FromName
	}
	l.approve(now)
	return l.Kind
}

// denyChat removes a waiting chat and ignores who asked for 24 hours: the
// account for a private chat, only the group for a group (never the paired
// account). False when none was waiting.
func (c *Config) denyChat(chat int64, now time.Time) bool {
	l := c.chat(chat)
	if l == nil || l.IsApproved() {
		return false
	}
	if l.Kind == KindDM {
		c.block(userKey(l.FromID), l.FromName, now)
	} else {
		c.block(chatKey(chat), l.Title, now)
	}
	c.Chats = slices.DeleteFunc(c.Chats, func(l ChatLink) bool { return l.ChatID == chat })
	return true
}

// approveAll marks every chat approved: the chats a file had before
// approval existed were all made by the paired account.
func approveAll(cfgs []Config, now time.Time) {
	for i := range cfgs {
		for j := range cfgs[i].Chats {
			l := &cfgs[i].Chats[j]
			if l.Approval != Approved {
				l.Approval, l.ApprovedAt = Approved, cmp.Or(l.LinkedAt, now)
			}
		}
	}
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

// group handles a message in a group or supergroup. Only the paired account
// counts; anyone else is counted and ignored without an answer, and their
// text is never kept or logged.
func (b *Bridge) group(ctx context.Context, m *Message, cmd, arg string) error {
	cfg := b.Config()
	if cfg.UserID == 0 && cmd == "/link" && cfg.pendingDM(m.From.ID) != nil {
		// The account that sent the right code, before its direct chat is
		// approved: told there, nothing posted in the group.
		b.sayEvery(ctx, &b.saidFirst, m.From.ID, m.From.ID, txtApproveDMFirst)
		return nil
	}
	if cfg.UserID == 0 || m.From.ID != cfg.UserID {
		b.stranger(m.Chat.ID)
		if cmd == "/start" || cmd == "/link" { // counted, never answered in a group
			return b.failed(m)
		}
		return nil
	}
	link := cfg.chat(m.Chat.ID)
	switch {
	case cmd == "/start" && arg != "": // a pairing code shows to every member here
		b.reply(ctx, cfg.UserID, txtPairInGroup)
		return nil
	case cmd == "/link":
		return b.linkGroup(ctx, m)
	case link != nil && !link.IsApproved(): // waiting: nothing kept, the bot says so now and then
		b.awaiting(ctx, m.Chat.ID, txtGroupAwaiting)
		return nil
	}
	switch cmd {
	case "/start", "/help":
		if link != nil {
			b.reply(ctx, m.Chat.ID, txtGroupHelp(b.nameOf(link.Agent, link.AgentTitle)))
		}
		return nil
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
// /link there), or brings back one the bot had left. A new group waits for
// approval on this computer: other members can reach its agent too.
func (b *Bridge) linkGroup(ctx context.Context, m *Message) error {
	if l := b.Config().chat(m.Chat.ID); l != nil && !l.IsApproved() {
		b.awaiting(ctx, m.Chat.ID, txtGroupAwaiting)
		return nil
	}
	kind := KindGroup
	if m.Chat.Type == "supergroup" {
		kind = KindSupergroup
	}
	read := b.readState(ctx, m.Chat.ID)
	if read == ReadUnknown {
		b.reply(ctx, m.Chat.ID, txtAdminUnknown)
		return nil
	}
	members := b.members(ctx, m.Chat.ID)
	var agent, title string
	var approved bool
	if err := b.Update(func(c *Config) {
		l := c.chat(m.Chat.ID)
		if l == nil {
			now := b.now()
			c.Chats = append(c.Chats, ChatLink{ChatID: m.Chat.ID, LinkedAt: now, Approval: Pending, RequestedAt: now,
				FromID: m.From.ID, FromName: clip(clean(m.From.Name()), 64)})
			l = &c.Chats[len(c.Chats)-1]
		}
		l.Kind, l.Title, l.Left, l.ReadState = kind, clip(clean(m.Chat.Title), 128), false, read
		if members > 0 {
			l.Members = members
		}
		agent, title, approved = l.Agent, l.AgentTitle, l.IsApproved()
	}); err != nil {
		return err
	}
	if !approved {
		b.logf("chat %d: waiting for approval (%s, reads %s)", m.Chat.ID, kind, read)
		b.changed()
		b.awaiting(ctx, m.Chat.ID, txtGroupAwaiting)
		return nil
	}
	b.logf("chat %d: linked (%s, reads %s)", m.Chat.ID, kind, read)
	msg := txtLinked(b.nameOf(agent, title))
	switch {
	case read != ReadAll:
		// Listed, so agentctl telegram chats shows it, but no agent can be
		// picked until the bot is an admin (my_chat_member says when).
		msg = txtLinkNotAdmin
	case agent == "":
		msg = txtLinkedNoAgent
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
		b.spawn(func() { b.process() })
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
	b.spawn(func() { b.process() })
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

// Check asks Telegram again whether the bot is an admin of a group, and how
// many members it has, and keeps both. It returns the read state.
func (b *Bridge) Check(ctx context.Context, chat int64) string {
	read := b.AdminState(ctx, chat)
	if n := b.members(ctx, chat); n > 0 {
		if err := b.Update(func(c *Config) {
			if l := c.chat(chat); l != nil {
				l.Members = n
			}
		}); err != nil {
			b.logf("chat %d: %v", chat, err)
		}
	}
	return read
}

// members is a group's member count; 0 when Telegram couldn't say.
func (b *Bridge) members(ctx context.Context, chat int64) int {
	n, err := b.API.MemberCount(ctx, chat)
	if err != nil {
		b.logf("chat %d: asking how many members it has: %v", chat, err)
		return 0
	}
	return n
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
