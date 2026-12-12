package main

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/queue"
	"github.com/brushknight/agents-deck/backend/internal/server"
	"github.com/brushknight/agents-deck/backend/internal/telegram"
)

// The deck's answers to a prompt, as the bot words them.
func TestDeliverErr(t *testing.T) {
	for _, c := range []struct {
		code int
		msg  string
		want error
	}{
		{http.StatusNotFound, server.ErrNotFound.Error(), telegram.ErrAgentGone},
		{http.StatusConflict, server.ErrExited.Error(), telegram.ErrAgentStopped},
		{http.StatusConflict, queue.ErrFull.Error(), telegram.ErrQueueFull},
		{http.StatusUnprocessableEntity, server.ErrReadOnly.Error(), telegram.ErrNoTyping},
	} {
		if got := deliverErr(c.code, c.msg); !errors.Is(got, c.want) {
			t.Errorf("%d %q: %v", c.code, c.msg, got)
		}
	}
	if got := deliverErr(http.StatusInternalServerError, ""); got.Error() != "Internal Server Error" {
		t.Errorf("%v", got)
	}
}

// A real deck never takes the stand-in Bot API (it would hand a real token
// to whatever listens there); a demo does, on this computer only.
func TestStandInOnlyInADemo(t *testing.T) {
	t.Setenv("AGENTS_DECK_TELEGRAM_API", "http://127.0.0.1:28197")
	if base := liveAPI(); base != "" {
		t.Fatalf("a real deck took the stand-in %q", base)
	}
	if base, set := standInAPI(); !set || base == "" {
		t.Fatalf("the demo didn't take a stand-in on this computer: %q %v", base, set)
	}
	t.Setenv("AGENTS_DECK_TELEGRAM_API", "https://api.telegram.org")
	if base, set := standInAPI(); set || base != "" {
		t.Fatalf("the demo took a host that isn't this computer: %q", base)
	}
}

