package node

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
)

// attic answers each batch the outbox sends; answer says how many of a
// batch it answers (all, by default).
func attic(t *testing.T, m *Manager, answer func(batch int) int) (*[][]string, *sync.Mutex) {
	t.Helper()
	var mu sync.Mutex
	var batches [][]string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Calls []machines.Call }
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		var keys []string
		for _, c := range in.Calls {
			var b struct{ Text string }
			_ = json.Unmarshal(c.Body, &b)
			keys = append(keys, b.Text)
		}
		batches = append(batches, keys)
		n := len(in.Calls)
		if answer != nil {
			n = min(n, answer(len(batches)))
		}
		mu.Unlock()
		var out []machines.Answer
		for _, c := range in.Calls[:n] {
			out = append(out, machines.Answer{Key: c.Key, Code: http.StatusAccepted})
		}
		writeJSON(w, http.StatusOK, map[string]any{"answers": out})
	}))
	t.Cleanup(srv.Close)
	linked(t, m, srv)
	return &batches, &mu
}

func enqueue(t *testing.T, m *Manager, n int) {
	t.Helper()
	for i := range n {
		if _, err := m.Enqueue("attic", "chief@studio", http.MethodPost, "/v1/agents/k3f9a2/prompt",
			[]byte(fmt.Sprintf(`{"text":"q%03d","mode":"queue"}`, i))); err != nil {
			t.Fatal(err)
		}
	}
}

// 120 waiting calls go out in batches of DeliverBatch (50), in order, and
// each answered one leaves the outbox with its answer kept.
func TestOutboxGoesInBatches(t *testing.T) {
	m, _ := sender(t)
	enqueue(t, m, 120)
	batches, _ := attic(t, m, nil)
	m.deliver(context.Background(), "attic")
	var sizes []int
	var all []string
	for _, b := range *batches {
		sizes = append(sizes, len(b))
		all = append(all, b...)
	}
	if fmt.Sprint(sizes) != "[50 50 20]" {
		t.Fatalf("batches %v", sizes)
	}
	for i, k := range all {
		if k != fmt.Sprintf("q%03d", i) {
			t.Fatalf("call %d is %s: out of order", i, k)
		}
	}
	if n := m.Pending("attic"); n != 0 {
		t.Errorf("%d still wait", n)
	}
	if res, _ := os.ReadDir(filepath.Join(m.outboxDir("attic"), "results")); len(res) != 120 {
		t.Errorf("%d answers kept", len(res))
	}
}

// A batch only partly answered: the answered calls leave, the rest stay,
// in order, and the delivery stops until the next try, which sends them.
func TestOutboxPartlyAnsweredBatchStays(t *testing.T) {
	m, _ := sender(t)
	enqueue(t, m, 60)
	batches, mu := attic(t, m, func(batch int) int {
		if batch == 1 {
			return 10
		}
		return 1 << 20
	})
	m.deliver(context.Background(), "attic")
	mu.Lock()
	if len(*batches) != 1 || len((*batches)[0]) != 50 {
		t.Fatalf("first try sent %d batches", len(*batches))
	}
	mu.Unlock()
	if n := m.Pending("attic"); n != 50 {
		t.Fatalf("%d wait after 10 of 60 were answered", n)
	}
	m.deliver(context.Background(), "attic")
	mu.Lock()
	defer mu.Unlock()
	if len(*batches) != 2 || len((*batches)[1]) != 50 || (*batches)[1][0] != "q010" || (*batches)[1][49] != "q059" {
		var sizes []int
		for _, b := range *batches {
			sizes = append(sizes, len(b))
		}
		t.Fatalf("second try: batches %v, first %q", sizes, (*batches)[1][0])
	}
	if n := m.Pending("attic"); n != 0 {
		t.Errorf("%d still wait", n)
	}
}

// Answers are kept ResultTTL for their callers; older ones go at the next
// delivery, newer ones stay.
func TestOldAnswersArePruned(t *testing.T) {
	m, now := sender(t)
	res := filepath.Join(m.outboxDir("attic"), "results")
	if err := os.MkdirAll(res, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, age := range map[string]time.Duration{"old": ResultTTL + time.Minute, "young": ResultTTL - time.Minute} {
		p := filepath.Join(res, name+".json")
		if err := writeJSONFile(p, machines.Answer{Key: name, Code: 202}); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	enqueue(t, m, 1)
	attic(t, m, nil)
	m.deliver(context.Background(), "attic")
	if _, ok := m.Result("attic", "old"); ok {
		t.Error("an answer older than ResultTTL is kept")
	}
	if _, ok := m.Result("attic", "young"); !ok {
		t.Error("an answer younger than ResultTTL is gone")
	}
	if n := len(m.Answers("attic")); n != 2 {
		t.Errorf("%d answers kept, want the young one and the new one", n)
	}
}

// A receiver keeps the keys that ran SeenTTL, and at most SeenMax per
// sender: the newest.
func TestSeenKeysAgeAndCap(t *testing.T) {
	old := SeenMax
	SeenMax = 5
	t.Cleanup(func() { SeenMax = old })
	m, now := sender(t)
	seen := map[string]machines.Answer{
		"stale": {Key: "stale", Code: 204, At: now.Add(-SeenTTL - time.Minute)},
	}
	for i := range 8 {
		k := fmt.Sprintf("k%d", i)
		seen[k] = machines.Answer{Key: k, Code: 204, At: now.Add(-time.Duration(8-i) * time.Minute)}
	}
	if err := m.saveSeen("garage", seen); err != nil {
		t.Fatal(err)
	}
	back, err := m.loadSeen("garage")
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for k := range back {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if fmt.Sprint(keys) != "[k3 k4 k5 k6 k7]" {
		t.Fatalf("kept %v, want the 5 newest", keys)
	}
}
