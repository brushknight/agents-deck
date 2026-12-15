package memory

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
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

// The fake keeps the Bot API's limits: a call after its context ended
// fails, one getUpdates answers at most 100, a message is 1 to 4096
// characters, and a file is too big by its size, its bytes or no path.
func TestBotAPILimits(t *testing.T) {
	f := NewBotAPI(botapi.User{ID: 7})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.GetMe(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("GetMe: %v", err)
	}
	if _, err := f.SendMessage(ctx, 42, "a"); !errors.Is(err, context.Canceled) || len(f.Sent()) != 0 {
		t.Errorf("SendMessage: %v, sent %v", err, f.Sent())
	}
	if err := f.Typing(ctx, 42); !errors.Is(err, context.Canceled) || len(f.Typed()) != 0 {
		t.Errorf("Typing: %v", err)
	}
	if _, err := f.ChatMember(ctx, -100, 7); !errors.Is(err, context.Canceled) {
		t.Errorf("ChatMember: %v", err)
	}
	if _, err := f.MemberCount(ctx, -100); !errors.Is(err, context.Canceled) {
		t.Errorf("MemberCount: %v", err)
	}
	if err := f.LeaveChat(ctx, -100); !errors.Is(err, context.Canceled) || len(f.Left()) != 0 {
		t.Errorf("LeaveChat: %v", err)
	}
	if err := f.EditMessageText(ctx, 42, 1, "b"); !errors.Is(err, context.Canceled) {
		t.Errorf("EditMessageText: %v", err)
	}
	if _, err := f.Download(ctx, "x", t.TempDir()+"/x"); !errors.Is(err, context.Canceled) {
		t.Errorf("Download: %v", err)
	}
	if _, err := f.GetUpdates(ctx, 0, time.Second); !errors.Is(err, context.Canceled) {
		t.Errorf("GetUpdates: %v", err)
	}

	live := context.Background()
	for range 150 {
		f.Push(botapi.Update{})
	}
	if ups, _ := f.GetUpdates(live, 0, time.Second); len(ups) != MaxUpdates || ups[0].ID != 1 {
		t.Errorf("first read: %d", len(ups))
	}
	if ups, _ := f.GetUpdates(live, 101, time.Second); len(ups) != 50 || ups[0].ID != 101 {
		t.Errorf("second read: %d", len(ups))
	}
	long := strings.Repeat("ж", MaxText) // characters, not bytes
	if _, err := f.SendMessage(live, 42, long); err != nil {
		t.Errorf("4096 characters: %v", err)
	}
	if _, err := f.SendMessage(live, 42, long+"!"); err == nil || !strings.Contains(err.Error(), "message is too long") {
		t.Errorf("4097 characters: %v", err)
	}
	if _, err := f.SendMessage(live, 42, " \n"); err == nil || !strings.Contains(err.Error(), "message text is empty") {
		t.Errorf("empty: %v", err)
	}
	if err := f.EditMessageText(live, 42, 1, long+"!"); err == nil {
		t.Error("a long edit went")
	}
	dir := t.TempDir()
	f.File("liar", BotFile{Data: make([]byte, botapi.MaxDownload+1), Size: 10, Path: "documents/a.bin"})
	f.File("lost", BotFile{Data: []byte("x"), Size: 1})
	f.File("ok", BotFile{Data: []byte("made-up"), Size: 7, Path: "documents/b.txt"})
	for _, id := range []string{"liar", "lost"} {
		if _, err := f.Download(live, id, dir+"/"+id); !errors.Is(err, botapi.ErrTooBig) {
			t.Errorf("%s: %v", id, err)
		}
	}
	if err := os.WriteFile(dir+"/ok", []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	if p, err := f.Download(live, "ok", dir+"/ok"); err != nil || p != "documents/b.txt" {
		t.Errorf("ok: %q %v", p, err)
	}
	if b, _ := os.ReadFile(dir + "/ok"); string(b) != "made-up" {
		t.Errorf("ok holds %q", b)
	}
}

// GetMe, ChatMember and MemberCount fail as scripted, then work again; a
// method the port doesn't have can't be scripted.
func TestBotAPIScriptedErrors(t *testing.T) {
	f := NewBotAPI(botapi.User{ID: 7, Username: "made_up_bot"})
	ctx := context.Background()
	boom := errors.New("telegram getChatMember: 400 Bad Request: chat not found")
	f.Fail("GetMe", botapi.ErrUnauthorized)
	f.Fail("ChatMember", boom)
	f.Fail("MemberCount", boom)
	if _, err := f.GetMe(ctx); err != botapi.ErrUnauthorized {
		t.Errorf("GetMe: %v", err)
	}
	if me, err := f.GetMe(ctx); err != nil || me.Username != "made_up_bot" {
		t.Errorf("GetMe again: %+v %v", me, err)
	}
	if s, err := f.ChatMember(ctx, -100, 7); err != boom || s != "" {
		t.Errorf("ChatMember: %q %v", s, err)
	}
	if s, err := f.ChatMember(ctx, -100, 7); err != nil || s != "member" {
		t.Errorf("ChatMember again: %q %v", s, err)
	}
	if n, err := f.MemberCount(ctx, -100); err != boom || n != 0 {
		t.Errorf("MemberCount: %d %v", n, err)
	}
	if n, err := f.MemberCount(ctx, -100); err != nil || n != 2 {
		t.Errorf("MemberCount again: %d %v", n, err)
	}
	defer func() {
		if recover() == nil {
			t.Error("Fail took a method the port doesn't have")
		}
	}()
	f.Fail("SendMesage", boom)
}

// A download goes to a new file, as the real one does: what a try that
// failed halfway left there goes first, so the file is the file's bytes
// alone, 0600, and a link left in its place is replaced, never followed.
func TestBotAPIDownloadReplacesAHalfWrittenFile(t *testing.T) {
	f := NewBotAPI(botapi.User{ID: 7, IsBot: true, FirstName: "Deck"})
	f.File("doc", BotFile{Data: []byte("whole"), Size: 5, Path: "documents/a.txt"})
	dir := t.TempDir()
	dst, other := filepath.Join(dir, "a.txt"), filepath.Join(dir, "other")
	if err := os.WriteFile(other, []byte("not mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, dst); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Download(context.Background(), "doc", dst); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(other); string(b) != "not mine" {
		t.Errorf("the link was followed: %q", b)
	}
	info, err := os.Lstat(dst)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Fatalf("dst %v %v", info.Mode(), err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "whole" {
		t.Errorf("dst %q", b)
	}
}
