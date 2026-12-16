package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/botapi"
	chatrule "github.com/brushknight/agents-deck/backend/internal/domain/chat"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	paired   = 42
	stranger = 77
	groupID  = -1001
)

func groupMsg(id, user int64, text string) *botapi.Message {
	m := msg(id, user, text)
	m.Chat = botapi.Chat{ID: groupID, Type: "group", Title: "Made-up\x07 Team"}
	return m
}

func (f *fakeAPI) chatsSent() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.sentTo...)
}

// logs collects a bridge's log lines.
type logs struct {
	mu    sync.Mutex
	lines []string
}

func (l *logs) logf(format string, args ...any) {
	l.mu.Lock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
	l.mu.Unlock()
}

func (l *logs) all() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

// linkApproved links the made-up group with /link and approves it here.
func linkApproved(t *testing.T, h *harness, id int64) {
	t.Helper()
	ctx := context.Background()
	must(t, h.handle(ctx, groupMsg(id, paired, "/link")))
	must(t, h.Approve(ctx, groupID))
}

func chatHarness(t *testing.T, f *fakeAPI) (*harness, *logs) {
	h := newHarness(t, f, Config{ID: "default", UserID: paired, UserName: "Test User", Agent: "m4x8z1"})
	l := &logs{}
	h.Logf = l.logf
	h.SetBot(bots[testToken])
	f.member[fmt.Sprint(groupID)] = "administrator"
	return h, l
}

// Two chats, two agents: the private chat to one, a group linked with
// /link to another. Each batch goes to its own chat's agent, and the
// answer goes back to the chat it came from.
func TestTwoChatsTwoAgents(t *testing.T) {
	f := newFake(t)
	h, _ := chatHarness(t, f)
	ctx := context.Background()

	linkApproved(t, h, 1)
	c := h.Config().chat(groupID)
	if c == nil || c.Kind != chatrule.KindGroup || c.Title != "Made-up  Team" || c.ReadState != chatrule.ReadAll || c.Agent != "" || !c.IsApproved() {
		t.Fatalf("group entry %+v", c)
	}
	must(t, h.Update(func(c *Config) { c.chat(groupID).Agent = "k3f9a2" }))

	must(t, h.handle(ctx, msg(2, paired, "made-up private note")))
	must(t, h.handle(ctx, groupMsg(3, paired, "made-up group note")))
	h.CloseNow()
	got := h.prompts()
	if len(got) != 2 {
		t.Fatalf("delivered %v", got)
	}
	for _, p := range got {
		switch {
		case strings.Contains(p.text, "private note"):
			if p.agent != "m4x8z1" || strings.Contains(p.text, "in the group") {
				t.Errorf("private batch: %+v", p)
			}
		case strings.Contains(p.text, "group note"):
			if p.agent != "k3f9a2" || !strings.Contains(p.text, "in the group Made-up  Team") {
				t.Errorf("group batch: %+v", p)
			}
		}
	}
	// Each batch in its own chat's folder.
	for _, chat := range []string{fmt.Sprint(paired), fmt.Sprint(groupID)} {
		if m, _ := filepath.Glob(filepath.Join(h.inbox, chat, "*", "*", "batch.json")); len(m) != 1 {
			t.Errorf("chat %s inbox: %v", chat, m)
		}
	}
	sent := f.chatsSent()
	if len(sent) != 4 || sent[0] != fmt.Sprint(groupID) || sent[1] != fmt.Sprint(groupID) { // "waiting", "Approved", then one answer per batch
		t.Fatalf("answers went to %v (%q)", sent, f.replies())
	}
	st := h.Status()
	if len(st.ChatStatus) != 2 || st.Held+st.Waiting+st.Pending != 0 {
		t.Errorf("status %+v", st)
	}
}

