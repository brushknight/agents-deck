package telegram

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// batchOf is a batch of n text messages plus files of the given kinds, each
// file in a message of its own with no caption.
func batchOf(n int, files ...string) *Batch {
	bt := &Batch{}
	for range n {
		bt.Messages = append(bt.Messages, Message{Text: "made-up text"})
	}
	for _, k := range files {
		bt.Messages = append(bt.Messages, Message{})
		bt.Files = append(bt.Files, FileResult{Msg: len(bt.Messages) - 1, Kind: k, Status: "ok"})
	}
	return bt
}

func TestWhatWords(t *testing.T) {
	captioned := &Batch{Messages: []Message{{Caption: "made-up caption"}}, Files: []FileResult{{Kind: "image", Status: "ok"}}}
	for _, c := range []struct {
		bt   *Batch
		want string
		one  bool
	}{
		{batchOf(1), "your message", true},
		{batchOf(2), "your 2 messages", false},
		{captioned, "your message and a photo", false},
		{batchOf(0, "image"), "your photo", true},
		{batchOf(2, "image"), "your 2 messages and a photo", false},
		{batchOf(0, "file", "file", "file"), "your 3 files", false},
		{batchOf(1, "image", "image", "file"), "your message, 2 photos and a file", false},
		{batchOf(3, "voice", "audio"), "your 3 messages, a voice note and an audio file", false},
		{batchOf(0, "video", "animation", "sticker"), "your video, a GIF and a sticker", false},
		{batchOf(0, "image", "image"), "your 2 photos", false},
		{batchOf(0, "something new"), "your file", true},
		{&Batch{}, "your message", true},
	} {
		w := batchWhat(c.bt)
		if got := w.String(); got != c.want || w.one() != c.one {
			t.Errorf("%q (one %v), want %q (one %v)", got, w.one(), c.want, c.one)
		}
	}
	// A file that didn't come through isn't counted; it's named after the line.
	bt := batchOf(1)
	bt.Files = []FileResult{{Msg: 0, Kind: "video", Name: "clip.mov", Status: "too big", Size: 31 << 20}}
	if got := txtGot("Night shift", batchWhat(bt)) + txtProblems(bt); got != "Night shift got your message. clip.mov (31 MB) is too big for a bot to fetch: open it in Telegram." {
		t.Errorf("%q", got)
	}
}

