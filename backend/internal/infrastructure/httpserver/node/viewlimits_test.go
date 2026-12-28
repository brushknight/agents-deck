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

// Was the review's proof (#414) that only texts and agents were capped,
// not a machine's bytes in all: over several pushes, each under the body
// limit, a view machine filled every text of every agent. Now a machine's
// kept records have a byte budget, and a record past it is left out.
func TestIndexKeepsAByteBudgetPerMachine(t *testing.T) {
	studio, garage := testManager(t, "studio"), testManager(t, "garage")
	studio.Dir = t.TempDir()
	from := linkAs(t, studio, garage, access.View)
	old := MaxRemoteBytes
	MaxRemoteBytes = 16 << 20
	t.Cleanup(func() { MaxRemoteBytes = old })
	big := strings.Repeat("x", MaxRemoteText)
	seq := int64(0)
	for batch := 0; batch < 5; batch++ { // 5 pushes of 20 agents, each ~5 MiB
		var agents []json.RawMessage
		for i := 0; i < 20; i++ {
			b, _ := json.Marshal(map[string]any{"id": fmt.Sprintf("x%d", batch*20+i), "title": big, "aiTitle": big,
				"lastPrompt": big, "lastAnswer": big})
			agents = append(agents, b)
		}
		body, _ := json.Marshal(indexPush{Epoch: "e1", From: seq, Seq: seq + 1, Full: batch == 0, Agents: agents})
		seq++
		w := httptest.NewRecorder()
		studio.ServeIndex(w, httptest.NewRequest(http.MethodPost, "/node/v1/index", bytes.NewReader(body)), from)
		if w.Code != http.StatusOK {
			t.Fatalf("push %d: %d %s", batch, w.Code, w.Body)
		}
	}
	kept, n := 0, 0
	for _, a := range studio.RemoteAgents() {
		kept += len(a.Title) + len(a.AITitle) + len(a.LastPrompt) + len(a.LastAnswer)
		n++
	}
	if kept > MaxRemoteBytes || n == 0 {
		t.Fatalf("kept %d agents, %d MiB of text: budget %d MiB", n, kept>>20, MaxRemoteBytes>>20)
	}
	// A small update of an agent kept still goes through at the budget.
	b, _ := json.Marshal(map[string]any{"id": "x0", "title": "small"})
	body, _ := json.Marshal(indexPush{Epoch: "e1", From: seq, Seq: seq + 1, Agents: []json.RawMessage{b}})
	w := httptest.NewRecorder()
	studio.ServeIndex(w, httptest.NewRequest(http.MethodPost, "/node/v1/index", bytes.NewReader(body)), from)
	for _, a := range studio.RemoteAgents() {
		if strings.HasPrefix(a.ID, "x0@") && a.Title != "small" {
			t.Fatalf("x0 not updated at the budget: %d bytes of title", len(a.Title))
		}
	}
}

// Another machine's hello is cleaned on the way in: agentctl machines and
// doctor print its version, name and addresses.
func TestHelloIsCleaned(t *testing.T) {
	esc := "\x1b]0;owned\x07\x1b[2J"
	h := Hello{Name: "attic" + esc, Version: "0.8.0" + esc + "\n" + strings.Repeat("v", 500), Fingerprint: esc + "ab12",
		Addresses: []string{"192.0.2.4:7341", "evil" + esc + ".example:7341"}}
	cleanHello(&h)
	for _, s := range []string{h.Name, h.Version, h.Fingerprint} {
		if strings.ContainsAny(s, "\x1b\x07\n") || len(s) > MaxHelloText {
			t.Fatalf("hello text kept as sent: %q", s)
		}
	}
	if len(h.Addresses) != 1 || h.Addresses[0] != "192.0.2.4:7341" {
		t.Fatalf("addresses: %q", h.Addresses)
	}
}

// Was the review's proof (#414 recheck): direction overrides and hidden
// characters were kept in a hello and in index texts. One cleaner now
// (results.Shown) for every text another machine sends.
func TestDirectionOverridesAreDropped(t *testing.T) {
	h := Hello{Name: "attic", Version: "0.8.0‮gpj.exe‬", Fingerprint: "ab​12"}
	cleanHello(&h)
	title := cleanText("review‮txt.exe⁦x⁩")
	if strings.ContainsAny(h.Version+h.Fingerprint+title, "‮‬​⁦⁩") {
		t.Errorf("kept: version %q fingerprint %q title %q", h.Version, h.Fingerprint, title)
	}
}