// A stranger in a group gets nothing: no batch, no answer, no DM to the
// paired account, and their text never reaches the log. A group that
// isn't linked keeps nothing, even from the paired account.
func TestStrangerInGroupIgnored(t *testing.T) {
	f := newFake(t)
	h, l := chatHarness(t, f)
	ctx := context.Background()

	must(t, h.handle(ctx, groupMsg(1, paired, "made-up note before the link")))
	must(t, h.handle(ctx, groupMsg(2, paired, "/link")))
	n := len(f.replies())
	for i, text := range []string{"/start ABCD2345", "/link", "/status", "made-up secret from a stranger"} {
		must(t, h.handle(ctx, groupMsg(int64(10+i), stranger, text)))
	}
	h.CloseNow()
	if len(h.prompts()) != 0 || len(f.replies()) != n {
		t.Fatalf("a stranger got through: %v %q", h.prompts(), f.replies())
	}
	if strings.Contains(l.all(), "made-up secret") || strings.Contains(l.all(), "before the link") {
		t.Fatalf("message text in the log:\n%s", l.all())
	}
	if cs := h.Status().ChatStatus; len(cs) != 2 || cs[0].Ignored+cs[1].Ignored != 4 {
		t.Errorf("strangers not counted: %+v", cs)
	}
	// The paired account's own /start <code> in a group: a DM, never an answer in the group.
	must(t, h.handle(ctx, groupMsg(20, paired, "/start ABCD2345")))
	if s := f.chatsSent(); s[len(s)-1] != fmt.Sprint(paired) || !strings.Contains(f.replies()[len(s)-1], "only in our private chat") {
		t.Fatalf("pairing in a group: %v %q", s, f.replies())
	}
}

// Groups run with the bot as an admin: /link where it isn't one lists the
// group (agentctl telegram chats shows "not an admin yet") and says how to
// fix it. Demoted later, the chat says so in /status; promoted again, it
// reads everything.
func TestLinkNeedsAdmin(t *testing.T) {
	f := newFake(t)
	h, _ := chatHarness(t, f)
	ctx := context.Background()
	f.member[fmt.Sprint(groupID)] = "member"
	linkApproved(t, h, 1)
	if c := h.Config().chat(groupID); c == nil || c.ReadState != chatrule.ReadCommands || !strings.Contains(f.replies()[1], "Approved. I'm not an admin") {
		t.Fatalf("/link without admin: %+v %q", h.Config().Chats, f.replies())
	}
	f.member[fmt.Sprint(groupID)] = "administrator"
	must(t, h.handle(ctx, groupMsg(2, paired, "/link")))
	if c := h.Config().chat(groupID); c == nil || c.ReadState != chatrule.ReadAll {
		t.Fatalf("admin link: %+v", c)
	}
	demote := &botapi.ChatMemberUpdated{Chat: botapi.Chat{ID: groupID, Type: "group"}, From: botapi.User{ID: paired}, New: botapi.ChatMember{Status: "member"}}
	must(t, h.member(ctx, demote))
	must(t, h.handle(ctx, groupMsg(3, paired, "/status")))
	if c := h.Config().chat(groupID); c.ReadState != chatrule.ReadCommands || !strings.Contains(f.replies()[len(f.replies())-1], "not an admin") {
		t.Fatalf("demoted: %q %q", c.ReadState, f.replies())
	}
	demote.New.Status = "administrator"
	must(t, h.member(ctx, demote))
	if c := h.Config().chat(groupID); c.ReadState != chatrule.ReadAll {
		t.Fatalf("promoted: %q", c.ReadState)
	}
}

// The bot's membership only updates entries. Added to a group by anyone
// but the paired account, it leaves; removed from a linked group, the
// group's batches are held without an answer; added back, they go.
func TestBotMembership(t *testing.T) {
	f := newFake(t)
	h, _ := chatHarness(t, f)
	ctx := context.Background()
	added := func(by int64, chat int64, status string) *botapi.ChatMemberUpdated {
		return &botapi.ChatMemberUpdated{Chat: botapi.Chat{ID: chat, Type: "group"}, From: botapi.User{ID: by}, New: botapi.ChatMember{Status: status}}
	}
	must(t, h.member(ctx, added(stranger, -2001, "member")))
	must(t, h.member(ctx, added(paired, -2002, "member")))
	if len(h.Config().Chats) != 1 || len(f.left) != 1 || f.left[0] != "-2001" {
		t.Fatalf("chats %+v, left %v", h.Config().Chats, f.left)
	}

	linkApproved(t, h, 1)
	must(t, h.Update(func(c *Config) { c.chat(groupID).Agent = "k3f9a2" }))
	must(t, h.handle(ctx, groupMsg(2, paired, "made-up note")))
	n := len(f.replies())
	must(t, h.member(ctx, added(stranger, groupID, "kicked")))
	h.CloseNow()
	if len(h.prompts()) != 0 || len(f.replies()) != n || !h.Config().chat(groupID).Left || h.Status().Held != 1 {
		t.Fatalf("after removal: %v %q %+v", h.prompts(), f.replies(), h.Status())
	}
	must(t, h.member(ctx, added(paired, groupID, "member")))
	waitFor(t, func() bool { return len(h.prompts()) == 1 })
	if h.Config().chat(groupID).Left {
		t.Fatal("still marked left")
	}
}

