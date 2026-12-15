// Package memory holds in-memory adapters for the application's ports: for
// tests and the demo deck, nothing leaves the process.
package memory

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/botapi"
)

// BotAPI is a scripted Bot API. A test pushes updates and files, can make a
// method fail, and reads back what the bot sent. It keeps the Bot API's
// rules the bridge meets: asking with an offset drops every update before
// it, one getUpdates answers at most 100, a message is 1 to 4096 characters,
// a file over MaxDownload (by what Telegram says or by what comes) is too
// big, and a call whose context has ended fails with the context's error.
// Safe for concurrent use.
type BotAPI struct {
	Me botapi.User // what GetMe answers

	mu      sync.Mutex
	updates []botapi.Update
	nextUp  int64
	asked   int64 // the highest offset GetUpdates was called with
	wake    chan struct{}
	nextMsg int64
	sent    []Sent
	typing  []int64
	files   map[string]BotFile
	members map[[2]int64]string
	counts  map[int64]int
	left    []int64
	fail    map[string][]error
}

var _ botapi.BotAPI = (*BotAPI)(nil)

// The Bot API's limits the fake keeps.
const (
	MaxUpdates = 100  // updates one getUpdates answers
	MaxText    = 4096 // characters in one message
)

// methods is every method Fail can script.
var methods = []string{"GetMe", "GetUpdates", "SendMessage", "EditMessageText", "Typing", "ChatMember", "MemberCount", "LeaveChat", "Download"}

// Sent is one message the bot sent or edited.
type Sent struct {
	Chat int64
	Msg  int64 // the message's id: new for a send, the one edited for an edit
	Text string
	Edit bool
}

// BotFile is a file the bot can download.
type BotFile struct {
	Data []byte
	Path string // its path on Telegram's side ("photos/file_1.jpg")
	Size int64  // the size Telegram says it has; over MaxDownload refuses it
}

// NewBotAPI is a scripted Bot API for the bot me.
func NewBotAPI(me botapi.User) *BotAPI {
	return &BotAPI{Me: me, wake: make(chan struct{}), nextUp: 1, nextMsg: 1000,
		files: map[string]BotFile{}, members: map[[2]int64]string{}, counts: map[int64]int{}, fail: map[string][]error{}}
}

// Push queues updates for GetUpdates. An update with no ID gets the next one.
func (f *BotAPI) Push(ups ...botapi.Update) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, u := range ups {
		if u.ID == 0 {
			u.ID = f.nextUp
		}
		f.nextUp = max(f.nextUp, u.ID+1)
		f.updates = append(f.updates, u)
	}
	close(f.wake)
	f.wake = make(chan struct{})
}

// Fail makes the next calls of method ("SendMessage", "GetUpdates", …)
// return errs, one each, before it works again. A method the port doesn't
// have is a mistake in the test: it panics.
func (f *BotAPI) Fail(method string, errs ...error) {
	if !slices.Contains(methods, method) {
		panic("memory.BotAPI: no method " + method + " to fail")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail[method] = append(f.fail[method], errs...)
}

// File makes a file downloadable under id.
func (f *BotAPI) File(id string, file BotFile) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[id] = file
}

// Member sets an account's status in a chat, for ChatMember.
func (f *BotAPI) Member(chat, user int64, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.members[[2]int64{chat, user}] = status
}

// Count sets how many accounts a chat has, for MemberCount.
func (f *BotAPI) Count(chat int64, n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.counts[chat] = n
}

// Sent is every message the bot sent or edited, in order.
func (f *BotAPI) Sent() []Sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Sent(nil), f.sent...)
}

// Typed is every chat the bot showed typing… in, in order.
func (f *BotAPI) Typed() []int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int64(nil), f.typing...)
}

func (f *BotAPI) Typing(ctx context.Context, chat int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.failing(ctx, "Typing"); err != nil {
		return err
	}
	f.typing = append(f.typing, chat)
	return nil
}

// Left is every chat the bot left, in order.
func (f *BotAPI) Left() []int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int64(nil), f.left...)
}

// Read is the offset the bot last asked from: every update before it is
// read, as far as Telegram knows.
func (f *BotAPI) Read() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked
}

