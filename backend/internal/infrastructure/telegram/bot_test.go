package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/botapi"
	chatrule "github.com/brushknight/agents-deck/backend/internal/domain/chat"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/memory"
)

// botHarness is the usual harness with the scripted Bot API in place of the
// HTTP one: a paired account (42) whose private chat goes to Sorting desk.
func botHarness(t *testing.T) (*harness, *memory.BotAPI) {
	h := newHarness(t, newFake(t), Config{ID: "default", UserID: 42, UserName: "Test User", Agent: "m4x8z1"})
	bot := memory.NewBotAPI(botapi.User{ID: 7, IsBot: true, FirstName: "Deck", Username: "deck_test_bot"})
	h.API = bot
	return h, bot
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func batchFiles(t *testing.T, inbox string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(inbox, "*", "*", "*", "batch.json"))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// The poller reads a message through the port, keeps it, moves the offset
// past it (Telegram then forgets it), and the batch goes to the agent.
func TestRunOnScriptedBot(t *testing.T) {
	h, bot := botHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := h.Run(ctx); err != nil {
			t.Errorf("Run: %v", err)
		}
	}()
	t.Cleanup(func() { cancel(); <-done })

	bot.Push(botapi.Update{ID: 31, Message: msg(5, 42, "Made-up note: the build on the left screen is red.")})
	eventually(t, "the update to be read", func() bool { return bot.Read() == 32 })
	h.CloseNow()

	got := h.prompts()
	if len(got) != 1 || got[0].agent != "m4x8z1" || !strings.Contains(got[0].text, "the build on the left screen is red") {
		t.Fatalf("delivered %+v", got)
	}
	h.mu.Lock()
	offset := h.saved.Offset
	h.mu.Unlock()
	if offset != 32 {
		t.Errorf("saved offset %d, want 32", offset)
	}
	sent := bot.Sent()
	if len(sent) == 0 || sent[len(sent)-1].Chat != 42 || !strings.Contains(sent[len(sent)-1].Text, "Sorting desk") {
		t.Errorf("the chat wasn't told where it went: %+v", sent)
	}
}

// A refused token stops the poller with ErrUnauthorized.
func TestRunStopsOnRefusedToken(t *testing.T) {
	h, bot := botHarness(t)
	bot.Fail("GetUpdates", botapi.ErrUnauthorized)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.Run(ctx); err != botapi.ErrUnauthorized {
		t.Fatalf("Run: %v, want ErrUnauthorized", err)
	}
	if st := h.Status(); st.Error == "" {
		t.Error("no error shown")
	}
}

// Files come through the port: one saved, one over the Bot API's limit
// listed as too big, and the prompt names both.
func TestFilesThroughScriptedBot(t *testing.T) {
	h, bot := botHarness(t)
	bot.File("doc-ok", memory.BotFile{Data: []byte("made-up notes\n"), Path: "documents/file_1.txt"})
	bot.File("doc-big", memory.BotFile{Size: botapi.MaxDownload + 1})
	ctx := context.Background()
	a := msg(1, 42, "two files")
	a.Document = &botapi.Document{FileID: "doc-ok", FileName: "notes.txt"}
	b := msg(2, 42, "")
	b.Document = &botapi.Document{FileID: "doc-big", FileName: "recording.mov"} // no size here: the bot refuses it
	must(t, h.handle(ctx, a))
	must(t, h.handle(ctx, b))
	h.CloseNow()

	got := h.prompts()
	if len(got) != 1 || !strings.Contains(got[0].text, "notes.txt") || !strings.Contains(got[0].text, "too big for the Bot API") {
		t.Fatalf("delivered %+v", got)
	}
	files := batchFiles(t, h.inbox)
	if len(files) != 1 {
		t.Fatalf("batches %v", files)
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(files[0]), "01-notes.txt"))
	if err != nil || string(data) != "made-up notes\n" {
		t.Fatalf("the file: %q, %v", data, err)
	}
	// The bot refused the big one with the port's ErrTooBig: listed as too
	// big, not as a download that failed.
	saved, err := loadBatches(h.inbox, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 0 {
		t.Fatalf("%d batches still waiting", len(saved))
	}
	var bt Batch
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	must(t, json.Unmarshal(raw, &bt))
	if len(bt.Files) != 2 || bt.Files[0].Status != "ok" || bt.Files[1].Status != "too big" || bt.Files[1].Error != "" {
		t.Fatalf("files %+v", bt.Files)
	}
}

