package chat

import (
	"strings"
	"testing"
	"time"
)

const (
	paired   = int64(4242)
	stranger = int64(5151)
	asker    = int64(6161) // sent the right code; its private chat waits
	group    = int64(-1007)
	waiting  = int64(-1008) // a group that waits for approval
	left     = int64(-1009) // a group the bot was removed from
	denied   = int64(-1010) // a group that was denied: ignored
	unknown  = int64(-1011) // a group no one linked
)

var t0 = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

// pairedBook: the paired account, its private chat, an approved group, one
// that waits, one the bot left and one that was denied.
func pairedBook() Book {
	b := Book{UserID: paired, UserName: "Robin Vale", Chats: []Link{
		{ChatID: group, Kind: KindSupergroup, Title: "night crew", Approval: Approved, Agent: "m4x8z1"},
		{ChatID: waiting, Kind: KindGroup, Title: "day crew", Approval: Pending, FromID: paired},
		{ChatID: left, Kind: KindGroup, Title: "old crew", Approval: Approved, Left: true},
		{ChatID: denied, Kind: KindGroup, Title: "loud crew"},
	}}
	b.EnsureDM(t0)
	b.DenyChat(denied, t0)
	return b
}

// codeBook: before pairing, a code waits, and one account's private chat
// waits for approval already.
func codeBook() Book {
	b := Book{PairCode: "8DHV9PBT", PairUntil: t0.Add(10 * time.Minute)}
	b.AskDM(asker, "Sam Example", t0)
	b.PairCode, b.PairUntil = "8DHV9PBT", t0.Add(10*time.Minute) // a new code since
	return b
}

