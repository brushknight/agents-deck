package node

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/feeddb"
)

// Was the review's proof (S-07) that a view-scoped machine's index was
// taken as sent: any number of agents, any id, escape sequences in every
// field. Now ids must be deck ids, a machine keeps at most MaxRemoteAgents
// here, and texts lose their control characters.
func TestIndexFromAViewMachineIsCappedAndCleaned(t *testing.T) {
	studio, garage := testManager(t, "studio"), testManager(t, "garage")
	studio.Dir = t.TempDir()
	from := linkAs(t, studio, garage, access.View)
	old := MaxRemoteAgents
	MaxRemoteAgents = 50
	t.Cleanup(func() { MaxRemoteAgents = old })
	const n = 200
	esc := "\x1b]0;owned\x07\x1b[2J"
	agents := make([]json.RawMessage, 0, n)
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("x%d", i)
		if i == 0 {
			id = "a b; --flag " + esc // never a deck id
		}
		a := map[string]any{"id": id, "title": "t" + esc, "status": "waiting" + esc, "folder": esc + "f",
			"waiting": map[string]any{"id": "p", "kind": "permission", "title": esc + "approve?\nline two"}}
		b, _ := json.Marshal(a)
		agents = append(agents, b)
	}
	push := func(p indexPush) {
		t.Helper()
		body, _ := json.Marshal(p)
		w := httptest.NewRecorder()
		studio.ServeIndex(w, httptest.NewRequest(http.MethodPost, "/node/v1/index", bytes.NewReader(body)), from)
		if w.Code != http.StatusOK {
			t.Fatalf("index: %d %s", w.Code, w.Body)
		}
	}
	push(indexPush{Epoch: "e1", Seq: 1, Full: true, Agents: agents})
	more := make([]json.RawMessage, 0, n)
	for i := 0; i < n; i++ {
		b, _ := json.Marshal(map[string]any{"id": fmt.Sprintf("y%d", i), "title": "t"})
		more = append(more, b)
	}
	push(indexPush{Epoch: "e1", From: 1, Seq: 2, Agents: more})
	got := studio.RemoteAgents()
	if len(got) != MaxRemoteAgents {
		t.Fatalf("%d agents kept from one machine, cap %d", len(got), MaxRemoteAgents)
	}
	for _, a := range got {
		if strings.Contains(a.ID, " ") || strings.ContainsAny(a.ID+a.Title+a.Folder+string(a.Status), "\x1b\x07") {
			t.Fatalf("kept as sent: %q %q %q %q", a.ID, a.Title, a.Folder, a.Status)
		}
		if a.Waiting != nil && (strings.Contains(a.Waiting.Title, "\x1b") || !strings.Contains(a.Waiting.Title, "\nline two")) {
			t.Fatalf("waiting title: %q (escapes go, newlines stay)", a.Waiting.Title)
		}
	}
	// An agent it has already is still updated at the cap.
	b, _ := json.Marshal(map[string]any{"id": "x1", "title": "renamed"})
	push(indexPush{Epoch: "e1", From: 2, Seq: 3, Agents: []json.RawMessage{b}})
	for _, a := range studio.RemoteAgents() {
		if strings.HasPrefix(a.ID, "x1@") || a.ID == "x1" {
			if a.Title != "renamed" {
				t.Fatalf("x1 not updated at the cap: %q", a.Title)
			}
		}
	}
}

func TestCleanText(t *testing.T) {
	for in, want := range map[string]string{
		"plain":                 "plain",
		"a\x1b[2Jb":             "a[2Jb",
		"tab\tand\nnewline":     "tab\tand\nnewline",
		"del\x7f c1\u009b x":    "del c1 x",
		"bad \xff utf8":         "bad  utf8",
		"\x1b]0;title\x07after": "]0;titleafter",
	} {
		if got := cleanText(in); got != want {
			t.Errorf("cleanText(%q) = %q, want %q", in, got, want)
		}
	}
	old := MaxRemoteText
	MaxRemoteText = 5
	defer func() { MaxRemoteText = old }()
	if got := cleanText("ééé"); got != "éé" {
		t.Errorf("cut: %q", got)
	}
}

// A machine narrowed to view only looks: its shared-feed batches are
// refused (403), and nothing is taken in.
func TestFeedFromAViewMachineIsRefused(t *testing.T) {
	studio, garage := testManager(t, "studio"), testManager(t, "garage")
	studio.Dir = t.TempDir()
	db, err := feeddb.Open(filepath.Join(studio.Dir, feeddb.File))
	if err != nil {
		t.Fatal(err)
	}
	f, err := feed.New(db, studio.HLC(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	studio.Feed = f
	from := linkAs(t, studio, garage, access.View)
	w := httptest.NewRecorder()
	studio.ServeFeed(w, httptest.NewRequest(http.MethodPost, "/node/v1/feed", strings.NewReader(`{}`)), from)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "needs act") {
		t.Fatalf("a view machine's feed batch: %d %s", w.Code, w.Body)
	}
	from.Scope = access.Act
	w = httptest.NewRecorder()
	studio.ServeFeed(w, httptest.NewRequest(http.MethodPost, "/node/v1/feed", strings.NewReader(`{}`)), from)
	if w.Code == http.StatusForbidden {
		t.Fatalf("an act machine's feed batch refused: %s", w.Body)
	}
}
