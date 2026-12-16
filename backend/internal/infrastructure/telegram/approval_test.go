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

// clock is a test's time, moved by hand.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func inboxFiles(t *testing.T, inbox string) []string {
	t.Helper()
	var out []string
	filepath.Walk(inbox, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// While a private chat waits for approval nothing it sends is kept: no
// batch, no file, no prompt. The bot says so at most once every 10
// minutes, and never logs the code or the text.
func TestPendingKeepsNothing(t *testing.T) {
	f := newFake(t)
	clk := &clock{now: time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)}
	h := newHarness(t, f, Config{ID: "default", PairCode: "ABCD2345", PairUntil: clk.Now().Add(time.Minute), Agent: "m4x8z1"})
	h.Now = clk.Now
	l := &logs{}
	h.Logf = l.logf
	ctx := context.Background()

	must(t, h.handle(ctx, msg(1, 42, "/start ABCD-2345")))
	must(t, h.handle(ctx, msg(2, 42, "made-up secret one")))
	clk.add(9 * time.Minute)
	must(t, h.handle(ctx, msg(3, 42, "/status")))
	clk.add(time.Minute)
	m := msg(4, 42, "")
	m.Document = &botapi.Document{FileID: "doc1", FileName: "made-up.pdf"}
	must(t, h.handle(ctx, m))
	h.CloseNow()

	if r := f.replies(); len(r) != 2 || r[0] != txtApprovalAsked || r[1] != txtAwaitingApproval {
		t.Fatalf("answers %q", r)
	}
	if got := h.prompts(); len(got) != 0 {
		t.Fatalf("delivered while waiting: %v", got)
	}
	if files := inboxFiles(t, h.inbox); len(files) != 0 {
		t.Fatalf("kept while waiting: %v", files)
	}
	if s := l.all(); strings.Contains(s, "ABCD") || strings.Contains(s, "made-up") {
		t.Fatalf("a code or a message in the log:\n%s", s)
	}
	// The code is used up: someone else with it is a stranger.
	must(t, h.handle(ctx, msg(5, 77, "/start ABCD2345")))
	if c := h.Config(); len(c.Chats) != 1 || c.pendingDM(77) != nil || len(f.replies()) != 3 || f.replies()[2] != txtPrivate {
		t.Fatalf("a second account with the used code: %+v %q", c.Chats, f.replies())
	}
	// Approved, it works as before.
	must(t, h.Approve(ctx, 42))
	must(t, h.handle(ctx, msg(6, 42, "made-up note")))
	h.CloseNow()
	if got := h.prompts(); len(got) != 1 || got[0].agent != "m4x8z1" {
		t.Fatalf("after approval: %v", got)
	}
}

// Denying a private chat removes it and leaves the account unpaired: the
// bot says so once, then ignores it, and only a new code can ask again.
func TestDenyUnpairs(t *testing.T) {
	f := newFake(t)
	h := newHarness(t, f, Config{ID: "default", PairCode: "ABCD2345", PairUntil: time.Now().Add(time.Minute), Agent: "m4x8z1"})
	ctx := context.Background()
	must(t, h.handle(ctx, msg(1, 42, "/start ABCD2345")))
	must(t, h.Deny(ctx, 42))
	c := h.Config()
	if c.UserID != 0 || len(c.Chats) != 0 || c.PairCode != "" {
		t.Fatalf("after deny: %+v", c)
	}
	if a, _ := c.DMAgent(); a != "m4x8z1" {
		t.Fatalf("the agent picked for the private chat went: %+v", c)
	}
	must(t, h.handle(ctx, msg(2, 42, "made-up note")))
	must(t, h.handle(ctx, msg(3, 42, "/start ABCD2345")))
	h.CloseNow()
	if r := f.replies(); len(r) != 2 || r[1] != txtDenied {
		t.Fatalf("answers %q", r)
	}
	if len(h.prompts()) != 0 || len(inboxFiles(t, h.inbox)) != 0 {
		t.Fatal("a denied chat got through")
	}
	// Approve and deny only act on a chat that waits.
	must(t, h.Approve(ctx, 42))
	must(t, h.Deny(ctx, 42))
	if c := h.Config(); c.UserID != 0 || len(f.replies()) != 2 {
		t.Fatalf("acted on no waiting chat: %+v %q", c, f.replies())
	}
}