func TestReplyWords(t *testing.T) {
	one, two, more := batchWhat(batchOf(1)), batchWhat(batchOf(2)), batchWhat(batchOf(2, "image"))
	photo := batchWhat(batchOf(0, "image"))
	gone := errors.New("made-up deck error")
	for got, want := range map[string]string{
		txtGot("Night shift", one):                                              "Night shift got your message.",
		txtGot("Night shift", more):                                             "Night shift got your 2 messages and a photo.",
		txtGot(someAgent, one):                                                  "Your agent got your message.",
		txtDelivered("Night shift", one):                                        "Delivered to Night shift · 1 message",
		txtDelivered("Night shift", more):                                       "Delivered to Night shift · 2 messages and 1 photo",
		txtDelivered("Night shift", photo):                                      "Delivered to Night shift · 1 photo",
		txtQueued("Night shift", one, 1):                                        "Night shift is busy. Your message is next in line.",
		txtQueued("Night shift", two, 1):                                        "Night shift is busy. Your 2 messages are next in line.",
		txtQueued("Night shift", one, 2):                                        "Night shift is busy. Your message is 2nd in line.",
		txtQueued("Night shift", more, 3):                                       "Night shift is busy. Your 2 messages and a photo are 3rd in line.",
		txtQueued("Night shift", one, 11):                                       "Night shift is busy. Your message is 11th in line.",
		txtHeldNotLinked(one):                                                   "This chat isn't linked any more, so your message is waiting. To send it, link this chat to an agent in agents deck.",
		txtHeldNoAgent(more):                                                    "No agent gets this chat yet, so your 2 messages and a photo are waiting. To send them, link this chat to an agent in agents deck.",
		txtHeldEnded("Night shift", two):                                        "Night shift has ended, so your 2 messages are waiting. To send them, link this chat to an agent in agents deck.",
		txtHeldGone(someAgent, one):                                             "Your agent is no longer on the deck, so your message is waiting. To send it, link this chat to an agent in agents deck.",
		txtFailed("Night shift", one, ErrAgentStopped):                          "Night shift has ended, so your message is waiting. To send it, link this chat to an agent in agents deck.",
		txtFailed("Night shift", one, ErrAgentGone):                             "Night shift is no longer on the deck, so your message is waiting. To send it, link this chat to an agent in agents deck.",
		txtFailed("Night shift", one, ErrNoTyping):                              "The deck can't type into Night shift, so your message is waiting. To send it, link this chat to another agent in agents deck.",
		txtFailed("Night shift", two, ErrQueueFull):                             "The queue for Night shift is full. Your 2 messages are kept and go when there's room.",
		txtFailed("Night shift", one, gone):                                     "Couldn't deliver to Night shift just now. Your message is kept: I'll try again in a minute.",
		txtApproved("Night shift"):                                              "Approved. Send or forward messages here: they go to Night shift.",
		txtApproved(""):                                                         "Approved. Send or forward messages here: they go to no agent yet (link one in agents deck).",
		txtApprovedNotAdmin:                                                     "Approved. I'm not an admin of this group, so I only see commands here. Make me an admin: group settings, Administrators, Add Admin, then pick me. Then link it to an agent in agents deck.",
		txtGroupHelp("Night shift"):                                             "Messages here go to Night shift. /status shows where things stand.",
		txtLinked("Night shift"):                                                "Linked. Messages here go to Night shift.",
		txtStatus("Night shift", AgentInfo{Status: "running", Queued: 2}, true): "Night shift is working, 2 waiting.",
		txtStatus("Night shift", AgentInfo{Status: "idle"}, true):               "Night shift is free.",
		txtStatus("Night shift", AgentInfo{Status: "waiting"}, true):            "Night shift is waiting on a question.",
		txtStatus("Night shift", AgentInfo{Ended: true}, true):                  "Night shift has ended. Link this chat to another agent in agents deck.",
		txtStatus("Night shift", AgentInfo{}, false):                            "Night shift is no longer on the deck. Link this chat to another agent in agents deck.",
		txtHeldCount(1):                                                         "A message waits here.",
		txtHeldCount(3):                                                         "3 messages wait here.",
		txtArriving(1):                                                          "A message is arriving.",
		txtArriving(2):                                                          "2 messages are arriving.",
		place(1):                                                                "next",
		place(22):                                                               "22nd",
		plural(2, "batch"):                                                      "2 batches",
	} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

// No answer names an agent by its id: its title, the title it had when
// linked, or "your agent".
func TestRepliesNeverShowAgentIDs(t *testing.T) {
	f := newFake(t)
	h := newHarness(t, f, Config{ID: "default", UserID: 42, Agent: "m4x8z1"})
	ctx := context.Background()
	must(t, h.handle(ctx, msg(1, 42, "/help")))
	must(t, h.handle(ctx, msg(2, 42, "made-up note")))
	h.CloseNow()
	must(t, h.handle(ctx, msg(3, 42, "/status")))
	h.mu.Lock()
	delete(h.agents, "m4x8z1") // gone from the deck, title unknown
	h.mu.Unlock()
	must(t, h.handle(ctx, msg(4, 42, "made-up note")))
	h.CloseNow()
	must(t, h.handle(ctx, msg(5, 42, "/status")))
	r := f.shown()
	for _, s := range r {
		if strings.Contains(s, "m4x8z1") {
			t.Errorf("an id in %q", s)
		}
	}
	if len(r) != 5 || r[3] != "Your agent is no longer on the deck, so your message is waiting. To send it, link this chat to an agent in agents deck." {
		t.Errorf("chat %q", r)
	}
}

// A queued batch's one answer is edited as it goes: its place in line, then
// "got" when its turn starts; while the agent works the chat shows typing….
func TestAnswerFollowsTheQueue(t *testing.T) {
	oldEvery, oldGrace := followEvery, followGrace
	followEvery, followGrace = 5*time.Millisecond, 50*time.Millisecond
	defer func() { followEvery, followGrace = oldEvery, oldGrace }()
	f := newFake(t)
	h := newHarness(t, f, Config{ID: "default", UserID: 42, Agent: "m4x8z1"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.Bridge.mu.Lock()
	h.Bridge.ctx = ctx
	h.Bridge.mu.Unlock()

	var mu sync.Mutex
	pos := 2 // in the deck's queue; 0: taken
	h.Deliver = func(agent, text string) (Result, error) {
		return Result{Queued: true, Position: 2, ID: "made-up-q1"}, nil
	}
	h.InQueue = func(agent, id string) (int, bool) {
		mu.Lock()
		defer mu.Unlock()
		return pos, pos > 0 && id == "made-up-q1"
	}
	setPos := func(p int) { mu.Lock(); pos = p; mu.Unlock() }

	must(t, h.handle(ctx, msg(1, 42, "made-up note")))
	h.CloseNow()
	if r := f.shown(); len(r) != 1 || r[0] != "Sorting desk is busy. Your message is 2nd in line." {
		t.Fatalf("queued %q", r)
	}
	setPos(1)
	waitFor(t, func() bool { return f.shown()[0] == "Sorting desk is busy. Your message is next in line." })
	setPos(0) // its turn: the agent works on it
	waitFor(t, func() bool { return f.shown()[0] == "Sorting desk got your message." })
	waitFor(t, func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.typing >= 2 })
	h.mu.Lock()
	h.agents["m4x8z1"] = AgentInfo{Title: "Sorting desk", Status: "idle"} // the turn ended
	h.mu.Unlock()
	time.Sleep(30 * time.Millisecond)
	f.mu.Lock()
	n := f.typing
	f.mu.Unlock()
	time.Sleep(30 * time.Millisecond)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.typing != n || len(f.sent) != 1 {
		t.Errorf("typing went on (%d, then %d) or a second note came: %q", n, f.typing, f.sent)
	}
}
