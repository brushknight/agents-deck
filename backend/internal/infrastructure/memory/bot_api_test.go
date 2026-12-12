package memory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/botapi"
)

// Asking from an offset drops the updates before it, as Telegram does; an
// empty read waits for a push.
func TestBotAPIUpdates(t *testing.T) {
	f := NewBotAPI(botapi.User{ID: 7, IsBot: true})
	ctx := context.Background()
	f.Push(botapi.Update{Message: &botapi.Message{ID: 1}}, botapi.Update{Message: &botapi.Message{ID: 2}})
	ups, err := f.GetUpdates(ctx, 0, time.Second)
	if err != nil || len(ups) != 2 || ups[0].ID != 1 || ups[1].ID != 2 {
		t.Fatalf("%+v %v", ups, err)
	}
	if ups, _ := f.GetUpdates(ctx, 2, time.Second); len(ups) != 1 || ups[0].ID != 2 || f.Read() != 2 {
		t.Fatalf("from 2: %+v, read %d", ups, f.Read())
	}
	go func() { time.Sleep(20 * time.Millisecond); f.Push(botapi.Update{}) }()
	if ups, _ := f.GetUpdates(ctx, 3, 5*time.Second); len(ups) != 1 || ups[0].ID != 3 {
		t.Fatalf("after a push: %+v", ups)
	}
	if ups, err := f.GetUpdates(ctx, 4, 10*time.Millisecond); len(ups) != 0 || err != nil {
		t.Fatalf("timeout: %+v %v", ups, err)
	}
}

func TestBotAPIScript(t *testing.T) {
	f := NewBotAPI(botapi.User{ID: 7})
	ctx := context.Background()
	boom := errors.New("made-up network error")
	f.Fail("SendMessage", boom)
	if _, err := f.SendMessage(ctx, 42, "a"); err != boom {
		t.Fatalf("first send: %v", err)
	}
	id, err := f.SendMessage(ctx, 42, "b")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.EditMessageText(ctx, 42, id, "c"); err != nil {
		t.Fatal(err)
	}
	if s := f.Sent(); len(s) != 2 || s[0].Text != "b" || !s[1].Edit || s[1].Msg != id {
		t.Fatalf("sent %+v", s)
	}
	f.File("big", BotFile{Size: botapi.MaxDownload + 1})
	if _, err := f.Download(ctx, "big", t.TempDir()+"/x"); !errors.Is(err, botapi.ErrTooBig) {
		t.Fatalf("big file: %v", err)
	}
	f.Member(-100, 7, "administrator")
	if s, _ := f.ChatMember(ctx, -100, 7); s != "administrator" {
		t.Fatalf("member %q", s)
	}
}
