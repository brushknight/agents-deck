package telegram

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/botapi"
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
	if err := h.Run(ctx); err != ErrUnauthorized {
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
	a.Document = &Document{FileID: "doc-ok", FileName: "notes.txt"}
	b := msg(2, 42, "")
	b.Document = &Document{FileID: "doc-big", FileName: "recording.mov"} // no size here: the bot refuses it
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
	saved, err := loadBatches(h.inbox)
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