// Held for a chat with no agent: one answer per batch, not per message,
// and another chat isn't blocked by it.
func TestHeldOncePerBatch(t *testing.T) {
	f := newFake(t)
	h, _ := chatHarness(t, f)
	ctx := context.Background()
	linkApproved(t, h, 1)
	n := len(f.replies())
	for i := range 3 {
		must(t, h.handle(ctx, groupMsg(int64(2+i), paired, "made-up note")))
	}
	must(t, h.handle(ctx, msg(9, paired, "made-up private note")))
	h.CloseNow()
	var held int
	for _, r := range f.replies()[n:] {
		if strings.HasPrefix(r, "No agent gets this chat yet, so your 3 messages are waiting.") {
			held++
		}
	}
	if held != 1 {
		t.Fatalf("%d held answers: %q", held, f.replies()[n:])
	}
	if got := h.prompts(); len(got) != 1 || got[0].agent != "m4x8z1" {
		t.Fatalf("the private chat was blocked: %v", got)
	}
	h.process() // worked again: no second answer
	if r := f.replies(); len(r) != n+2 {
		t.Fatalf("answered again: %q", r[n:])
	}
}

// A group that becomes a supergroup gets a new chat id: its entry, inbox
// and held batches follow, whoever upgraded it.
func TestSupergroupMigration(t *testing.T) {
	f := newFake(t)
	h, _ := chatHarness(t, f)
	ctx := context.Background()
	linkApproved(t, h, 1)
	must(t, h.handle(ctx, groupMsg(2, paired, "made-up held note")))
	h.CloseNow()
	if h.Status().Held != 1 {
		t.Fatalf("not held: %+v", h.Status())
	}
	const super = -1009
	m := groupMsg(3, stranger, "")
	m.MigrateToChatID = super
	must(t, h.handle(ctx, m))
	m2 := groupMsg(4, stranger, "")
	m2.Chat = botapi.Chat{ID: super, Type: "supergroup"}
	m2.MigrateFromChatID = groupID
	must(t, h.handle(ctx, m2)) // the second announcement is a no-op
	c := h.Config()
	if c.chat(groupID) != nil || c.chat(super) == nil || c.chat(super).Kind != chatrule.KindSupergroup {
		t.Fatalf("chats %+v", c.Chats)
	}
	if m, _ := filepath.Glob(filepath.Join(h.inbox, fmt.Sprint(super), "*", "*", "batch.json")); len(m) != 1 {
		t.Fatalf("inbox not moved: %v", m)
	}
	must(t, h.Update(func(c *Config) { c.chat(super).Agent = "k3f9a2" }))
	h.process()
	if got := h.prompts(); len(got) != 1 || got[0].agent != "k3f9a2" {
		t.Fatalf("delivered %v", got)
	}

	// The supergroup /link-ed before the move was handled: the old link's
	// agent isn't lost with the old entry.
	const super2, old2 = -1019, -1018
	f.member[fmt.Sprint(old2)], f.member[fmt.Sprint(super2)] = "administrator", "administrator"
	g := groupMsg(10, paired, "/link")
	g.Chat.ID = old2
	must(t, h.handle(ctx, g))
	must(t, h.Update(func(c *Config) { c.chat(old2).Agent, c.chat(old2).AgentTitle = "m4x8z1", "Sorting desk" }))
	g2 := groupMsg(11, paired, "/link")
	g2.Chat = botapi.Chat{ID: super2, Type: "supergroup", Title: "Made-up Team"}
	must(t, h.handle(ctx, g2))
	mv := groupMsg(12, stranger, "")
	mv.Chat.ID, mv.MigrateToChatID = old2, super2
	must(t, h.handle(ctx, mv))
	if c := h.Config(); c.chat(old2) != nil || c.chat(super2).Agent != "m4x8z1" || c.chat(super2).AgentTitle != "Sorting desk" {
		t.Fatalf("both linked, then moved: %+v", c.Chats)
	}
}

