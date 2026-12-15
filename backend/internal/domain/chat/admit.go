package chat

import "time"

// Message is a message to the bot as the rules read it: where it came in,
// who sent it, and the command it starts with.
type Message struct {
	Chat    int64
	Group   bool  // a group or a supergroup; else the private chat
	From    int64 // the account that sent it
	Command string
	Arg     string // what follows the command
}

// Verdict is what the bot does with a message.
type Verdict int

const (
	// Ignore: the sender (the account, or the group it wrote in) is
	// ignored now. Nothing is answered or kept; a /start or /link still
	// counts as a failed try, which pushes the end out.
	Ignore Verdict = iota + 1
	// Stranger: an account that isn't paired. Nothing is answered or
	// kept; a /start or /link is a failed try (a wrong, expired or missing
	// code). The account that asked for its private chat is told it waits.
	Stranger
	// ApproveDMFirst: the account that sent the right code sent /link in a
	// group before its private chat was approved. It is told so in private,
	// now and then; nothing is posted in the group.
	ApproveDMFirst
	// Awaiting: the chat waits for approval. Nothing is kept; it is told so
	// now and then.
	Awaiting
	// AskApproval: the right pairing code, in private, before pairing. The
	// private chat waits for approval on this computer.
	AskApproval
	// CodeInGroup: the paired account sent a pairing code in a group, where
	// every member sees it. It is told so in private.
	CodeInGroup
	// LinkGroup: the paired account sent /link in a group.
	LinkGroup
	Help   // /start or /help from the paired account
	Status // /status from the paired account
	// Keep: the message goes to the chat's agent.
	Keep
	// Drop: nothing, said or kept (a group that isn't linked, or the bot
	// left it).
	Drop
)

var verdictNames = [...]string{"", "ignore", "stranger", "approve-dm-first", "awaiting", "ask-approval",
	"code-in-group", "link-group", "help", "status", "keep", "drop"}

func (v Verdict) String() string {
	if v > 0 && int(v) < len(verdictNames) {
		return verdictNames[v]
	}
	return "unknown"
}

// Admit decides what the bot does with m: who may talk to the deck. Only
// the paired account reaches an agent, only from an approved chat, and an
// ignored sender is never answered. fail says whether it counts as a failed
// try to get in.
func (b *Book) Admit(m Message, now time.Time) (v Verdict, fail bool) {
	tries := m.Command == "/start" || m.Command == "/link"
	if b.ignores(m, now) {
		return Ignore, tries && !b.Paired(m.From)
	}
	if m.Group {
		v := b.admitGroup(m)
		return v, v == Stranger && tries
	}
	if !b.Paired(m.From) {
		switch {
		case b.UserID == 0 && b.PendingDM(m.From) != nil:
			return Awaiting, false
		case m.Command == "/start" && b.UserID == 0 && b.PairCode != "" && now.Before(b.PairUntil) &&
			CodeMatches(m.Arg, b.PairCode):
			return AskApproval, false
		}
		return Stranger, tries
	}
	switch m.Command {
	case "/start", "/help":
		return Help, false
	case "/status":
		return Status, false
	}
	return Keep, false
}

// ignores: the sender is ignored now. The paired account never is, except
// that its /link in a group that is (a denied one) goes unanswered too.
func (b *Book) ignores(m Message, now time.Time) bool {
	if b.Paired(m.From) {
		return m.Group && m.Command == "/link" && b.Senders.Find(ChatKey(m.Chat)).Ignored(now)
	}
	return b.Senders.Find(UserKey(m.From)).Ignored(now) || m.Group && b.Senders.Find(ChatKey(m.Chat)).Ignored(now)
}

func (b *Book) admitGroup(m Message) Verdict {
	if b.UserID == 0 && m.Command == "/link" && b.PendingDM(m.From) != nil {
		return ApproveDMFirst
	}
	if !b.Paired(m.From) {
		return Stranger
	}
	link := b.Chat(m.Chat)
	switch {
	case m.Command == "/start" && m.Arg != "":
		return CodeInGroup
	case m.Command == "/link":
		return LinkGroup
	case link != nil && !link.IsApproved():
		return Awaiting
	case link == nil:
		return Drop
	}
	switch m.Command {
	case "/start", "/help":
		return Help
	case "/status":
		return Status
	}
	if link.Left {
		return Drop
	}
	return Keep
}
