package telegram

import (
	"errors"
	"fmt"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/chat"
)

// Every line the bot sends is written here, so the wording can be tuned in
// one place. An agent is always named by its title (or its folder), never
// by its id. Each answer is one short line.

// Why a prompt didn't go in, as the deck says it (Deliver returns these):
// chat's, under the names the bridge has always used.
var (
	ErrAgentGone    = chat.ErrAgentGone
	ErrAgentStopped = chat.ErrAgentStopped
	ErrQueueFull    = chat.ErrQueueFull
	ErrNoTyping     = chat.ErrNoTyping
)

// what a batch holds, in words: "your message", "2 messages and a photo",
// "3 files". A message counts when it has words or nothing else; photos and
// files are counted on their own.
type what struct {
	messages int
	items    []count // photos, videos, files…, in this order
}

type count struct {
	n          int
	one, other string
}

// kinds: how a file's kind shows, and the order kinds are listed in.
var kinds = []struct{ kind, one, other string }{
	{"image", "photo", "photos"},
	{"video", "video", "videos"},
	{"animation", "GIF", "GIFs"},
	{"video note", "video message", "video messages"},
	{"voice", "voice note", "voice notes"},
	{"audio", "audio file", "audio files"},
	{"sticker", "sticker", "stickers"},
	{"file", "file", "files"},
}

func batchWhat(bt *Batch) what {
	var w what
	has := map[int]bool{}
	n := map[string]int{}
	for _, f := range bt.Files {
		has[f.Msg] = true
		if f.Status == "ok" {
			n[f.Kind]++
		}
	}
	for i := range bt.Messages {
		m := &bt.Messages[i]
		if strings.TrimSpace(m.Text+m.Caption) != "" || !has[i] {
			w.messages++
		}
	}
	listed := map[string]bool{}
	for _, k := range kinds {
		listed[k.kind] = true
		if n[k.kind] > 0 {
			w.items = append(w.items, count{n[k.kind], k.one, k.other})
		}
	}
	other := 0
	for k, c := range n {
		if !listed[k] {
			other += c
		}
	}
	if other > 0 {
		w.items = append(w.items, count{other, "file", "files"})
	}
	return w
}

// String is the batch as an object: "your message and a photo",
// "your 2 messages", "your 3 files", "your message, 2 photos and a file".
func (w what) String() string {
	words := w.words(func(c count) string { return article(c.one) + " " + c.one })
	if len(words) == 0 {
		return "your message"
	}
	words[0] = "your " + strings.TrimPrefix(strings.TrimPrefix(words[0], "a "), "an ")
	return list(words)
}

// Counts is the batch in numbers, after "Delivered to Night shift · ":
// "1 message", "2 messages and 1 photo".
func (w what) Counts() string {
	words := w.words(func(c count) string { return "1 " + c.one })
	if len(words) == 0 {
		return "1 message"
	}
	return list(words)
}

// words: each kind with its count; single ones as single says.
func (w what) words(single func(count) string) []string {
	parts := w.items
	if w.messages > 0 {
		parts = append([]count{{w.messages, "message", "messages"}}, parts...)
	}
	var words []string
	for _, p := range parts {
		if p.n == 1 {
			words = append(words, single(p))
		} else {
			words = append(words, fmt.Sprintf("%d %s", p.n, p.other))
		}
	}
	return words
}

// one: the batch is a single thing ("your message"), for is/are.
func (w what) one() bool {
	n := w.messages
	for _, p := range w.items {
		n += p.n
	}
	return n <= 1
}

func article(word string) string {
	if strings.ContainsAny(word[:1], "aeiouAEIOU") {
		return "an"
	}
	return "a"
}