// A group linked with /link waits too, even though the paired account sent
// it: other members could reach its agent. Denying it removes the group and
// never touches the paired account.
func TestGroupWaitsForApproval(t *testing.T) {
	f := newFake(t)
	h, _ := chatHarness(t, f)
	ctx := context.Background()
	must(t, h.handle(ctx, groupMsg(1, paired, "/link")))
	must(t, h.handle(ctx, groupMsg(2, paired, "/link")))
	must(t, h.handle(ctx, groupMsg(3, paired, "made-up group note")))
	must(t, h.handle(ctx, groupMsg(4, paired, "/help")))
	h.CloseNow()
	l := h.Config().chat(groupID)
	if l == nil || l.IsApproved() || l.FromID != paired || l.FromName != "Test User" || l.RequestedAt.IsZero() {
		t.Fatalf("group %+v", l)
	}
	if r := f.replies(); len(r) != 1 || r[0] != txtGroupAwaiting {
		t.Fatalf("answers %q", r)
	}
	if len(h.prompts()) != 0 || len(inboxFiles(t, h.inbox)) != 0 {
		t.Fatal("a waiting group got through")
	}
	must(t, h.Deny(ctx, groupID))
	c := h.Config()
	if c.chat(groupID) != nil || c.UserID != paired || !c.chat(paired).IsApproved() {
		t.Fatalf("after deny: %+v", c)
	}
	if r := f.replies(); r[len(r)-1] != txtDenied || f.chatsSent()[len(r)-1] != fmt.Sprint(groupID) {
		t.Fatalf("deny answer %q", r)
	}
	// The private chat still works.
	must(t, h.handle(ctx, msg(5, paired, "made-up private note")))
	h.CloseNow()
	if got := h.prompts(); len(got) != 1 {
		t.Fatalf("private chat after a group deny: %v", got)
	}
}

// A new pairing code drops a private chat still waiting from the last one.
func TestPairDropsWaiting(t *testing.T) {
	c := Config{ID: "default", Chats: []chatrule.Link{
		{ChatID: 42, Kind: chatrule.KindDM, Approval: chatrule.Pending, FromID: 42},
		{ChatID: groupID, Kind: chatrule.KindGroup, Approval: chatrule.Approved},
	}}
	c.unpair()
	if len(c.Chats) != 1 || c.Chats[0].ChatID != groupID {
		t.Fatalf("chats %+v", c.Chats)
	}
}

// A v2 file's chats were all made by the paired account: they come out
// approved, with a backup of the v2 file. In a v3 file a chat with no mark
// waits, so a mistake fails closed.
func TestMigrateV2Approves(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "telegram.json")
	v2 := `{"v":2,"bridges":[{"id":"default","userId":42,"userName":"Test User","chats":[` +
		`{"chatId":42,"kind":"dm","agent":"m4x8z1","linkedAt":"2026-12-01T09:00:00Z"},` +
		`{"chatId":-1001,"kind":"group","title":"Made-up Team","agent":"k3f9a2"}]}]}`
	must(t, os.WriteFile(path, []byte(v2), 0o600))
	s := &Service{Path: path, Dir: filepath.Join(dir, "telegram"), Logf: t.Logf}
	must(t, s.load())
	c, _ := s.config("default")
	if len(c.Chats) != 2 || !c.Chats[0].IsApproved() || !c.Chats[1].IsApproved() ||
		!c.Chats[0].ApprovedAt.Equal(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)) || c.Chats[1].ApprovedAt.IsZero() {
		t.Fatalf("chats %+v", c.Chats)
	}
	if b, err := os.ReadFile(path + ".v2.bak"); err != nil || string(b) != v2 {
		t.Fatalf("backup %v %s", err, b)
	}
	var f file
	b, _ := os.ReadFile(path)
	must(t, json.Unmarshal(b, &f))
	if f.V != 3 {
		t.Fatalf("v%d", f.V)
	}

	v3 := `{"v":3,"bridges":[{"id":"default","userId":42,"chats":[{"chatId":42,"kind":"dm","approval":"approved"},{"chatId":-1001,"kind":"group","agent":"k3f9a2"}]}]}`
	must(t, os.WriteFile(path, []byte(v3), 0o600))
	must(t, s.load())
	c, _ = s.config("default")
	if g := c.chat(-1001); g == nil || g.IsApproved() {
		t.Fatalf("a v3 chat with no mark: %+v", g)
	}
}

