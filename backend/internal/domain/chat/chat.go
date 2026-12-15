// Package chat is who may talk to the deck from a chat app (Telegram): the
// one paired account, the chats it linked and their approval on this
// computer, and the guard that counts failed tries to get in and opens an
// intrusion alert. It holds the rules only; the Telegram adapter reads the
// messages, keeps the file and says what the rules decide.
//
// The rules fail closed: a chat with no approval mark waits, a sender that
// is ignored gets no answer, and only an approval or agentctl on this
// computer pairs an account.
package chat

import (
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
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

// CallerName is the name a chat's prompts come under. No device may take it:
// it is one of the names the deck keeps for itself (devices.Reserved).
const CallerName = "telegram"

// Caller is who a chat's prompts come from, as the audit log, the queue and
// the scope check see them: the name "telegram", holding act and coming in
// from the network. A new value each call, so no code can widen it for the
// next chat.
func Caller() access.Caller {
	return access.Caller{Kind: access.KindDevice, Name: CallerName}.Holding(access.Act, access.Network)
}

// Link is one chat a bot serves: the private chat with the paired account,
// or a group it linked with /link. Each goes to its own agent. A link is
// only ever made by a right pairing code or by the paired account's /link,
// never because someone added the bot somewhere, and it waits (pending)
// until it is approved on this computer.
type Link struct {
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
func (l *Link) IsApproved() bool { return l != nil && l.Approval == Approved }

// Approve marks the chat approved, keeping when it first was.
func (l *Link) Approve(now time.Time) {
	if l.Approval != Approved {
		l.Approval, l.ApprovedAt = Approved, now
	}
}

// Delivery is how the deck took a chat's prompt.
type Delivery struct {
	Queued   bool   // false: typed in now
	Position int    // queued: its place in the agent's queue (1 = next)
	ID       string // queued: its id in the queue, to follow its place
}

// AgentInfo is what a chat is told about its linked agent.
type AgentInfo struct {
	Title  string
	Status string
	Queued int
	Ended  bool // exited: prompts can't go in
}

// Why a prompt didn't go in, as the chat is told.
var (
	ErrAgentGone    = errors.New("the agent is no longer on the deck")
	ErrAgentStopped = errors.New("the agent has stopped")
	ErrQueueFull    = errors.New("the agent's queue is full")
	ErrNoTyping     = errors.New("the deck can't type into this session")
)

// Clean makes text safe to type into a terminal: newlines and tabs stay,
// other control characters become spaces.
func Clean(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

// Clip cuts s to at most n bytes on a rune boundary, with "…".
func Clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n < 4 {
		return ""
	}
	s = s[:n-3]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return strings.TrimRight(s, " \n") + "…"
}