// v1 telegram.json, with an inbox holding a held, a waiting and a
// delivered batch: the private chat becomes the first chat with the agent,
// the inbox moves into it, a backup is kept once. Run twice, and after a
// crash that left the inbox half moved.
func TestMigrateV1(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "telegram.json")
	v1 := `{"bridges":[{"id":"default","userId":42,"userName":"Test User","agent":"m4x8z1","agentTitle":"Sorting desk","offset":7},` +
		`{"id":"spare","agent":"k3f9a2"}]}`
	must(t, os.WriteFile(path, []byte(v1), 0o600))
	inbox := filepath.Join(dir, "telegram", "default", "inbox")
	put := func(day, id, state string, opened time.Time) {
		d := filepath.Join(inbox, day, id)
		must(t, os.MkdirAll(d, 0o700))
		b, _ := json.Marshal(Batch{ID: id, State: state, Opened: opened, Chat: 42, Messages: []botapi.Message{*msg(1, 42, "made-up "+state)}})
		must(t, os.WriteFile(filepath.Join(d, "batch.json"), b, 0o600))
	}
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	put("2026-12-01", "20261201-090000-1", stateHeld, t0)
	put("2026-12-01", "20261201-090100-2", stateReady, t0.Add(time.Minute))
	put("2026-11-30", "20261130-080000-3", stateDelivered, t0.Add(-25*time.Hour))
	// A crash in an earlier run: one day already inside the chat's folder.
	must(t, os.MkdirAll(filepath.Join(inbox, "42"), 0o700))
	must(t, os.Rename(filepath.Join(inbox, "2026-11-30"), filepath.Join(inbox, "42", "2026-11-30")))

	load := func() *Service {
		s := &Service{Path: path, Dir: filepath.Join(dir, "telegram"), Logf: t.Logf}
		must(t, s.load())
		return s
	}
	s := load()
	bak, err := os.ReadFile(path + ".v1.bak")
	if err != nil || string(bak) != v1 {
		t.Fatalf("backup: %v %s", err, bak)
	}
	check := func(s *Service) {
		t.Helper()
		c, _ := s.config("default")
		if a, title := c.DMAgent(); len(c.Chats) != 1 || c.Chats[0].ChatID != 42 || c.Chats[0].Kind != chatrule.KindDM || !c.Chats[0].IsApproved() || a != "m4x8z1" || title != "Sorting desk" || c.Agent != "" || c.Offset != 7 {
			t.Fatalf("default: %+v", c)
		}
		if sp, _ := s.config("spare"); len(sp.Chats) != 0 || sp.Agent != "k3f9a2" {
			t.Fatalf("unpaired: %+v", sp)
		}
		all, err := loadBatches(inbox, nil)
		if err != nil || len(all) != 2 || all[0].State != stateHeld || all[1].State != stateReady {
			t.Fatalf("batches %v %+v", err, all)
		}
		if d := recentDeliveries(inbox, 5); len(d) != 1 {
			t.Fatalf("delivered history: %+v", d)
		}
		if days, _ := filepath.Glob(filepath.Join(inbox, "20*")); len(days) != 0 {
			t.Fatalf("left behind: %v", days)
		}
		b, _ := os.ReadFile(path)
		if !strings.Contains(string(b), `"v": 3`) {
			t.Fatalf("not v3:\n%s", b)
		}
	}
	check(s)
	// Run again on a v1 file (as if the crash came before the new write): the
	// backup isn't overwritten, nothing moves twice, nothing moves into itself.
	must(t, os.WriteFile(path, []byte(strings.Replace(v1, `"offset":7`, `"offset":7,"debounceSeconds":3`, 1)), 0o600))
	check(load())
	if b, _ := os.ReadFile(path + ".v1.bak"); string(b) != v1 {
		t.Fatal("backup overwritten")
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("telegram.json is %v", fi.Mode().Perm())
	}
	check(load()) // v3: left alone
	if _, err := os.Stat(path + ".v2.bak"); err == nil {
		t.Error("a v1 file made a v2 backup")
	}
}

// A whole session with a token the network can't reach: the token is in no
// log line, no error and no status.
func TestTokenNeverShown(t *testing.T) {
	f := newFake(t)
	h := newService(t, f)
	l := &logs{}
	h.Logf = l.logf
	if code, out := h.do(t, "POST", `{"op":"setup","token":"`+testToken+`"}`); code != 200 {
		t.Fatalf("setup: %d %s", code, out)
	}
	f.srv.Close() // Go's errors quote the URL, token and all
	_, _ = h.do(t, "POST", `{"op":"retry"}`)
	time.Sleep(300 * time.Millisecond)
	_, status := h.do(t, "GET", "?recent=1")
	b, _ := os.ReadFile(h.Path)
	for what, s := range map[string]string{"log": l.all(), "status": status, "telegram.json": string(b)} {
		if strings.Contains(s, testToken) || strings.Contains(s, strings.SplitN(testToken, ":", 2)[1]) {
			t.Errorf("the token is in the %s:\n%s", what, s)
		}
	}
	if !strings.Contains(status, `"error"`) {
		t.Errorf("no error shown: %s", status)
	}
}