// approve and deny over /local/telegram, with the bridge running and not:
// the chat is told only while it runs; with two chats waiting, the call
// says which.
func TestServiceApproval(t *testing.T) {
	f := newFake(t)
	h := newService(t, f)
	if code, out := h.do(t, "POST", `{"op":"setup","token":"`+testToken+`"}`); code != 200 {
		t.Fatalf("setup: %d %s", code, out)
	}
	var code_ struct{ PairCode string }
	_, out := h.do(t, "POST", `{"op":"pair"}`)
	json.Unmarshal([]byte(out), &code_)
	b := h.runOf("default").bridge
	ctx := context.Background()
	must(t, b.handle(ctx, msg(1, 42, "/start "+code_.PairCode)))
	post := func(body string) (int, BridgeStatus, string) {
		t.Helper()
		code, out := h.do(t, "POST", body)
		var st BridgeStatus
		json.Unmarshal([]byte(out), &st)
		return code, st, out
	}
	if code, st, out := post(`{"op":"approve"}`); code != 200 || st.UserID != 42 || st.Chat == nil || !st.Chat.IsApproved() || st.Chat.Kind != chatrule.KindDM {
		t.Fatalf("approve: %d %s", code, out)
	}
	if code, _, out := post(`{"op":"deny","chat":"42"}`); code != 409 || !strings.Contains(out, "already approved") {
		t.Fatalf("deny an approved chat: %d %s", code, out)
	}
	// Two groups wait: say which.
	f.member[fmt.Sprint(groupID)] = "administrator"
	f.member["-1002"] = "administrator"
	must(t, b.handle(ctx, groupMsg(2, 42, "/link")))
	g2 := groupMsg(3, 42, "/link")
	g2.Chat = botapi.Chat{ID: -1002, Type: "group", Title: "Made-up Second"}
	must(t, b.handle(ctx, g2))
	if code, _, out := post(`{"op":"approve"}`); code != 400 || !strings.Contains(out, "2 chats are waiting") {
		t.Fatalf("approve with two waiting: %d %s", code, out)
	}
	if code, st, out := post(`{"op":"deny","chat":"made-up second"}`); code != 200 || st.Chat == nil || st.Chat.ChatID != -1002 || len(st.Chats) != 2 {
		t.Fatalf("deny: %d %s", code, out)
	}
	// Not running: the config changes; nobody is told.
	h.stop("default")
	n := len(f.replies())
	if code, st, out := post(fmt.Sprintf(`{"op":"approve","chat":"%d"}`, groupID)); code != 200 || st.Chat == nil || !st.Chat.IsApproved() {
		t.Fatalf("approve while off: %d %s", code, out)
	}
	if len(f.replies()) != n {
		t.Fatalf("told while off: %q", f.replies()[n:])
	}
	if c, _ := h.config("default"); !c.chat(groupID).IsApproved() {
		t.Fatalf("not saved: %+v", c.Chats)
	}
}

// An older build (v2) that loads a v3 file drops the approval marks and
// writes v2 back. With telegram.json.v2.bak there, the move to v3 already
// happened: nothing is approved again, the chats without a mark wait.
func TestOlderBuildRewriteFailsClosed(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "telegram.json")
	s := &Service{Path: path, Dir: filepath.Join(dir, "telegram"), Logf: t.Logf}
	// The first move: v2 → v3, approved, with the backup.
	must(t, os.WriteFile(path, []byte(`{"v":2,"bridges":[{"id":"default","userId":42,"chats":[{"chatId":42,"kind":"dm"},{"chatId":-1001,"kind":"group","agent":"k3f9a2"}]}]}`), 0o600))
	must(t, s.load())
	// A group asks, so v3 holds an approved and a pending chat.
	must(t, s.update("default", func(c *Config) {
		c.Chats = append(c.Chats, chatrule.Link{ChatID: -1002, Kind: chatrule.KindGroup, Approval: chatrule.Pending, FromID: 42})
	}))
	// The older build rewrites it as v2, dropping the approval fields.
	older := `{"v":2,"bridges":[{"id":"default","userId":42,"chats":[{"chatId":42,"kind":"dm"},{"chatId":-1001,"kind":"group","agent":"k3f9a2"},{"chatId":-1002,"kind":"group"}]}]}`
	must(t, os.WriteFile(path, []byte(older), 0o600))
	l := &logs{}
	s = &Service{Path: path, Dir: filepath.Join(dir, "telegram"), Logf: l.logf}
	must(t, s.load())
	c, _ := s.config("default")
	if c.chat(-1002).IsApproved() || c.chat(-1001).IsApproved() {
		t.Fatalf("approved again after an older build's rewrite: %+v", c.Chats)
	}
	if !strings.Contains(l.all(), "an older agents deck rewrote telegram.json: chats wait for approval again") {
		t.Fatalf("log:\n%s", l.all())
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), `"v": 3`) {
		t.Fatalf("not v3:\n%s", b)
	}
	// The paired account's own direct chat is approved: it pairs only by approval or agentctl.
	b := NewBridge(c)
	if !b.Config().chat(42).IsApproved() {
		t.Fatal("the paired account's direct chat")
	}
}

// The account that sent the right code, while its direct chat waits, sends
// /link in a group: it's told in the direct chat, at most once every 10
// minutes, and nothing is posted in the group or kept.
func TestLinkBeforeDirectChatApproved(t *testing.T) {
	f := newFake(t)
	clk := &clock{now: time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)}
	h := newHarness(t, f, Config{ID: "default", PairCode: "ABCD2345", PairUntil: clk.Now().Add(time.Minute)})
	h.Now = clk.Now
	ctx := context.Background()
	must(t, h.handle(ctx, msg(1, 42, "/start ABCD2345")))
	must(t, h.handle(ctx, groupMsg(2, 42, "/link")))
	must(t, h.handle(ctx, groupMsg(3, 42, "/link")))
	clk.add(10 * time.Minute)
	must(t, h.handle(ctx, groupMsg(4, 42, "/link")))
	r, to := f.replies(), f.chatsSent()
	if len(r) != 3 || r[1] != txtApproveDMFirst || r[2] != txtApproveDMFirst || to[1] != "42" || to[2] != "42" {
		t.Fatalf("answers %q to %v", r, to)
	}
	if h.Config().chat(groupID) != nil {
		t.Fatal("the group was linked")
	}
}
