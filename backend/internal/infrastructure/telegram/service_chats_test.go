package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/botapi"
	chatrule "github.com/brushknight/agents-deck/backend/internal/domain/chat"
	"strings"
	"testing"
)

func TestResolveChat(t *testing.T) {
	cfg := Config{Chats: []chatrule.Link{
		{ChatID: 41207719, Kind: chatrule.KindDM, Title: "Robin Vale"},
		{ChatID: -1002299001122, Kind: chatrule.KindGroup, Title: "robin-test"},
		{ChatID: -1003, Kind: chatrule.KindGroup, Title: "design-crit"},
	}}
	for q, want := range map[string]string{
		"design-crit": "design-crit",
		"DESIGN-CRIT": "design-crit",
		"-1003":       "design-crit",
		"41207719":    "Robin Vale",
		"design":      `No chat called "design". Close: design-crit. Run agentctl telegram chats for the list.`,
		"Robin":       `"Robin" matches 2 chats: Robin Vale (direct, 41207719), robin-test (group, -1002299001122).` + "\nUse the full title or the id: --chat 41207719",
		"nothing":     `No chat called "nothing". Run agentctl telegram chats for the list.`,
		"-9":          `No chat with the id -9. Run agentctl telegram chats for the list.`,
	} {
		l, err := resolveChat(cfg, q)
		got := ""
		if err != nil {
			got = err.Error()
		} else {
			got = l.Title
		}
		if got != want {
			t.Errorf("%q: %q, want %q", q, got, want)
		}
	}
}

// link, unlink and answers for one chat, over /local/telegram: a group
// gets an agent only while the bot is an admin there; linking delivers
// what the chat held; unlink says which agent it had.
func TestServiceChatOps(t *testing.T) {
	f := newFake(t)
	h := newService(t, f)
	if code, out := h.do(t, "POST", `{"op":"setup","token":"`+testToken+`"}`); code != 200 {
		t.Fatalf("setup: %d %s", code, out)
	}
	if code, out := h.do(t, "POST", `{"op":"user","userId":42}`); code != 200 {
		t.Fatalf("user: %d %s", code, out)
	}
	b := h.runOf("default").bridge
	ctx := context.Background()
	f.member[fmt.Sprint(groupID)] = "member"
	must(t, b.handle(ctx, groupMsg(1, paired, "/link")))

	post := func(body string) (int, BridgeStatus, string) {
		t.Helper()
		code, out := h.do(t, "POST", body)
		var st BridgeStatus
		json.Unmarshal([]byte(out), &st)
		return code, st, out
	}
	// Waiting for approval: no agent can be picked; approve lets it in.
	if code, _, out := post(`{"op":"link","agent":"k3f9a2","chat":"Made-up  Team"}`); code != 409 || !strings.Contains(out, "waiting for approval: approve it first") {
		t.Fatalf("link while waiting: %d %s", code, out)
	}
	if code, st, out := post(`{"op":"approve"}`); code != 200 || st.Chat == nil || st.Chat.ChatID != groupID || !st.Chat.IsApproved() {
		t.Fatalf("approve: %d %s", code, out)
	}
	if code, _, out := post(`{"op":"approve"}`); code != 409 || !strings.Contains(out, "no chat is waiting") {
		t.Fatalf("approve again: %d %s", code, out)
	}
	if code, _, out := post(`{"op":"link","agent":"k3f9a2","chat":"Made-up  Team"}`); code != 409 ||
		!strings.Contains(out, `Deck isn't an admin in Made-up  Team, so it would only see commands.\nMake it an admin: the group › Edit › Administrators › Add administrator › Deck. Then run this again.`) {
		t.Fatalf("link without admin: %d %s", code, out)
	}
	if code, _, out := post(`{"op":"answers","answers":"mirror"}`); code != 400 || !strings.Contains(out, "has 2 chats") {
		t.Fatalf("answers without --chat: %d %s", code, out)
	}

	// Made an admin: held messages in the group go with the link. (A batch
	// waits for an agent: the group isn't linked to one yet.)
	f.member[fmt.Sprint(groupID)] = "administrator"
	must(t, b.member(ctx, &botapi.ChatMemberUpdated{Chat: botapi.Chat{ID: groupID, Type: "group"}, From: botapi.User{ID: paired}, New: botapi.ChatMember{Status: "administrator"}}))
	must(t, b.handle(ctx, groupMsg(2, paired, "made-up one")))
	must(t, b.handle(ctx, groupMsg(3, paired, "made-up two")))
	b.CloseNow()
	code, st, out := post(fmt.Sprintf(`{"op":"link","agent":"k3f9a2","chat":"%d"}`, groupID))
	if code != 200 || st.Chat == nil || st.Chat.Agent != "k3f9a2" || st.DeliveredMessages != 2 || st.Chat.ReadState != chatrule.ReadAll {
		t.Fatalf("link: %d %s", code, out)
	}
	if got := h.prompts(); len(got) != 1 || got[0].agent != "k3f9a2" {
		t.Fatalf("delivered %v", got)
	}

	code, st, out = post(`{"op":"answers","answers":"mirror","chat":"made-up  team"}`)
	if code != 200 || st.Chat.Answers != chatrule.AnswersMirror {
		t.Fatalf("answers: %d %s", code, out)
	}
	if code, _, _ := post(`{"op":"answers","answers":"loud","chat":"made-up  team"}`); code != 400 {
		t.Fatalf("answers loud: %d", code)
	}
	code, st, out = post(`{"op":"unlink","chat":"made-up  team"}`)
	if code != 200 || st.Unlinked != "k3f9a2" || st.Chat.Agent != "" || st.Chat.Answers != chatrule.AnswersMirror {
		t.Fatalf("unlink: %d %s", code, out)
	}
	if code, _, out := post(`{"op":"link","agent":"k3f9a2","chat":"design"}`); code != 400 || !strings.Contains(out, `No chat called \"design\"`) {
		t.Fatalf("unknown chat: %d %s", code, out)
	}

	// Status: each chat with its last delivery and whether its agent ended.
	_, out = h.do(t, "GET", "")
	var res struct{ Bridges []BridgeStatus }
	json.Unmarshal([]byte(out), &res)
	cs := res.Bridges[0].Chats
	if len(cs) != 2 || cs[1].Last == nil || cs[1].Last.Summary != "2 messages" {
		t.Fatalf("chats %s", out)
	}
}