// The service builds its bridges' Bot API with Bot when it is set: setup
// checks the token on it, and the bridge polls it.
func TestServiceOnScriptedBot(t *testing.T) {
	h := newService(t, newFake(t))
	bot := memory.NewBotAPI(botapi.User{ID: 8, IsBot: true, FirstName: "Scripted", Username: "scripted_deck_bot"})
	var mu sync.Mutex
	var tokens []string
	h.Bot = func(token string) botapi.BotAPI {
		mu.Lock()
		defer mu.Unlock()
		tokens = append(tokens, token)
		return bot
	}
	const token = "123:made-up-token" // the HTTP stand-in refuses it: only the scripted bot knows it
	code, out := h.do(t, "POST", `{"op":"setup","token":"`+token+`"}`)
	if code != 200 || !strings.Contains(out, `"bot":"@scripted_deck_bot"`) {
		t.Fatalf("setup: %d %s", code, out)
	}
	bot.Push(botapi.Update{ID: 51, Message: msg(1, 42, "hello")})
	eventually(t, "the bridge to poll the scripted bot", func() bool { return bot.Read() == 52 })
	mu.Lock()
	defer mu.Unlock()
	for _, tok := range tokens {
		if tok != token {
			t.Errorf("Bot got token %q", tok)
		}
	}
	if len(tokens) < 2 { // setup's check, then the bridge
		t.Errorf("Bot called %d times", len(tokens))
	}
}

// A batch is saved as sending before the deck gets it. If the service
// stops before it is marked delivered, the next start doesn't send it again:
// the chat is told it may not have arrived, once.
func TestHalfSentBatchNotSentTwice(t *testing.T) {
	h, bot := botHarness(t)
	var stopped []byte // batch.json as the service left it, stopping during the delivery
	deliver := h.Deliver
	h.Deliver = func(agent, text string) (chatrule.Delivery, error) {
		files := batchFiles(t, h.inbox)
		if len(files) != 1 {
			t.Fatalf("batches %v", files)
		}
		data, err := os.ReadFile(files[0])
		if err != nil {
			t.Fatal(err)
		}
		stopped = data
		return deliver(agent, text)
	}
	must(t, h.handle(context.Background(), msg(1, 42, "Made-up ask: rename the export button.")))
	h.CloseNow()
	if len(h.prompts()) != 1 || !strings.Contains(string(stopped), `"state": "sending"`) {
		t.Fatalf("delivered %d; on disk while delivering:\n%s", len(h.prompts()), stopped)
	}
	files := batchFiles(t, h.inbox)
	must(t, os.WriteFile(files[0], stopped, 0o600)) // as if the service stopped right after the deck took it

	relinked := h.Config() // the chat goes to another agent now: the notice names the one it was going to
	relinked.Agent, relinked.AgentTitle = "k3f9a2", "Other desk"
	again := h.bridge(t, relinked)
	again.API = bot
	before := len(bot.Sent())
	if n := again.process(); n != 0 {
		t.Fatalf("process sent %d", n)
	}
	if got := h.prompts(); len(got) != 1 {
		t.Fatalf("sent twice: %+v", got)
	}
	sent := bot.Sent()[before:]
	if len(sent) != 1 || sent[0].Chat != 42 || sent[0].Edit ||
		sent[0].Text != "The deck stopped while sending your message to Sorting desk, so it may not have arrived. If it didn't, send it again." {
		t.Fatalf("the chat was told %+v", sent)
	}
	var settled Batch
	data, err := os.ReadFile(files[0])
	must(t, err)
	must(t, json.Unmarshal(data, &settled))
	if settled.State != stateDelivered || !settled.Unsure || settled.Agent != "m4x8z1" || settled.Delivered.IsZero() || settled.Reply != sent[0].Msg {
		t.Fatalf("settled as %s", data)
	}
	if d := lastDelivery(h.inbox, 42); d == nil || !d.Unsure || d.Agent != "m4x8z1" {
		t.Fatalf("last delivery %+v", d)
	}
	// Settled on disk: a third start has nothing to send or say.
	third := h.bridge(t, h.Config())
	third.API = bot
	if n := third.process(); n != 0 || len(bot.Sent()) != before+1 || len(h.prompts()) != 1 {
		t.Fatalf("third start: process %d, sent %+v", n, bot.Sent()[before:])
	}
}