// agentctl telegram chats, link, unlink, answers and status print what the
// TG2-04 board shows.
func TestTelegramChatsOutput(t *testing.T) {
	at := time.Date(2026, 12, 3, 12, 41, 0, 0, time.Local)
	b := telegram.BridgeStatus{ID: "default", On: true, Bot: "@made_up_deck_bot", BotName: "Kettle", UserID: 41207719, UserName: "Robin Vale", IgnoredToday: 2,
		Chats: []telegram.ChatStatus{
			{ChatLink: telegram.ChatLink{ChatID: 41207719, Kind: telegram.KindDM, Title: "Robin Vale", Agent: "checkout-api", ReadState: telegram.ReadAll, Answers: telegram.AnswersMirror, Approval: telegram.Approved},
				Last: &telegram.Delivery{At: at, Summary: "4 messages, 3 images"}},
			{ChatLink: telegram.ChatLink{ChatID: -1001, Kind: telegram.KindGroup, Title: "release-crew", Agent: "release-lead", ReadState: telegram.ReadAll, Approval: telegram.Approved},
				Last: &telegram.Delivery{At: at.Add(-43 * time.Minute), Summary: "1 message"}},
			{ChatLink: telegram.ChatLink{ChatID: -1002, Kind: telegram.KindGroup, Title: "docs-night", Agent: "docs-old", ReadState: telegram.ReadAll, Approval: telegram.Approved},
				AgentEnded: true, Held: 1, HeldMessages: 2, Last: &telegram.Delivery{At: at.Add(-129 * time.Minute), Summary: "2 messages"}},
			{ChatLink: telegram.ChatLink{ChatID: -1004, Kind: telegram.KindGroup, Title: "night-shift", Agent: "night-desk", ReadState: telegram.ReadAll, Approval: telegram.Approved},
				Last: &telegram.Delivery{At: at.Add(-7 * time.Minute), Summary: "1 message", Unsure: true}},
			{ChatLink: telegram.ChatLink{ChatID: -1003, Kind: telegram.KindGroup, Title: "design-crit", ReadState: telegram.ReadCommands, Approval: telegram.Approved}},
		}}
	var out strings.Builder
	printChats(&out, b)
	want := `CHAT           KIND     AGENT          ANSWERS          LAST                       HELD
Robin Vale     direct   checkout-api   mirror all       12:41 · 4 msgs, 3 images   0
release-crew   group    release-lead   telegram only    11:58 · 1 msg              0
docs-night     group    (ended)        telegram only    10:32 · 2 msgs             2
night-shift    group    night-desk     telegram only    may not have arrived 12:34 0
design-crit    group    –              –                not an admin yet           –
`
	if got := out.String(); got != want {
		t.Errorf("chats:\n%s\nwant:\n%s", out.String(), want)
	}

	// A chat waiting for approval: no agent, nothing kept.
	var waiting strings.Builder
	wb := telegram.BridgeStatus{Bot: "@made_up_deck_bot", Chats: []telegram.ChatStatus{{ChatLink: telegram.ChatLink{ChatID: 52710044, Kind: telegram.KindDM, Title: "Sam Example", Approval: telegram.Pending}}}}
	printChats(&waiting, wb)
	if got := strings.Split(waiting.String(), "\n")[1]; got != "Sam Example    direct   –              –                waiting for approval       –" {
		t.Errorf("waiting row %q", got)
	}
	if got := summaryLines(wb); got[0] != "@made_up_deck_bot · Sam Example asked to pair: approve it (agentctl telegram approve) · connected" ||
		got[1] != "1 chat: 0 linked · 0 held (0 messages) · 0 failed · ignored today: 0 from other accounts · 1 waiting for approval" {
		t.Errorf("waiting status:\n%s", strings.Join(got, "\n"))
	}

	if got := summaryLines(b); got[0] != "@made_up_deck_bot (Kettle) · paired with Robin Vale · connected" ||
		got[1] != "5 chats: 4 linked · 1 held (2 messages) · 0 failed · ignored today: 2 from other accounts" {
		t.Errorf("status:\n%s", strings.Join(got, "\n"))
	}

	chat := func(c telegram.ChatStatus, delivered int, unlinked string) telegram.BridgeStatus {
		return telegram.BridgeStatus{Chat: &c, DeliveredMessages: delivered, Unlinked: unlinked}
	}
	crit := telegram.ChatStatus{ChatLink: telegram.ChatLink{Kind: telegram.KindGroup, Title: "design-crit", Agent: "api-tests"}}
	night := telegram.ChatStatus{ChatLink: telegram.ChatLink{Title: "docs-night", Agent: "docs-site"}}
	robin := telegram.ChatStatus{ChatLink: telegram.ChatLink{Title: "Robin Vale", Answers: telegram.AnswersMirror}}
	crew := telegram.ChatStatus{ChatLink: telegram.ChatLink{ChatID: -1001, Kind: telegram.KindGroup, Title: "release-crew"}}
	sam := telegram.ChatStatus{ChatLink: telegram.ChatLink{ChatID: 52710044, Kind: telegram.KindDM, Title: "Sam Example", Agent: "night-shift"}}
	for _, c := range []struct {
		req  telegram.Request
		st   telegram.BridgeStatus
		want string
	}{
		{telegram.Request{Op: "link"}, chat(crit, 0, ""), "design-crit → api-tests  (answers: telegram only)"},
		{telegram.Request{Op: "link"}, chat(night, 2, ""), "docs-night → docs-site  · 2 held messages delivered"},
		{telegram.Request{Op: "answers"}, chat(robin, 0, ""), "Robin Vale: mirror everything  · deck turns go there too, as You: and Agent:"},
		{telegram.Request{Op: "answers"}, chat(crew, 0, ""), "release-crew: telegram replies only  · the chat gets answers to what it sent"},
		{telegram.Request{Op: "unlink"}, chat(crew, 0, "release-lead"), "release-crew unlinked from release-lead. New messages are held until you link it again."},
		{telegram.Request{Op: "approve"}, chat(sam, 0, ""), "Sam Example approved: paired. Messages there go to night-shift."},
		{telegram.Request{Op: "approve"}, chat(crit, 0, ""), "design-crit approved. Messages there go to api-tests."},
		{telegram.Request{Op: "approve"}, chat(crew, 0, ""), "release-crew approved. Messages there go to no agent yet (agentctl telegram link <agent id> --chat -1001)."},
		{telegram.Request{Op: "deny"}, chat(sam, 0, ""), "Sam Example denied and removed. It needs a new code to ask again (agentctl telegram pair)."},
		{telegram.Request{Op: "deny"}, chat(crew, 0, ""), "release-crew denied and removed."},
		{telegram.Request{Op: "drop"}, telegram.BridgeStatus{Chat: &crew, Dropped: 2}, "Dropped 2 held messages from release-crew: deleted from this computer; they stay in Telegram."},
		{telegram.Request{Op: "forget"}, telegram.BridgeStatus{Chat: &crew}, "release-crew is off the list. What it delivered stays in the inbox."},
		{telegram.Request{Op: "forget"}, telegram.BridgeStatus{Chat: &crew, Dropped: 1}, "release-crew is off the list, and its 1 held message dropped. What it delivered stays in the inbox."},
	} {
		if got := chatDone(c.req, c.st); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.req.Op, got, c.want)
		}
	}
}

