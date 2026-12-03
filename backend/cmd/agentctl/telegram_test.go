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
			{ChatLink: telegram.ChatLink{ChatID: 41207719, Kind: telegram.KindDM, Title: "Robin Vale", Agent: "checkout-api", ReadState: telegram.ReadAll, Answers: telegram.AnswersMirror},
				Last: &telegram.Delivery{At: at, Summary: "4 messages, 3 images"}},
			{ChatLink: telegram.ChatLink{ChatID: -1001, Kind: telegram.KindGroup, Title: "release-crew", Agent: "release-lead", ReadState: telegram.ReadAll},
				Last: &telegram.Delivery{At: at.Add(-43 * time.Minute), Summary: "1 message"}},
			{ChatLink: telegram.ChatLink{ChatID: -1002, Kind: telegram.KindGroup, Title: "docs-night", Agent: "docs-old", ReadState: telegram.ReadAll},
				AgentEnded: true, Held: 1, HeldMessages: 2, Last: &telegram.Delivery{At: at.Add(-129 * time.Minute), Summary: "2 messages"}},
			{ChatLink: telegram.ChatLink{ChatID: -1003, Kind: telegram.KindGroup, Title: "design-crit", ReadState: telegram.ReadCommands}},
		}}
	var out strings.Builder
	printChats(&out, b)
	want := `CHAT           KIND     AGENT          ANSWERS          LAST                       HELD
Robin Vale     direct   checkout-api   mirror all       12:41 · 4 msgs, 3 images   0
release-crew   group    release-lead   telegram only    11:58 · 1 msg              0
docs-night     group    (ended)        telegram only    10:32 · 2 msgs             2
design-crit    group    –              –                not an admin yet           –
`
	if got := out.String(); got != want {
		t.Errorf("chats:\n%s\nwant:\n%s", out.String(), want)
	}

	if got := summaryLines(b); got[0] != "@made_up_deck_bot (Kettle) · paired with Robin Vale · connected" ||
		got[1] != "4 chats: 3 linked · 1 held (2 messages) · 0 failed · ignored today: 2 from other accounts" {
		t.Errorf("status:\n%s", strings.Join(got, "\n"))
	}

	chat := func(c telegram.ChatStatus, delivered int, unlinked string) telegram.BridgeStatus {
		return telegram.BridgeStatus{Chat: &c, DeliveredMessages: delivered, Unlinked: unlinked}
	}
	crit := telegram.ChatStatus{ChatLink: telegram.ChatLink{Title: "design-crit", Agent: "api-tests"}}
	night := telegram.ChatStatus{ChatLink: telegram.ChatLink{Title: "docs-night", Agent: "docs-site"}}
	robin := telegram.ChatStatus{ChatLink: telegram.ChatLink{Title: "Robin Vale", Answers: telegram.AnswersMirror}}
	crew := telegram.ChatStatus{ChatLink: telegram.ChatLink{Title: "release-crew"}}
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
	} {
		if got := chatDone(c.req, c.st); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.req.Op, got, c.want)
		}
	}
}
