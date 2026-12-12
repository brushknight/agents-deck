package telegram

import (
	"context"
	"os"
	"path/filepath"
	"strings"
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
	if err := h.Run(context.Background()); err != ErrUnauthorized {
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
	b.Document = &Document{FileID: "doc-big", FileName: "recording.mov", FileSize: botapi.MaxDownload + 1}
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
}