// A group's member count is asked on /link and on check, never on a page
// load; check also reads again whether the bot is an admin there. It works
// on a group only, with the bridge running.
func TestCheckGroup(t *testing.T) {
	f := newFake(t)
	h := newService(t, f)
	if code, out := h.do(t, "POST", `{"op":"setup","token":"`+testToken+`"}`); code != 200 {
		t.Fatalf("setup: %d %s", code, out)
	}
	if code, out := h.do(t, "POST", `{"op":"user","userId":42}`); code != 200 {
		t.Fatalf("user: %d %s", code, out)
	}
	b := h.runOf("default").bridge
	ctx := context.Background()
	f.mu.Lock()
	f.member[fmt.Sprint(groupID)], f.members[fmt.Sprint(groupID)] = "member", 3
	f.mu.Unlock()
	must(t, b.handle(ctx, groupMsg(1, paired, "/link")))
	if l := b.Config().chat(groupID); l == nil || l.Members != 3 || l.ReadState != chatrule.ReadCommands {
		t.Fatalf("after /link: %+v", l)
	}
	f.mu.Lock()
	f.member[fmt.Sprint(groupID)], f.members[fmt.Sprint(groupID)] = "administrator", 4
	f.mu.Unlock()
	h.do(t, "GET", "")
	if l := b.Config().chat(groupID); l.Members != 3 || l.ReadState != chatrule.ReadCommands {
		t.Fatalf("a page load asked Telegram: %+v", l)
	}
	code, out := h.do(t, "POST", fmt.Sprintf(`{"op":"check","chat":"%d"}`, groupID))
	var st BridgeStatus
	json.Unmarshal([]byte(out), &st)
	if code != 200 || st.Chat == nil || st.Chat.Members != 4 || st.Chat.ReadState != chatrule.ReadAll {
		t.Fatalf("check: %d %s", code, out)
	}
	if code, out := h.do(t, "POST", `{"op":"check","chat":"42"}`); code != 400 {
		t.Fatalf("check a direct chat: %d %s", code, out)
	}
}

// drop with a chat drops only that chat's held messages; forget takes a
// group the bot was removed from off the list (and what it held), and
// refuses a chat that is still the bot's.
func TestDropChatAndForget(t *testing.T) {
	f := newFake(t)
	h := newService(t, f)
	if code, out := h.do(t, "POST", `{"op":"setup","token":"`+testToken+`"}`); code != 200 {
		t.Fatalf("setup: %d %s", code, out)
	}
	if code, out := h.do(t, "POST", `{"op":"user","userId":42}`); code != 200 {
		t.Fatalf("user: %d %s", code, out)
	}
	b := h.runOf("default").bridge
	ctx := context.Background()
	f.mu.Lock()
	f.member[fmt.Sprint(groupID)] = "administrator"
	f.mu.Unlock()
	must(t, b.handle(ctx, groupMsg(1, paired, "/link")))
	must(t, b.Approve(ctx, groupID))
	// Nothing linked: the group's two messages and the direct chat's one are held.
	must(t, b.handle(ctx, groupMsg(2, paired, "made-up one")))
	must(t, b.handle(ctx, groupMsg(3, paired, "made-up two")))
	must(t, b.handle(ctx, msg(4, paired, "made-up direct")))
	b.CloseNow()
	if st := b.Status(); st.HeldMessages != 3 {
		t.Fatalf("held %d", st.HeldMessages)
	}
	code, out := h.do(t, "POST", fmt.Sprintf(`{"op":"drop","chat":"%d"}`, groupID))
	var st BridgeStatus
	json.Unmarshal([]byte(out), &st)
	if code != 200 || st.Dropped != 2 || st.Chat == nil || st.Chat.HeldMessages != 0 || st.HeldMessages != 1 {
		t.Fatalf("drop the group: %d %s", code, out)
	}
	if code, out := h.do(t, "POST", fmt.Sprintf(`{"op":"forget","chat":"%d"}`, groupID)); code != 409 {
		t.Fatalf("forget a chat still the bot's: %d %s", code, out)
	}
	must(t, b.handle(ctx, groupMsg(5, paired, "made-up three")))
	b.CloseNow()
	must(t, b.member(ctx, &botapi.ChatMemberUpdated{Chat: botapi.Chat{ID: groupID, Type: "group"}, From: botapi.User{ID: 99}, New: botapi.ChatMember{Status: "kicked"}}))
	code, out = h.do(t, "POST", fmt.Sprintf(`{"op":"forget","chat":"%d"}`, groupID))
	st = BridgeStatus{}
	json.Unmarshal([]byte(out), &st)
	if code != 200 || st.Dropped != 1 || st.Chat == nil || st.Chat.ChatID != groupID || b.Config().chat(groupID) != nil {
		t.Fatalf("forget: %d %s", code, out)
	}
	if d := b.Status().HeldMessages; d != 1 {
		t.Fatalf("the direct chat's held message went too: %d", d)
	}
}