// A batch that can't be saved as sending isn't sent: it waits for the retry.
func TestUnsavedBatchNotSent(t *testing.T) {
	h, _ := botHarness(t)
	must(t, h.handle(context.Background(), msg(1, 42, "Made-up ask: check the logs.")))
	h.mu.Lock()
	q := h.q(42)
	bt := q.open
	q.open = nil
	bt.State = stateReady
	q.queue = append(q.queue, bt)
	h.mu.Unlock()
	must(t, os.RemoveAll(bt.dir))
	must(t, os.WriteFile(bt.dir, nil, 0o600)) // a file where its folder was: nothing can be saved there
	t.Cleanup(func() {                        // the retry a minute later
		h.mu.Lock()
		if q.retry != nil {
			q.retry.Stop()
		}
		h.mu.Unlock()
	})
	if n := h.process(); n != 0 || len(h.prompts()) != 0 {
		t.Fatalf("sent %d: %+v", n, h.prompts())
	}
	if !strings.Contains(bt.Error, "saving it before sending") || bt.State != stateReady || bt.Agent != "" {
		t.Fatalf("batch %s for %q: %q", bt.State, bt.Agent, bt.Error)
	}
}

// halfSent leaves one batch on disk as the service would after a stop
// between the deck taking it and saving it as delivered: sending, with
// "got your message" already in the chat.
func halfSent(t *testing.T, h *harness) string {
	t.Helper()
	must(t, h.handle(context.Background(), msg(1, 42, "Made-up ask: rename the export button.")))
	h.CloseNow()
	files := batchFiles(t, h.inbox)
	if len(files) != 1 || len(h.prompts()) != 1 {
		t.Fatalf("batches %v, delivered %d", files, len(h.prompts()))
	}
	data, err := os.ReadFile(files[0])
	must(t, err)
	if !strings.Contains(string(data), `"state": "delivered"`) {
		t.Fatalf("batch %s", data)
	}
	must(t, os.WriteFile(files[0], []byte(strings.Replace(string(data), `"state": "delivered"`, `"state": "sending"`, 1)), 0o600))
	return files[0]
}

// When Telegram refuses the "may not have arrived" notice, the batch isn't
// settled: it stays sending, and the notice goes out on the next try.
func TestUnsureNoticeRetried(t *testing.T) {
	h, bot := botHarness(t)
	file := halfSent(t, h)
	again := h.bridge(t, h.Config())
	again.API = bot
	t.Cleanup(func() { // the retry a minute later
		again.mu.Lock()
		if q := again.q(42); q.retry != nil {
			q.retry.Stop()
		}
		again.mu.Unlock()
	})
	before := len(bot.Sent())
	bot.Fail("SendMessage", errors.New("made-up 500 from Telegram"))
	if n := again.process(); n != 0 || len(bot.Sent()) != before {
		t.Fatalf("process %d, sent %+v", n, bot.Sent()[before:])
	}
	data, err := os.ReadFile(file)
	must(t, err)
	again.mu.Lock()
	retry := again.q(42).retry != nil
	again.mu.Unlock()
	if !strings.Contains(string(data), `"state": "sending"`) || !retry {
		t.Fatalf("after a refused notice (retry set: %v):\n%s", retry, data)
	}
	failed := 0
	for _, c := range again.Status().ChatStatus {
		if c.ChatID == 42 {
			failed = c.Failed
		}
	}
	if failed != 1 { // a blocked bot shows as failed, not just waiting
		t.Fatalf("status: %d failed", failed)
	}
	if n := again.process(); n != 0 || len(h.prompts()) != 1 {
		t.Fatalf("process %d, delivered %d", n, len(h.prompts()))
	}
	sent := bot.Sent()[before:]
	if len(sent) != 1 || sent[0].Edit || sent[0].Text != txtUnsure("Sorting desk", what{messages: 1}) {
		t.Fatalf("the chat was told %+v", sent)
	}
	data, err = os.ReadFile(file)
	must(t, err)
	if !strings.Contains(string(data), `"state": "delivered"`) || !strings.Contains(string(data), `"unsure": true`) {
		t.Fatalf("not settled:\n%s", data)
	}
}

