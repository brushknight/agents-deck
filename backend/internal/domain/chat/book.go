package chat

import (
	"cmp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Book is one bot's record of who may talk to the deck: the paired
// account, the pairing code waiting for it, its chats and the senders that
// failed to get in.
type Book struct {
	UserID     int64  // the one account the bot listens to; 0 before pairing
	UserName   string // its name
	Agent      string // before pairing only: the agent the private chat will go to
	AgentTitle string
	PairCode   string
	PairUntil  time.Time
	Chats      []Link
	Senders    Senders
}

// Chat is the link for a chat id, or nil.
func (b *Book) Chat(id int64) *Link {
	for i := range b.Chats {
		if b.Chats[i].ChatID == id {
			return &b.Chats[i]
		}
	}
	return nil
}

// Paired: account id is the paired account.
func (b *Book) Paired(id int64) bool { return b.UserID != 0 && id == b.UserID }

// EnsureDM: once paired, the private chat is a link (its id is the
// user's), and an agent linked before pairing moves into it. It is
// approved: the user id is only ever set by an approval or by agentctl on
// this computer.
func (b *Book) EnsureDM(now time.Time) {
	if b.UserID == 0 {
		return
	}
	d := b.Chat(b.UserID)
	if d == nil {
		b.Chats = append(b.Chats, Link{ChatID: b.UserID, Kind: KindDM, LinkedAt: now, ReadState: ReadAll})
		d = &b.Chats[len(b.Chats)-1]
	}
	d.Approve(now)
	if t := Clip(Clean(b.UserName), 128); t != "" {
		d.Title = t
	}
	if b.Agent != "" {
		d.Agent, d.AgentTitle = b.Agent, b.AgentTitle
	}
	b.Agent, b.AgentTitle = "", ""
}

// DMAgent is the agent the private chat goes to (before pairing: the one
// linked ahead of it) and its title.
func (b *Book) DMAgent() (string, string) {
	if d := b.Chat(b.UserID); b.UserID != 0 && d != nil {
		return d.Agent, d.AgentTitle
	}
	return b.Agent, b.AgentTitle
}

// SetDM links the private chat (or, before pairing, the bot) to agent.
func (b *Book) SetDM(agent, title string) {
	if d := b.Chat(b.UserID); b.UserID != 0 && d != nil {
		d.Agent, d.AgentTitle = agent, title
		return
	}
	b.Agent, b.AgentTitle = agent, title
}

// Unpair keeps the private chat's agent for whoever pairs next, and drops
// a private chat still waiting for approval.
func (b *Book) Unpair() {
	b.Agent, b.AgentTitle = b.DMAgent()
	b.UserID, b.UserName = 0, ""
	b.Chats = slices.DeleteFunc(b.Chats, func(l Link) bool { return l.Kind == KindDM && !l.IsApproved() })
}

// PendingDM is the private chat waiting for approval from account id, or
// nil.
func (b *Book) PendingDM(id int64) *Link {
	if l := b.Chat(id); l != nil && l.Kind == KindDM && !l.IsApproved() {
		return l
	}
	return nil
}

// AskDM: the right pairing code came in from account id (name as Telegram
// shows it). It never lets anyone in by itself: the code is used up, and
// the private chat waits, with who sent it, until it is approved on this
// computer.
func (b *Book) AskDM(id int64, name string, now time.Time) {
	b.PairCode, b.PairUntil = "", time.Time{}
	l := b.Chat(id)
	if l == nil {
		b.Chats = append(b.Chats, Link{ChatID: id})
		l = &b.Chats[len(b.Chats)-1]
	}
	name = Clip(Clean(name), 64)
	*l = Link{ChatID: id, Kind: KindDM, Title: name, LinkedAt: now, ReadState: ReadAll,
		Approval: Pending, RequestedAt: now, FromID: id, FromName: name}
}

// AskGroup: the paired account sent /link in a group (kind, title). A new
// group waits for approval, with who asked: other members can reach its
// agent too. A group already known keeps its approval and is back (the bot
// may have been removed). It returns the group's link.
func (b *Book) AskGroup(chat, from int64, fromName, kind, title, read string, members int, now time.Time) *Link {
	l := b.Chat(chat)
	if l == nil {
		b.Chats = append(b.Chats, Link{ChatID: chat, LinkedAt: now, Approval: Pending, RequestedAt: now,
			FromID: from, FromName: Clip(Clean(fromName), 64)})
		l = &b.Chats[len(b.Chats)-1]
	}
	l.Kind, l.Title, l.Left, l.ReadState = kind, Clip(Clean(title), 128), false, read
	if members > 0 {
		l.Members = members
	}
	return l
}

// ApproveChat approves a waiting chat; a private chat pairs the account
// that asked. It returns the chat's kind, "" when none was waiting.
func (b *Book) ApproveChat(chat int64, now time.Time) string {
	l := b.Chat(chat)
	if l == nil || l.IsApproved() {
		return ""
	}
	if l.Kind == KindDM {
		b.UserID, b.UserName = l.FromID, l.FromName
	}
	l.Approve(now)
	return l.Kind
}

// DenyChat removes a waiting chat and ignores who asked for 24 hours: the
// account for a private chat, only the group for a group (never the paired
// account). False when none was waiting.
func (b *Book) DenyChat(chat int64, now time.Time) bool {
	l := b.Chat(chat)
	if l == nil || l.IsApproved() {
		return false
	}
	if l.Kind == KindDM {
		b.Senders.Block(UserKey(l.FromID), l.FromName, now)
	} else {
		b.Senders.Block(ChatKey(chat), l.Title, now)
	}
	b.Chats = slices.DeleteFunc(b.Chats, func(l Link) bool { return l.ChatID == chat })
	return true
}

// ApproveAll marks every chat approved: the chats a file had before
// approval existed were all made by the paired account.
func ApproveAll(chats []Link, now time.Time) {
	for j := range chats {
		l := &chats[j]
		if l.Approval != Approved {
			l.Approval, l.ApprovedAt = Approved, cmp.Or(l.LinkedAt, now)
		}
	}
}

// Retitle keeps agent's title in every chat linked to it.
func (b *Book) Retitle(agent, title string) {
	if b.Agent == agent {
		b.AgentTitle = title
	}
	for i := range b.Chats {
		if b.Chats[i].Agent == agent {
			b.Chats[i].AgentTitle = title
		}
	}
}

// Failed counts a failed try to get in from account from (fromName) in
// chat: for the account, in a group for the group too, and bot-wide. An
// alert cancels the waiting pairing code. It returns the keys whose alert
// opened with this try, in that order, then forgets quiet senders.
func (b *Book) Failed(from int64, fromName string, chat int64, chatTitle string, group bool, now time.Time) []string {
	var alerts []string
	if b.Senders.Fail(UserKey(from), fromName, now) {
		alerts = append(alerts, UserKey(from))
	}
	if group && b.Senders.Fail(ChatKey(chat), chatTitle, now) {
		alerts = append(alerts, ChatKey(chat))
	}
	if b.Senders.Fail(BotWideSender, "", now) {
		alerts = append(alerts, BotWideSender)
	}
	if len(alerts) > 0 {
		b.PairCode, b.PairUntil = "", time.Time{}
	}
	b.Senders.Prune(now)
	return alerts
}

// CodeMatches says whether typed is the pairing code, as people type it:
// any case, with or without the dashes and spaces it is shown with
// ("8DHV-9PBT").
func CodeMatches(typed, code string) bool {
	return strings.EqualFold(CodeDigits(typed), CodeDigits(code))
}

// CodeDigits is a pairing code without its dashes and spaces.
func CodeDigits(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}