// Who may talk to the deck: every kind of sender, in private and in
// groups, with every command.
func TestAdmit(t *testing.T) {
	ignoredUser := pairedBook()
	ignoredUser.Senders.Block(UserKey(stranger), "", t0)
	ignoredBefore := codeBook()
	ignoredBefore.Senders.Block(UserKey(stranger), "", t0)
	expired := codeBook()
	expired.PairUntil = t0.Add(-time.Second)
	expiresNow := codeBook()
	expiresNow.PairUntil = t0.Add(time.Minute) // the rows run at t0+1m: a code is good before its end, not at it
	for _, c := range []struct {
		name string
		book Book
		m    Message
		want Verdict
		fail bool
	}{
		// the paired account, in private
		{"paired: text", pairedBook(), Message{Chat: paired, From: paired}, Keep, false},
		{"paired: /start", pairedBook(), Message{Chat: paired, From: paired, Command: "/start"}, Help, false},
		{"paired: /help", pairedBook(), Message{Chat: paired, From: paired, Command: "/help"}, Help, false},
		{"paired: /status", pairedBook(), Message{Chat: paired, From: paired, Command: "/status"}, Status, false},
		{"paired: /link in private", pairedBook(), Message{Chat: paired, From: paired, Command: "/link"}, Keep, false},
		{"paired: /start with a code in private", pairedBook(), Message{Chat: paired, From: paired, Command: "/start", Arg: "8DHV9PBT"}, Help, false},

		// the paired account, in groups
		{"group: text", pairedBook(), Message{Chat: group, Group: true, From: paired}, Keep, false},
		{"group: /help", pairedBook(), Message{Chat: group, Group: true, From: paired, Command: "/help"}, Help, false},
		{"group: /status", pairedBook(), Message{Chat: group, Group: true, From: paired, Command: "/status"}, Status, false},
		{"group: /link again", pairedBook(), Message{Chat: group, Group: true, From: paired, Command: "/link"}, LinkGroup, false},
		{"group: a code shows to everyone", pairedBook(), Message{Chat: group, Group: true, From: paired, Command: "/start", Arg: "X"}, CodeInGroup, false},
		{"waiting group: text", pairedBook(), Message{Chat: waiting, Group: true, From: paired}, Awaiting, false},
		{"waiting group: /help", pairedBook(), Message{Chat: waiting, Group: true, From: paired, Command: "/help"}, Awaiting, false},
		{"waiting group: /link", pairedBook(), Message{Chat: waiting, Group: true, From: paired, Command: "/link"}, LinkGroup, false},
		{"left group: text", pairedBook(), Message{Chat: left, Group: true, From: paired}, Drop, false},
		{"left group: /status", pairedBook(), Message{Chat: left, Group: true, From: paired, Command: "/status"}, Status, false},
		{"unknown group: text", pairedBook(), Message{Chat: unknown, Group: true, From: paired}, Drop, false},
		{"unknown group: /help", pairedBook(), Message{Chat: unknown, Group: true, From: paired, Command: "/help"}, Drop, false},
		{"unknown group: /link", pairedBook(), Message{Chat: unknown, Group: true, From: paired, Command: "/link"}, LinkGroup, false},
		{"denied group: /link", pairedBook(), Message{Chat: denied, Group: true, From: paired, Command: "/link"}, Ignore, false},
		{"denied group: text", pairedBook(), Message{Chat: denied, Group: true, From: paired}, Drop, false},

		// anyone else
		{"stranger: text", pairedBook(), Message{Chat: stranger, From: stranger}, Stranger, false},
		{"stranger: /start", pairedBook(), Message{Chat: stranger, From: stranger, Command: "/start"}, Stranger, true},
		{"stranger: /link", pairedBook(), Message{Chat: stranger, From: stranger, Command: "/link"}, Stranger, true},
		{"stranger: /help", pairedBook(), Message{Chat: stranger, From: stranger, Command: "/help"}, Stranger, false},
		{"stranger: the old code once paired", pairedBook(), Message{Chat: stranger, From: stranger, Command: "/start", Arg: "8DHV9PBT"}, Stranger, true},
		{"stranger in a group: text", pairedBook(), Message{Chat: group, Group: true, From: stranger}, Stranger, false},
		{"stranger in a group: /start", pairedBook(), Message{Chat: group, Group: true, From: stranger, Command: "/start"}, Stranger, true},
		{"stranger in a group: /link", pairedBook(), Message{Chat: group, Group: true, From: stranger, Command: "/link"}, Stranger, true},
		{"ignored: text", ignoredUser, Message{Chat: stranger, From: stranger}, Ignore, false},
		{"ignored: /start", ignoredUser, Message{Chat: stranger, From: stranger, Command: "/start"}, Ignore, true},
		{"ignored in a group: /link", ignoredUser, Message{Chat: group, Group: true, From: stranger, Command: "/link"}, Ignore, true},
		{"anyone in a denied group: /start", pairedBook(), Message{Chat: denied, Group: true, From: stranger, Command: "/start"}, Ignore, true},
		{"anyone in a denied group: text", pairedBook(), Message{Chat: denied, Group: true, From: stranger}, Ignore, false},

		// before pairing
		{"the right code", codeBook(), Message{Chat: stranger, From: stranger, Command: "/start", Arg: "8dhv-9pbt"}, AskApproval, false},
		{"the right code, spaced", codeBook(), Message{Chat: stranger, From: stranger, Command: "/start", Arg: "8DHV 9PBT"}, AskApproval, false},
		{"a wrong code", codeBook(), Message{Chat: stranger, From: stranger, Command: "/start", Arg: "8DHV9PBX"}, Stranger, true},
		{"no code", codeBook(), Message{Chat: stranger, From: stranger, Command: "/start"}, Stranger, true},
		{"an expired code", expired, Message{Chat: stranger, From: stranger, Command: "/start", Arg: "8DHV9PBT"}, Stranger, true},
		{"a code at exactly its end", expiresNow, Message{Chat: stranger, From: stranger, Command: "/start", Arg: "8DHV9PBT"}, Stranger, true},
		{"the code with /link", codeBook(), Message{Chat: stranger, From: stranger, Command: "/link", Arg: "8DHV9PBT"}, Stranger, true},
		{"the right code from an ignored account", ignoredBefore, Message{Chat: stranger, From: stranger, Command: "/start", Arg: "8DHV9PBT"}, Ignore, true},
		{"the right code in a group", codeBook(), Message{Chat: group, Group: true, From: stranger, Command: "/start", Arg: "8DHV9PBT"}, Stranger, true},
		{"waiting account: text", codeBook(), Message{Chat: asker, From: asker}, Awaiting, false},
		{"waiting account: the code again", codeBook(), Message{Chat: asker, From: asker, Command: "/start", Arg: "8DHV9PBT"}, Awaiting, false},
		{"waiting account: /link in a group", codeBook(), Message{Chat: group, Group: true, From: asker, Command: "/link"}, ApproveDMFirst, false},
		{"waiting account: text in a group", codeBook(), Message{Chat: group, Group: true, From: asker}, Stranger, false},
		{"no one paired: /link in a group", codeBook(), Message{Chat: group, Group: true, From: stranger, Command: "/link"}, Stranger, true},
	} {
		v, fail := c.book.Admit(c.m, t0.Add(time.Minute))
		if v != c.want || fail != c.fail {
			t.Errorf("%s: %v, failed try %v; want %v, %v", c.name, v, fail, c.want, c.fail)
		}
	}
}