// agentctl telegram approve asks first, with Cancel the default: only "y"
// or "yes" lets the chat in. It names who asked, and with several chats
// waiting it says which to pick.
func TestApproveAsksFirst(t *testing.T) {
	for answer, want := range map[string]bool{"\n": false, "n\n": false, "": false, "approve\n": false, "y\n": true, "YES\n": true} {
		var out strings.Builder
		if got := askApprove("Sam Example", false, strings.NewReader(answer), &out); got != want {
			t.Errorf("%q: %v", answer, got)
		}
		if !strings.HasPrefix(out.String(), "⚠ Approve Sam Example? Are you sure?\nThis person will get full access to Claude through the linked agent.") ||
			!strings.Contains(out.String(), "[y/N]") {
			t.Errorf("question:\n%s", out.String())
		}
		if !want && !strings.Contains(out.String(), "Cancelled: nothing changed.") {
			t.Errorf("%q: no cancel line", answer)
		}
	}
	var gout strings.Builder
	if !askApprove("night-crew", true, strings.NewReader("y\n"), &gout) || !strings.Contains(gout.String(), "⚠ Approve night-crew? Are you sure?\nYour messages in this group will get full access to Claude") ||
		!strings.Contains(gout.String(), "Everyone in night-crew sees the agent's answers there.") {
		t.Errorf("group question:\n%s", gout.String())
	}
	b := telegram.BridgeStatus{Chats: []telegram.ChatStatus{
		{ChatLink: telegram.ChatLink{ChatID: 41207719, Kind: telegram.KindDM, Title: "Robin Vale", Approval: telegram.Approved}},
		{ChatLink: telegram.ChatLink{ChatID: 52710044, Kind: telegram.KindDM, Title: "Sam Example", FromName: "Sam Example", Approval: telegram.Pending}},
	}}
	if name, group, err := waitingChat(b, ""); err != nil || name != "Sam Example" || group {
		t.Errorf("one waiting: %q %v", name, err)
	}
	b.Chats = append(b.Chats, telegram.ChatStatus{ChatLink: telegram.ChatLink{ChatID: -1004, Kind: telegram.KindGroup, Title: "night-crew", FromName: "Robin Vale"}})
	if _, _, err := waitingChat(b, ""); err == nil || !strings.Contains(err.Error(), "2 chats are waiting") {
		t.Errorf("two waiting: %v", err)
	}
	if name, group, err := waitingChat(b, "-1004"); err != nil || name != "night-crew" || !group {
		t.Errorf("by id: %q %v", name, err)
	}
	if _, _, err := waitingChat(b, "Robin Vale"); err == nil {
		t.Error("an approved chat was offered")
	}
}

// An open alert in agentctl telegram: who, how many tries, until when, and
// how to close it.
func TestAlertLine(t *testing.T) {
	at := time.Date(2026, 12, 4, 9, 12, 0, 0, time.Local)
	until := time.Now().Add(20 * time.Hour).Truncate(time.Minute)
	if got := alertLine(telegram.Sender{Key: "user:52710044", Name: "Sam Example", Fails: 6, AlertAt: at, IgnoredUntil: until}); got !=
		"Alert 09:12: 6 failed tries from the account Sam Example, ignored until "+until.Local().Format("Jan 2 15:04")+". The pairing code was cancelled. (agentctl telegram ack user:52710044)" {
		t.Errorf("%q", got)
	}
	if got := alertLine(telegram.Sender{Key: "chat:-1004", Fails: 7, AlertAt: at}); got !=
		"Alert 09:12: 7 failed tries from the group -1004. The pairing code was cancelled. (agentctl telegram ack chat:-1004)" {
		t.Errorf("%q", got)
	}
	if got := alertLine(telegram.Sender{Key: "bot", Fails: 21, AlertAt: at}); !strings.HasPrefix(got, "Alert 09:12: more than 20 failed tries in an hour, from anyone.") {
		t.Errorf("%q", got)
	}
}
