package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	chatrule "github.com/brushknight/agents-deck/backend/internal/domain/chat"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/testkit"
)

// guarded is an unpaired bridge waiting for a code, on a hand-moved clock.
func guarded(t *testing.T, f *fakeAPI) (*harness, *clock, *logs) {
	clk := testkit.NewClock(time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC))
	h := newHarness(t, f, Config{ID: "default", PairCode: "ABCD2345", PairUntil: clk.Now().Add(time.Hour), Agent: "m4x8z1"})
	h.Now = clk.Now
	l := &logs{}
	h.Logf = l.logf
	return h, clk, l
}

// Five failed tries in an hour do nothing visible; the sixth opens an
// alert, cancels the waiting code and ignores the sender, who then gets no
// answer even with a right code.
func TestSixthTryAlerts(t *testing.T) {
	f := newFake(t)
	h, clk, l := guarded(t, f)
	var changed atomic.Int32
	h.Changed = func() { changed.Add(1) }
	ctx := context.Background()
	for i := range 5 {
		must(t, h.handle(ctx, msg(int64(i+1), 77, "/start WRONG00"+fmt.Sprint(i))))
		clk.Add(5 * time.Minute)
	}
	c := h.Config()
	if len(c.Alerts()) != 0 || c.PairCode == "" || changed.Load() != 0 {
		t.Fatalf("after 5: %+v", c)
	}
	must(t, h.handle(ctx, msg(6, 77, "/start")))
	c = h.Config()
	a := c.Alerts()
	if len(a) != 1 || a[0].Key != "user:77" || a[0].Name != "Test User" || a[0].Fails != 6 || c.PairCode != "" || changed.Load() != 1 {
		t.Fatalf("after 6: %+v %+v", a, c)
	}
	if want := clk.Now().Add(24 * time.Hour); !a[0].IgnoredUntil.Equal(want) {
		t.Fatalf("ignored until %v, want %v", a[0].IgnoredUntil, want)
	}
	if !strings.Contains(l.all(), "alert: 6 failed tries in an hour from user:77") || strings.Contains(l.all(), "WRONG") {
		t.Fatalf("log:\n%s", l.all())
	}
	// A new code: the ignored account can't use it.
	must(t, h.Update(func(c *Config) { c.PairCode, c.PairUntil = "EFGH6789", clk.Now().Add(time.Minute) }))
	n := len(f.replies())
	must(t, h.handle(ctx, msg(7, 77, "/start EFGH6789")))
	must(t, h.handle(ctx, msg(8, 77, "made-up note")))
	if c := h.Config(); c.pendingDM(77) != nil || len(f.replies()) != n {
		t.Fatalf("an ignored account got in or an answer: %+v %q", c.Chats, f.replies()[n:])
	}
}

// Tries 61 minutes apart never add up to an alert.
func TestTriesAnHourApart(t *testing.T) {
	f := newFake(t)
	h, clk, _ := guarded(t, f)
	for i := range 10 {
		must(t, h.handle(context.Background(), msg(int64(i+1), 77, "/start WRONG000")))
		clk.Add(61 * time.Minute)
	}
	if s := h.Config().sender("user:77"); s == nil || s.Open() || s.Total != 10 || s.Fails != 1 {
		t.Fatalf("sender %+v", s)
	}
}

// The window slides: one try, four just before the hour since it is up and
// two just after make six within an hour of each other, and open an alert
// (a fixed hour from the first try would have started over).
func TestWindowSlides(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	var c Config
	c.fail("user:77", "", t0)
	for i := range 4 {
		if c.fail("user:77", "", t0.Add(59*time.Minute+time.Duration(i)*time.Second)) {
			t.Fatalf("alert at try %d", i+2)
		}
	}
	if c.fail("user:77", "", t0.Add(61*time.Minute)) {
		t.Fatal("alert with the first try more than an hour back")
	}
	if !c.fail("user:77", "", t0.Add(61*time.Minute+time.Second)) {
		t.Fatalf("no alert: %+v", c.sender("user:77"))
	}
	if s := c.sender("user:77"); len(s.Tries) != 6 || s.Fails != 6 || s.Total != 7 {
		t.Fatalf("sender %+v", s)
	}
	// The bot-wide count: more than 20 in the last hour; only that hour is kept.
	var b Config
	for i := range 30 {
		at := t0.Add(time.Duration(i) * 3 * time.Minute) // 20 an hour
		if b.fail(botWideSender, "", at) {
			t.Fatalf("bot-wide alert at %d with 20 an hour", i)
		}
	}
	if s := b.sender(botWideSender); len(s.Tries) != 20 || s.Fails != 20 {
		t.Fatalf("kept %d", len(s.Tries))
	}
}