// list joins words: "a", "a and b", "a, b and c".
func list(words []string) string {
	switch len(words) {
	case 0:
		return ""
	case 1:
		return words[0]
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

func upper(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// The lifecycle of one batch's answer, edited in place: queued, then got.
// A batch that was held or failed first ends as "Delivered to …" instead.

// someAgent stands in for an agent with neither a title nor a folder.
const someAgent = "your agent"

// first: an agent's name at the start of a sentence.
func first(agent string) string {
	if agent == someAgent {
		return upper(agent)
	}
	return agent
}

func txtGot(agent string, w what) string { return first(agent) + " got " + w.String() + "." }

func txtDelivered(agent string, w what) string { return "Delivered to " + agent + " · " + w.Counts() }

// txtUnsure: the service stopped between sending a batch and noting it went.
func txtUnsure(agent string, w what) string {
	return "The deck stopped while sending " + w.String() + " to " + agent + ", so it may not have arrived. If it didn't, send it again."
}

// txtLost: a batch's file was damaged, so its messages were set aside unsent.
const txtLost = "The deck couldn't read back a message you sent earlier, so it didn't reach the agent. If it matters, send it again."

func txtQueued(agent string, w what, pos int) string {
	return fmt.Sprintf("%s is busy. %s %s %s in line.", first(agent), upper(w.String()), w.is(), place(pos))
}

func (w what) is() string {
	if w.one() {
		return "is"
	}
	return "are"
}

// place: 1 is "next", then "2nd", "3rd"…
func place(pos int) string {
	if pos <= 1 {
		return "next"
	}
	return ordinal(pos)
}

// txtProblems: files that didn't come through, after the main line.
func txtProblems(bt *Batch) string {
	var out []string
	for _, f := range bt.Files {
		switch f.Status {
		case "too big":
			size := ""
			if f.Size > 0 {
				size = " (" + megabytes(f.Size) + ")"
			}
			out = append(out, f.Name+size+" is too big for a bot to fetch: open it in Telegram.")
		case "failed":
			out = append(out, f.Name+" didn't download: open it in Telegram.")
		}
	}
	if len(out) == 0 {
		return ""
	}
	return " " + strings.Join(out, " ")
}

// waiting: "so your message is waiting. To send it, link this chat to
// an agent in agents deck."
func waiting(w what, another bool) string {
	it, agent := "them", "an agent"
	if w.one() {
		it = "it"
	}
	if another {
		agent = "another agent"
	}
	return "so " + w.String() + " " + w.is() + " waiting. To send " + it + ", link this chat to " + agent + " in agents deck."
}

// Held: the batch waits in the chat until it's linked to an agent that runs.

func txtHeldNotLinked(w what) string { return "This chat isn't linked any more, " + waiting(w, false) }
func txtHeldNoAgent(w what) string   { return "No agent gets this chat yet, " + waiting(w, false) }
func txtHeldEnded(agent string, w what) string {
	return first(agent) + " has ended, " + waiting(w, false)
}
func txtHeldGone(agent string, w what) string {
	return first(agent) + " is no longer on the deck, " + waiting(w, false)
}

// txtFailed: the deck didn't take the prompt. The batch is kept; the
// bridge tries again (held reasons wait for a new link instead).
func txtFailed(agent string, w what, err error) string {
	switch {
	case errors.Is(err, ErrAgentStopped):
		return txtHeldEnded(agent, w)
	case errors.Is(err, ErrAgentGone):
		return txtHeldGone(agent, w)
	case errors.Is(err, ErrNoTyping):
		return "The deck can't type into " + agent + ", " + waiting(w, true)
	case errors.Is(err, ErrQueueFull):
		goes := "go"
		if w.one() {
			goes = "goes"
		}
		return "The queue for " + agent + " is full. " + upper(w.String()) + " " + w.is() + " kept and " + goes + " when there's room."
	}
	return "Couldn't deliver to " + agent + " just now. " + upper(w.String()) + " " + w.is() + " kept: I'll try again in a minute."
}

// Commands and setup.

func txtHelp(agent string) string {
	return "Send or forward messages, photos and files: after a few quiet seconds they go to " + agentOrNone(agent) +
		". /status shows where things stand. To use me in a group, add me there and send /link."
}

func txtGroupHelp(agent string) string {
	return "Messages here go to " + agentOrNone(agent) + ". /status shows where things stand."
}

const (
	txtPairInGroup    = "Pairing works only in our private chat, not in a group: send /start <code> here."
	txtAdminUnknown   = "I couldn't check whether I'm an admin here. Send /link again in a moment."
	notAdmin          = "I'm not an admin of this group, so I only see commands here. Make me an admin: group settings, Administrators, Add Admin, then pick me."
	txtLinkNotAdmin   = notAdmin + " Then link it to an agent in agents deck."
	txtLinkedNoAgent  = "Linked. Now pick its agent in agents deck."
	txtNotLinkedState = "Not linked to an agent yet. Link one in agents deck."
)

func txtLinked(agent string) string { return "Linked. Messages here go to " + agent + "." }

// Approval: a new chat waits until it is approved in agents deck.
const (
	txtApprovalAsked    = "Thanks. To finish, approve this chat in agents deck on your computer."
	txtAwaitingApproval = "This chat is waiting for approval in agents deck. Nothing is kept until then."
	txtGroupAwaiting    = "This group is waiting for approval in agents deck."
	txtDenied           = "This chat wasn't approved."
	txtApprovedNotAdmin = "Approved. " + txtLinkNotAdmin
	// txtApproveDMFirst: in the direct chat, to an account whose direct
	// chat still waits when it sends /link in a group.
	txtApproveDMFirst = "Approve your direct chat in agents deck first."
	// txtPrivate: the one answer to every failed try, so nothing tells a
	// stranger whether a code was close.
	txtPrivate = "This bot is private."
)

func txtApproved(agent string) string {
	return "Approved. Send or forward messages here: they go to " + agentOrNone(agent) + "."
}

func agentOrNone(agent string) string {
	if agent == "" {
		return "no agent yet (link one in agents deck)"
	}
	return agent
}

// txtStatus is the agent part of /status: "Night shift is working, 2 waiting."
func txtStatus(agent string, info AgentInfo, found bool) string {
	switch {
	case !found:
		return first(agent) + " is no longer on the deck. Link this chat to another agent in agents deck."
	case info.Ended:
		return first(agent) + " has ended. Link this chat to another agent in agents deck."
	}
	s := first(agent) + " " + statusWords(info.Status)
	if info.Queued > 0 {
		s += fmt.Sprintf(", %d waiting", info.Queued)
	}
	return s + "."
}

func statusWords(status string) string {
	switch status {
	case "running":
		return "is working"
	case "idle":
		return "is free"
	case "waiting":
		return "is waiting on a question"
	case "starting":
		return "is starting"
	case "error":
		return "has a problem"
	}
	return "is " + status
}

func txtPairedWith(name string) string { return "Paired with " + name + "." }

// txtHeldCount: messages that wait for an agent, in /status.
func txtHeldCount(n int) string {
	if n == 1 {
		return "A message waits here."
	}
	return plural(n, "message") + " wait here."
}

const txtWaiting = "Messages are about to go."

func txtArriving(n int) string {
	if n == 1 {
		return "A message is arriving."
	}
	return plural(n, "message") + " are arriving."
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	if strings.HasSuffix(word, "ch") {
		return fmt.Sprintf("%d %ses", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func ordinal(n int) string {
	suffix := "th"
	switch {
	case n%100 >= 11 && n%100 <= 13:
	case n%10 == 1:
		suffix = "st"
	case n%10 == 2:
		suffix = "nd"
	case n%10 == 3:
		suffix = "rd"
	}
	return fmt.Sprintf("%d%s", n, suffix)
}
