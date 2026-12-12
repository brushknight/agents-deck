package telegram

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// A Bot API call that hangs ends after callWait, plus a long poll's own wait.
func TestCallsHaveADeadline(t *testing.T) {
	old := callWait
	callWait = 100 * time.Millisecond
	t.Cleanup(func() { callWait = old })
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(release); srv.Close() })
	a := &API{Base: srv.URL, Token: "123:made-up"}

	t0 := time.Now()
	if _, err := a.SendMessage(context.Background(), 1, "hello"); err == nil {
		t.Fatal("a hung call answered")
	}
	if d := time.Since(t0); d > 2*time.Second {
		t.Fatalf("sendMessage gave up after %v", d)
	}
	t0 = time.Now()
	if _, err := a.GetUpdates(context.Background(), 0, time.Second); err == nil {
		t.Fatal("a hung poll answered")
	}
	if d := time.Since(t0); d < time.Second || d > 3*time.Second {
		t.Fatalf("a 1 s poll gave up after %v", d)
	}
}

// A batch that can't be saved after a failed delivery is said in the log,
// with the file's base name only: the inbox path holds the chat's id. No
// line about the failed saves names a folder or the chat.
func TestFailedBatchSaveIsLogged(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder the test can't write to")
	}
	h, _ := botHarness(t)
	var mu sync.Mutex
	var lines []string
	h.Logf = func(f string, a ...any) {
		mu.Lock()
		lines = append(lines, fmt.Sprintf(f, a...))
		mu.Unlock()
	}
	must(t, h.handle(context.Background(), msg(1, 42, "Made-up ask: step.")))
	files := batchFiles(t, h.inbox)
	if len(files) != 1 {
		t.Fatalf("batches %v", files)
	}
	dir := filepath.Dir(files[0])
	os.Chmod(dir, 0o500)
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	h.CloseNow()
	id := filepath.Base(dir)
	eventually(t, "the failed save in the log", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, l := range lines {
			if strings.HasPrefix(l, "telegram default: batch "+id+": ") && strings.Contains(l, "batch.json") {
				return true
			}
		}
		return false
	})
	mu.Lock()
	defer mu.Unlock()
	chatID := regexp.MustCompile(`\b42\b`)
	for _, l := range lines {
		if strings.Contains(l, "/") || chatID.MatchString(l) {
			t.Errorf("a folder or the chat's id in the log: %s", l)
		}
	}
}

// briefErr keeps what wraps a file error and what it unwraps to; only the
// folders go.
func TestBriefErr(t *testing.T) {
	inner := &fs.PathError{Op: "open", Path: "/made-up/inbox/42/2026-12-12/b1/.batch.json.tmp-1", Err: fs.ErrPermission}
	err := briefErr(fmt.Errorf("saving it before sending: %w", inner))
	if got := err.Error(); got != "saving it before sending: open .batch.json.tmp-1: permission denied" {
		t.Errorf("got %q", got)
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Error("no longer unwraps")
	}
	plain := errors.New("no file here")
	if briefErr(plain) != plain {
		t.Error("an error without a file changed")
	}
}