// Each try while ignored pushes the end out by 24 hours, never past 7 days
// after it started.
func TestIgnoreCap(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	var c Config
	for range 6 {
		c.fail("user:77", "", now)
	}
	start := now
	for i := range 20 {
		now = now.Add(time.Minute)
		c.fail("user:77", "", now)
		want := start.Add(time.Duration(i+2) * 24 * time.Hour)
		if limit := start.Add(7 * 24 * time.Hour); want.After(limit) {
			want = limit
		}
		if got := c.sender("user:77").IgnoredUntil; !got.Equal(want) {
			t.Fatalf("try %d: until %v, want %v", i, got, want)
		}
	}
}

// Every failure gets the same line, once a day per sender: a wrong, an
// expired or a missing code, or /link from an account that isn't paired.
// Plain messages from strangers get nothing.
func TestIdenticalFailureReplies(t *testing.T) {
	f := newFake(t)
	h, clk, _ := guarded(t, f)
	ctx := context.Background()
	for i, text := range []string{"/start WRONG000", "/start", "/link", "made-up note"} {
		must(t, h.handle(ctx, msg(int64(i+1), int64(100+i), text)))
	}
	must(t, h.Update(func(c *Config) { c.PairUntil = clk.Now().Add(-time.Second) })) // expired
	must(t, h.handle(ctx, msg(9, 104, "/start ABCD2345")))
	must(t, h.handle(ctx, msg(10, 104, "/start ABCD2345"))) // the same sender again: once a day
	if r := f.replies(); len(r) != 4 || strings.Join(r, "|") != strings.Repeat(txtPrivate+"|", 3)+txtPrivate {
		t.Fatalf("answers %q", r)
	}
	clk.Add(24 * time.Hour)
	must(t, h.handle(ctx, msg(11, 104, "/start ABCD2345")))
	if r := f.replies(); len(r) != 5 {
		t.Fatalf("next day: %q", r)
	}
}

// More than 20 failed tries in an hour from anyone open one bot-wide alert
// and cancel the code, even though no one account reached six.
func TestBotWideAlert(t *testing.T) {
	f := newFake(t)
	h, _, _ := guarded(t, f)
	for i := range 25 {
		must(t, h.handle(context.Background(), msg(int64(i+1), int64(1000+i), "/start WRONG000")))
	}
	c := h.Config()
	a := c.Alerts()
	if len(a) != 1 || a[0].Key != "bot" || a[0].Fails != 25 || a[0].Total != 25 || c.PairCode != "" {
		t.Fatalf("alerts %+v, code %q", a, c.PairCode)
	}
}

// In a group, /start and /link from anyone but the paired account count
// for the account and for the group, and get no answer there. A group
// ignored that way still works for the paired account once approved.
func TestGroupTriesCount(t *testing.T) {
	f := newFake(t)
	h, _ := chatHarness(t, f)
	ctx := context.Background()
	linkApproved(t, h, 1)
	must(t, h.Update(func(c *Config) { c.chat(groupID).Agent = "k3f9a2" }))
	n := len(f.replies())
	for i := range 6 {
		must(t, h.handle(ctx, groupMsg(int64(10+i), int64(200+i%2), "/link")))
	}
	c := h.Config()
	if g := c.sender(chatKey(groupID)); g == nil || !g.Open() || g.Name != "Made-up  Team" {
		t.Fatalf("group %+v", g)
	}
	if u := c.sender("user:200"); u == nil || u.Fails != 3 || u.Open() {
		t.Fatalf("account %+v", u)
	}
	if c.sender(userKey(paired)) != nil || len(f.replies()) != n {
		t.Fatalf("the paired account counted, or an answer in the group: %q", f.replies()[n:])
	}
	must(t, h.handle(ctx, groupMsg(20, paired, "made-up note")))
	h.CloseNow()
	if got := h.prompts(); len(got) != 1 || got[0].agent != "k3f9a2" {
		t.Fatalf("the paired account's group stopped: %v", got)
	}
}

// Deny ignores who asked for 24 hours: the account for a private chat; for
// a group only the group, so the paired account's /link there goes
// unanswered while its private chat keeps working.
func TestDenyBlocks(t *testing.T) {
	f := newFake(t)
	h, clk, _ := guarded(t, f)
	ctx := context.Background()
	must(t, h.handle(ctx, msg(1, 77, "/start ABCD2345")))
	must(t, h.Deny(ctx, 77))
	s := h.Config().sender("user:77")
	if s == nil || !s.ignored(clk.Now()) || s.Open() || !s.IgnoredUntil.Equal(clk.Now().Add(24*time.Hour)) {
		t.Fatalf("denied account %+v", s)
	}

	f2 := newFake(t)
	g, _ := chatHarness(t, f2)
	must(t, g.handle(ctx, groupMsg(1, paired, "/link")))
	must(t, g.Deny(ctx, groupID))
	n := len(f2.replies())
	must(t, g.handle(ctx, groupMsg(2, paired, "/link")))
	if g.Config().chat(groupID) != nil || len(f2.replies()) != n {
		t.Fatalf("/link in a denied group: %+v %q", g.Config().Chats, f2.replies()[n:])
	}
	if c := g.Config(); c.sender(userKey(paired)) != nil || c.UserID != paired {
		t.Fatalf("the paired account was blocked: %+v", c)
	}
	must(t, g.handle(ctx, msg(3, paired, "made-up private note")))
	g.CloseNow()
	if len(g.prompts()) != 1 {
		t.Fatal("the private chat stopped after a group deny")
	}
}