// One batch.json that can't be read is set aside, and the rest of the inbox
// still loads, so the bridge keeps going. Its chat is told the message is
// gone, if it is an approved chat. A status read with the bridge off leaves
// the file where it is.
func TestBadBatchSetAside(t *testing.T) {
	h, bot := botHarness(t)
	must(t, h.handle(context.Background(), msg(1, 42, "Made-up ask: tidy the readme.")))
	var bads []string
	for _, chat := range []string{"42", "77"} { // the paired chat, and one the bridge doesn't know
		bad := filepath.Join(h.inbox, chat, "2026-12-01", "20261201-090000-3", "batch.json")
		must(t, os.MkdirAll(filepath.Dir(bad), 0o700))
		must(t, os.WriteFile(bad, []byte(`{"id": "20261201-090000-3", "sta`), 0o600))
		bads = append(bads, bad)
	}
	if all, err := loadBatches(h.inbox, nil); err != nil || len(all) != 1 {
		t.Fatalf("status read: %d batches, %v", len(all), err)
	}
	for _, bad := range bads {
		if _, err := os.Stat(bad); err != nil {
			t.Fatalf("a status read moved %s: %v", bad, err)
		}
	}
	again := h.bridge(t, h.Config()) // Load fails the test on an error
	again.API = bot
	again.mu.Lock()
	open := again.q(42).open
	again.mu.Unlock()
	if open == nil || len(open.Messages) != 1 {
		t.Fatalf("the good batch didn't load: %+v", open)
	}
	for _, bad := range bads {
		if _, err := os.Stat(bad); err == nil {
			t.Fatalf("%s is still in place", bad)
		}
		if aside, _ := filepath.Glob(bad + ".bad-*"); len(aside) != 1 {
			t.Fatalf("set aside as %v", aside)
		}
	}
	before := len(bot.Sent())
	again.tellLost(context.Background())
	again.tellLost(context.Background()) // once
	sent := bot.Sent()[before:]
	if len(sent) != 1 || sent[0].Chat != 42 ||
		sent[0].Text != "The deck couldn't read back a message you sent earlier, so it didn't reach the agent. If it matters, send it again." {
		t.Fatalf("the chats were told %+v", sent)
	}
}

// The status reads a queued batch while deliveries change it, under -race.
func TestStatusWhileDelivering(t *testing.T) {
	old := retryDeliver
	retryDeliver = 5 * time.Millisecond
	defer func() { retryDeliver = old }()
	h, _ := botHarness(t)
	var n atomic.Int64
	deliver := h.Deliver
	h.Deliver = func(agent, text string) (chatrule.Delivery, error) {
		if n.Add(1)%3 == 0 {
			return chatrule.Delivery{}, chatrule.ErrQueueFull
		}
		return deliver(agent, text)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_ = h.Status()
				_ = h.statusText(42)
				_ = h.waitingMessages(42)
				_ = h.Recent(3)
			}
		}()
	}
	wg.Add(1)
	go func() { // a retry or a drop now and then, as the timer and the app do
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(7 * time.Millisecond):
			}
			if i%5 == 0 {
				_, _ = h.DropChat(42)
			} else {
				h.process()
			}
		}
	}()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := int64(1); i <= 60; i++ {
			must(t, h.handle(context.Background(), msg(i, 42, "Made-up ask: step.")))
			h.CloseNow()
		}
	}()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		t.Fatal("stuck: the work lock, the bridge lock and a reader")
	}
	close(stop)
	wg.Wait()
	h.Stop()
}