// failing is ctx's error once it has ended, else pops the next scripted
// error for method (f.mu held).
func (f *BotAPI) failing(ctx context.Context, method string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	errs := f.fail[method]
	if len(errs) == 0 {
		return nil
	}
	f.fail[method] = errs[1:]
	return errs[0]
}

func (f *BotAPI) GetMe(ctx context.Context) (botapi.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Me, f.failing(ctx, "GetMe")
}

// textLimit refuses a message as the Bot API does: empty, or over 4096
// characters.
func textLimit(method, text string) error {
	switch n := utf8.RuneCountInString(text); {
	case strings.TrimSpace(text) == "":
		return fmt.Errorf("telegram %s: 400 Bad Request: message text is empty", method)
	case n > MaxText:
		return fmt.Errorf("telegram %s: 400 Bad Request: message is too long", method)
	}
	return nil
}

// GetUpdates drops the updates before offset and returns the rest (at most
// 100), waiting up to timeout (or until ctx ends) for one to be pushed.
func (f *BotAPI) GetUpdates(ctx context.Context, offset int64, timeout time.Duration) ([]botapi.Update, error) {
	t := time.NewTimer(timeout)
	defer t.Stop()
	for {
		f.mu.Lock()
		if err := f.failing(ctx, "GetUpdates"); err != nil {
			f.mu.Unlock()
			return nil, err
		}
		f.asked = max(f.asked, offset)
		kept := f.updates[:0]
		for _, u := range f.updates {
			if u.ID >= offset {
				kept = append(kept, u)
			}
		}
		f.updates = kept
		out, wake := append([]botapi.Update(nil), kept[:min(len(kept), MaxUpdates)]...), f.wake
		f.mu.Unlock()
		if len(out) > 0 {
			return out, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-t.C:
			return nil, nil
		case <-wake:
		}
	}
}

func (f *BotAPI) SendMessage(ctx context.Context, chat int64, text string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.failing(ctx, "SendMessage"); err != nil {
		return 0, err
	}
	if err := textLimit("sendMessage", text); err != nil {
		return 0, err
	}
	f.nextMsg++
	f.sent = append(f.sent, Sent{Chat: chat, Msg: f.nextMsg, Text: text})
	return f.nextMsg, nil
}

func (f *BotAPI) EditMessageText(ctx context.Context, chat, msg int64, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.failing(ctx, "EditMessageText"); err != nil {
		return err
	}
	if err := textLimit("editMessageText", text); err != nil {
		return err
	}
	f.sent = append(f.sent, Sent{Chat: chat, Msg: msg, Text: text, Edit: true})
	return nil
}

// ChatMember is the status set with Member; "member" when none was.
func (f *BotAPI) ChatMember(ctx context.Context, chat, user int64) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.failing(ctx, "ChatMember"); err != nil {
		return "", err
	}
	if s, ok := f.members[[2]int64{chat, user}]; ok {
		return s, nil
	}
	return "member", nil
}

// MemberCount is the count set with Count; 2 (you and the bot) when none was.
func (f *BotAPI) MemberCount(ctx context.Context, chat int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.failing(ctx, "MemberCount"); err != nil {
		return 0, err
	}
	if n, ok := f.counts[chat]; ok {
		return n, nil
	}
	return 2, nil
}

func (f *BotAPI) LeaveChat(ctx context.Context, chat int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.failing(ctx, "LeaveChat"); err != nil {
		return err
	}
	f.left = append(f.left, chat)
	return nil
}

// Download writes a file set with File to dst. A file with no path on
// Telegram's side, or over MaxDownload by its size or its bytes, is too big.
func (f *BotAPI) Download(ctx context.Context, fileID, dst string) (string, error) {
	f.mu.Lock()
	err := f.failing(ctx, "Download")
	file, ok := f.files[fileID]
	f.mu.Unlock()
	switch {
	case err != nil:
		return "", err
	case !ok:
		return "", fmt.Errorf("telegram getFile: 400 Bad Request: invalid file_id")
	case file.Path == "" || file.Size > botapi.MaxDownload || len(file.Data) > botapi.MaxDownload:
		return "", botapi.ErrTooBig
	}
	_ = os.Remove(dst) // as the real one: a try that failed halfway
	if err := os.WriteFile(dst, file.Data, 0o600); err != nil {
		return "", err
	}
	return file.Path, nil
}