// A quiet sender with no open alert is forgotten after 7 days; at most 200
// are kept, the oldest quiet ones going first. Names are cleaned and cut.
func TestSendersForgotten(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	var c Config
	c.fail("user:1", "made-up\x07"+strings.Repeat("n", 100), now)
	for range 6 {
		c.fail("user:2", "", now)
	}
	if name := c.sender("user:1").Name; len([]rune(name)) > 64 || !strings.HasPrefix(name, "made-up n") || strings.ContainsRune(name, 7) {
		t.Fatalf("name %q", name)
	}
	c.prune(now.Add(8 * 24 * time.Hour))
	if c.sender("user:1") != nil || c.sender("user:2") == nil {
		t.Fatalf("after 8 days: %+v", c.Senders)
	}
	c.ack("", now.Add(8*24*time.Hour))
	c.prune(now.Add(16 * 24 * time.Hour))
	if len(c.Senders) != 0 {
		t.Fatalf("acknowledged and quiet: %+v", c.Senders)
	}
	for i := range 6 {
		c.fail("user:9", "", now) // an open alert, the oldest
		_ = i
	}
	for i := range 205 {
		c.fail(fmt.Sprintf("user:%d", 1000+i), "", now.Add(time.Duration(i)*time.Second))
	}
	c.prune(now.Add(time.Hour))
	if len(c.Senders) != 200 || c.sender("user:9") == nil || c.sender("user:1000") != nil || c.sender("user:1204") == nil {
		t.Fatalf("kept %d, alert kept %v", len(c.Senders), c.sender("user:9") != nil)
	}
}

// ack over /local/telegram closes the alerts (one, or all); the ignore
// lifts with time. Status lists open alerts only.
func TestServiceAck(t *testing.T) {
	f := newFake(t)
	h := newService(t, f)
	if code, out := h.do(t, "POST", `{"op":"setup","token":"`+testToken+`"}`); code != 200 {
		t.Fatalf("setup: %d %s", code, out)
	}
	var events atomic.Int32
	h.Changed = func() { events.Add(1) }
	if code, out := h.do(t, "POST", `{"op":"ack"}`); code != 409 || !strings.Contains(out, "no open alert") {
		t.Fatalf("ack with none: %d %s", code, out)
	}
	must(t, h.update("default", func(c *Config) {
		for range 6 {
			c.fail("user:77", "Sam Example", time.Now())
			c.fail("user:78", "", time.Now())
		}
	}))
	status := func() BridgeStatus {
		_, out := h.do(t, "GET", "")
		var res struct{ Bridges []BridgeStatus }
		json.Unmarshal([]byte(out), &res)
		return res.Bridges[0]
	}
	if a := status().Alerts; len(a) != 2 || a[0].Name != "Sam Example" {
		t.Fatalf("alerts %+v", a)
	}
	if code, out := h.do(t, "POST", `{"op":"ack","sender":"user:77"}`); code != 200 {
		t.Fatalf("ack one: %d %s", code, out)
	}
	if a := status().Alerts; len(a) != 1 || a[0].Key != "user:78" {
		t.Fatalf("after ack: %+v", a)
	}
	c, _ := h.config("default")
	if !c.sender("user:77").ignored(time.Now()) {
		t.Fatal("ack lifted the ignore")
	}
	if code, _ := h.do(t, "POST", `{"op":"ack"}`); code != 200 || len(status().Alerts) != 0 || events.Load() != 2 {
		t.Fatalf("ack all: %d alerts, %d events", len(status().Alerts), events.Load())
	}
}

// The account whose direct chat waits for approval isn't a stranger: its
// /link in a group, however often, is never a failed try.
func TestPendingOwnerLinkNotCounted(t *testing.T) {
	f := newFake(t)
	h, clk, _ := guarded(t, f)
	ctx := context.Background()
	must(t, h.handle(ctx, msg(1, 42, "/start ABCD2345")))
	for i := range 8 {
		must(t, h.handle(ctx, groupMsg(int64(2+i), 42, "/link")))
		clk.Add(time.Minute)
	}
	c := h.Config()
	if c.sender(userKey(42)) != nil || c.sender(chatKey(groupID)) != nil || c.sender(botWideSender) != nil || len(c.Alerts()) != 0 {
		t.Fatalf("counted: %+v", c.Senders)
	}
}