// ctxBot is the scripted bot, but like Telegram's HTTP client it can't send
// with a context that has ended.
type ctxBot struct{ *memory.BotAPI }

func (c ctxBot) SendMessage(ctx context.Context, chat int64, text string) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return c.BotAPI.SendMessage(ctx, chat, text)
}

func (c ctxBot) EditMessageText(ctx context.Context, chat, msg int64, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.BotAPI.EditMessageText(ctx, chat, msg, text)
}

// A clean stop during a delivery lets it finish, and the chat still gets
// its answer: the answers outlive the stop by a few seconds.
func TestStopStillAnswers(t *testing.T) {
	h, bot := botHarness(t)
	h.API = ctxBot{bot}
	ctx, cancel := context.WithCancel(context.Background())
	h.mu.Lock()
	h.ctx = ctx
	h.mu.Unlock()
	started, release := make(chan struct{}), make(chan struct{})
	deliver := h.Deliver
	h.Deliver = func(agent, text string) (chatrule.Delivery, error) {
		close(started)
		<-release
		return deliver(agent, text)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = h.handle(context.Background(), msg(1, 42, "Made-up ask: bump the version."))
		h.CloseNow()
	}()
	<-started
	cancel() // the service stops while the deck takes the prompt
	close(release)
	<-done
	sent := bot.Sent()
	if len(h.prompts()) != 1 || len(sent) != 1 || sent[0].Text != txtQueued("Sorting desk", what{messages: 1}, 2) {
		t.Fatalf("delivered %d; the chat got %+v", len(h.prompts()), sent)
	}
}

func TestOutlasting(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	ctx, done := outlasting(parent)
	defer done()
	cancel()
	time.Sleep(20 * time.Millisecond)
	if ctx.Err() != nil {
		t.Fatal("ended with its parent")
	}
	done()
	if ctx.Err() == nil {
		t.Fatal("still going after done")
	}
}

// stateBot is the scripted bot, but each message it sends also notes what
// batch.json held at that moment.
type stateBot struct {
	*memory.BotAPI
	t     *testing.T
	inbox string
	seen  *[]string
}

func (c stateBot) SendMessage(ctx context.Context, chat int64, text string) (int64, error) {
	for _, f := range batchFiles(c.t, c.inbox) {
		var bt Batch
		data, err := os.ReadFile(f)
		if err == nil && json.Unmarshal(data, &bt) == nil {
			*c.seen = append(*c.seen, bt.State)
		}
	}
	return c.BotAPI.SendMessage(ctx, chat, text)
}

// A batch is saved as delivered before the chat gets "got your message":
// a stop between the two leaves it delivered, so it is neither sent again
// nor followed by "may not have arrived".
func TestDeliveredSavedBeforeAnswer(t *testing.T) {
	h, bot := botHarness(t)
	var seen []string
	h.API = stateBot{BotAPI: bot, t: t, inbox: h.inbox, seen: &seen}
	must(t, h.handle(context.Background(), msg(1, 42, "Made-up ask: sort the imports.")))
	h.CloseNow()
	sent := bot.Sent()
	if len(h.prompts()) != 1 || len(sent) != 1 || sent[0].Text != txtQueued("Sorting desk", what{messages: 1}, 2) {
		t.Fatalf("delivered %d; the chat got %+v", len(h.prompts()), sent)
	}
	if len(seen) != 1 || seen[0] != stateDelivered {
		t.Fatalf("batch.json when the answer went out: %v", seen)
	}
}