// Six tries count only inside the hour: the sixth exactly an hour after the
// first opens no alert, one a second sooner does.
func TestTriesAnHourApart(t *testing.T) {
	for _, c := range []struct {
		last  time.Duration
		alert bool
	}{{FailWindow, false}, {FailWindow - time.Second, true}} {
		b := codeBook()
		var opened []string
		for i := range FailsToAlert - 1 {
			opened = append(opened, b.Failed(stranger, "", stranger, "", false, t0.Add(time.Duration(i)*time.Second))...)
		}
		opened = append(opened, b.Failed(stranger, "", stranger, "", false, t0.Add(c.last))...)
		if got := len(opened) == 1; got != c.alert {
			t.Errorf("sixth try %v after the first: alerts %v, want an alert %v", c.last, opened, c.alert)
		}
	}
}

// Clean keeps newlines and tabs and makes every other control character a
// space, so nothing typed into a terminal can move its cursor or end a line.
func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"a\x1b[2Jb":        "a [2Jb",
		"a\rb":             "a b",
		"a\r\nb":           "a\nb",
		"a\x00b\x07c\x08d": "a b c d",
		"a\x7fb\u0085c":    "a b c",
		"a\tb\nc":          "a\tb\nc",
		"  \x1b x \r ":     "x",
		"\u202e\u00e9":     "\u202e\u00e9",
	} {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

// An ignore lifts with time: a day after a deny, the group is heard again.
func TestAdmitAfterTheIgnoreLifts(t *testing.T) {
	b := pairedBook()
	m := Message{Chat: denied, Group: true, From: paired, Command: "/link"}
	if v, _ := b.Admit(m, t0.Add(IgnoreFor-time.Second)); v != Ignore {
		t.Errorf("just before: %v", v)
	}
	if v, _ := b.Admit(m, t0.Add(IgnoreFor)); v != LinkGroup {
		t.Errorf("after a day: %v", v)
	}
}

// Approving lets a waiting chat in, once; a private chat pairs the account
// that sent the code. Nothing else is ever approved by it.
func TestApproveChat(t *testing.T) {
	for _, c := range []struct {
		name     string
		book     Book
		chat     int64
		kind     string
		user     int64
		userName string
	}{
		{"a waiting private chat pairs its account", codeBook(), asker, KindDM, asker, "Sam Example"},
		{"a waiting group", pairedBook(), waiting, KindGroup, paired, "Robin Vale"},
		{"an approved group", pairedBook(), group, "", paired, "Robin Vale"},
		{"the private chat, approved", pairedBook(), paired, "", paired, "Robin Vale"},
		{"no such chat", pairedBook(), unknown, "", paired, "Robin Vale"},
		{"no such chat before pairing", codeBook(), stranger, "", 0, ""},
	} {
		b := c.book
		before := len(b.Chats)
		kind := b.ApproveChat(c.chat, t0.Add(time.Hour))
		if kind != c.kind || b.UserID != c.user || b.UserName != c.userName || len(b.Chats) != before {
			t.Errorf("%s: kind %q, user %d %q, %d chats", c.name, kind, b.UserID, b.UserName, len(b.Chats))
			continue
		}
		if c.kind != "" {
			l := b.Chat(c.chat)
			if !l.IsApproved() || !l.ApprovedAt.Equal(t0.Add(time.Hour)) {
				t.Errorf("%s: %+v", c.name, l)
			}
			if again := b.ApproveChat(c.chat, t0.Add(2*time.Hour)); again != "" || !b.Chat(c.chat).ApprovedAt.Equal(t0.Add(time.Hour)) {
				t.Errorf("%s: approved twice (%q)", c.name, again)
			}
		}
	}
	// A pending mark, or none at all, never reaches an agent.
	for _, a := range []string{"", Pending, "yes", "Approved"} {
		if (&Link{Approval: a}).IsApproved() {
			t.Errorf("approval %q let in", a)
		}
	}
	if (*Link)(nil).IsApproved() {
		t.Error("no chat let in")
	}
}

// Denying removes a waiting chat and ignores who asked for a day: the
// account for a private chat, only the group for a group, never the paired
// account. An approved chat can't be denied.
func TestDenyChat(t *testing.T) {
	b := codeBook()
	if !b.DenyChat(asker, t0) || b.Chat(asker) != nil || b.UserID != 0 {
		t.Fatalf("private chat: %+v", b)
	}
	if s := b.Senders.Find(UserKey(asker)); !s.Ignored(t0.Add(IgnoreFor-time.Second)) || s.Ignored(t0.Add(IgnoreFor)) || s.Open() || s.Name != "Sam Example" {
		t.Errorf("asker: %+v", s)
	}
	p := pairedBook()
	if !p.DenyChat(waiting, t0) || p.Chat(waiting) != nil {
		t.Fatalf("group: %+v", p.Chats)
	}
	if p.Senders.Find(ChatKey(waiting)) == nil || p.Senders.Find(UserKey(paired)) != nil {
		t.Errorf("senders: %+v", p.Senders)
	}
	for _, id := range []int64{group, paired, unknown} {
		if p.DenyChat(id, t0) {
			t.Errorf("denied %d", id)
		}
	}
	if p.Chat(group) == nil || p.Chat(paired) == nil || p.UserID != paired {
		t.Errorf("after: %+v", p)
	}
}

// Six failed tries within an hour open one alert: the account is ignored,
// and the waiting code is cancelled. A group counts too, and so does the
// bot-wide count, past 20 in an hour.
func TestFailedOpensTheAlert(t *testing.T) {
	b := codeBook()
	for i := range FailsToAlert - 1 {
		if a := b.Failed(stranger, "Sam Example", stranger, "", false, t0.Add(time.Duration(i)*time.Minute)); len(a) != 0 {
			t.Fatalf("try %d: %v", i+1, a)
		}
	}
	if b.PairCode == "" {
		t.Fatal("the code went before the alert")
	}
	a := b.Failed(stranger, "Sam Example", stranger, "", false, t0.Add(10*time.Minute))
	if len(a) != 1 || a[0] != UserKey(stranger) || b.PairCode != "" || !b.PairUntil.IsZero() {
		t.Fatalf("alerts %v, code %q", a, b.PairCode)
	}
	if v, fail := b.Admit(Message{Chat: stranger, From: stranger, Command: "/start", Arg: "8DHV9PBT"}, t0.Add(11*time.Minute)); v != Ignore || !fail {
		t.Errorf("after the alert: %v %v", v, fail)
	}
	if a := b.Failed(stranger, "", stranger, "", false, t0.Add(12*time.Minute)); len(a) != 0 {
		t.Errorf("a second alert: %v", a)
	}
	if n := len(b.Senders.Alerts()); n != 1 {
		t.Errorf("%d open alerts", n)
	}

	g := pairedBook()
	var opened []string
	for i := range 2 * FailsToAlert {
		from := stranger + int64(i) // a new account each time: only the group reaches six
		opened = append(opened, g.Failed(from, "", group, "night crew", true, t0.Add(time.Duration(i)*time.Second))...)
	}
	if strings.Join(opened, " ") != ChatKey(group) {
		t.Errorf("group alerts %v", opened)
	}
	for i := range 2 * BotWideFails {
		opened = append(opened, g.Failed(stranger+100+int64(i), "", stranger+100+int64(i), "", false, t0.Add(time.Minute+time.Duration(i)*time.Second))...)
	}
	if strings.Join(opened, " ") != ChatKey(group)+" "+BotWideSender {
		t.Errorf("alerts %v", opened)
	}
	if n := g.Senders.Ack("", t0.Add(time.Hour)); n != 2 || len(g.Senders.Alerts()) != 0 {
		t.Errorf("acked %d, open %d", n, len(g.Senders.Alerts()))
	}
}

// Pairing makes the private chat a link, approved, and brings the agent
// linked ahead of it; unpairing keeps the agent for whoever pairs next and
// drops a private chat that still waits.
func TestPairingAndUnpairing(t *testing.T) {
	b := codeBook()
	b.SetDM("m4x8z1", "night shift")
	if a, title := b.DMAgent(); a != "m4x8z1" || title != "night shift" {
		t.Fatalf("before pairing: %q %q", a, title)
	}
	b.ApproveChat(asker, t0)
	b.EnsureDM(t0)
	if d := b.Chat(asker); !d.IsApproved() || d.Agent != "m4x8z1" || b.Agent != "" || d.Title != "Sam Example" {
		t.Fatalf("paired: %+v, book agent %q", d, b.Agent)
	}
	b.AskDM(stranger, "Someone Else", t0) // a second account with a code (agentctl pair)
	b.Unpair()
	if b.UserID != 0 || b.Agent != "m4x8z1" || b.Chat(stranger) != nil || b.Chat(asker) == nil {
		t.Errorf("unpaired: %+v", b)
	}
}

func TestCodeMatches(t *testing.T) {
	for _, c := range []struct {
		typed string
		ok    bool
	}{{"8DHV9PBT", true}, {"8dhv-9pbt", true}, {" 8DHV 9PBT ", true}, {"8DHV9PB", false}, {"", false}, {"8DHV9PBT8", false}} {
		if got := CodeMatches(c.typed, "8DHV-9PBT"); got != c.ok {
			t.Errorf("%q: %v", c.typed, got)
		}
	}
}