// The deck's notices are counts across every bridge, oldest first: chats
// waiting for approval and open alerts. No names, no ids, no titles.
func TestNoticesCountsOnly(t *testing.T) {
	f := newFake(t)
	h := newService(t, f)
	if code, out := h.do(t, "POST", `{"op":"setup","token":"`+testToken+`"}`); code != 200 {
		t.Fatalf("setup: %d %s", code, out)
	}
	if n := h.Notices(); len(n) != 0 {
		t.Fatalf("nothing waits: %+v", n)
	}
	t0 := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	must(t, h.update("default", func(c *Config) {
		c.Chats = append(c.Chats,
			chatrule.Link{ChatID: 52710044, Kind: chatrule.KindDM, Title: "Sam Example", FromName: "Sam Example", FromID: 52710044, RequestedAt: t0.Add(time.Hour)},
			chatrule.Link{ChatID: -1004, Kind: chatrule.KindGroup, Title: "night-crew", FromID: 42, RequestedAt: t0},
			chatrule.Link{ChatID: -1005, Kind: chatrule.KindGroup, Title: "approved-crew", Approval: chatrule.Approved})
		for range 6 {
			c.fail("user:77", "Robin Vale", t0.Add(2*time.Hour))
		}
	}))
	n := h.Notices()
	want := []model.Notice{{Kind: model.NoticeTelegramApproval, Count: 2, Since: t0}, {Kind: model.NoticeTelegramAlert, Count: 1, Since: t0.Add(2 * time.Hour)}}
	if fmt.Sprint(n) != fmt.Sprint(want) {
		t.Fatalf("notices %+v, want %+v", n, want)
	}
	b, _ := json.Marshal(n)
	for _, leak := range []string{"Sam", "Robin", "night", "52710044", "-1004", "77"} {
		if strings.Contains(string(b), leak) {
			t.Errorf("%q in the notices: %s", leak, b)
		}
	}
}

// A new pairing code drops a direct chat that was waiting: the notices
// change, and Changed fires so screens and boards hear of it at once.
func TestPairClearsNotice(t *testing.T) {
	f := newFake(t)
	h := newService(t, f)
	if code, out := h.do(t, "POST", `{"op":"setup","token":"`+testToken+`"}`); code != 200 {
		t.Fatalf("setup: %d %s", code, out)
	}
	must(t, h.update("default", func(c *Config) {
		c.Chats = append(c.Chats, chatrule.Link{ChatID: 52710044, Kind: chatrule.KindDM, FromID: 52710044, RequestedAt: time.Now()})
	}))
	if n := h.Notices(); len(n) != 1 {
		t.Fatalf("before: %+v", n)
	}
	var changed atomic.Int32
	h.Changed = func() { changed.Add(1) }
	if code, out := h.do(t, "POST", `{"op":"pair"}`); code != 200 {
		t.Fatalf("pair: %d %s", code, out)
	}
	if n := h.Notices(); len(n) != 0 || changed.Load() == 0 {
		t.Fatalf("after pair: %+v, changed %d", n, changed.Load())
	}
	changed.Store(0)
	if code, _ := h.do(t, "POST", `{"op":"off"}`); code != 200 || changed.Load() == 0 {
		t.Fatalf("off: %d, changed %d", code, changed.Load())
	}
}

// The bot-wide count keeps only the last hour's try times, 500 at most, so
// an attack can't grow memory or telegram.json.
func TestBotWideKeepsLastHourOnly(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	var c Config
	for i := range 800 {
		c.fail(botWideSender, "", t0.Add(time.Duration(i)*time.Second))
	}
	if s := c.sender(botWideSender); len(s.Tries) != 500 || s.Fails != 500 || s.Total != 800 {
		t.Fatalf("kept %d, fails %d", len(s.Tries), s.Fails)
	}
	c.fail(botWideSender, "", t0.Add(3*time.Hour))
	if s := c.sender(botWideSender); len(s.Tries) != 1 {
		t.Fatalf("an hour later: kept %d", len(s.Tries))
	}
}

// Blocked lists senders ignored now with no open alert: acknowledged ones
// and denied ones; open alerts and lifted ignores aren't in it.
func TestBlockedList(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	var c Config
	for range 6 {
		c.fail("user:1", "", now)
		c.fail("user:2", "", now)
	}
	c.block("chat:-1004", "night-crew", now.Add(-time.Hour))
	c.block("user:3", "", now.Add(-25*time.Hour)) // lifted
	c.ack("user:1", now)
	b := c.Blocked(now)
	if len(b) != 2 || b[0].Key != "chat:-1004" || b[1].Key != "user:1" {
		t.Fatalf("blocked %+v", b)
	}
}
