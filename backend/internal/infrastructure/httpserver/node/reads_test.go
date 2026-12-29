package node

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	machinerule "github.com/brushknight/agents-deck/backend/internal/domain/machine"
)

func readCall(key string) machines.Call {
	return machines.Call{Key: key, By: "local@studio", Scope: "admin", Method: "POST", Path: "/v1/agents/k3f9a2/handover/read",
		Body: []byte(`{"archive":true,"offset":0}`)}
}

// One machine has MaxReads parts of an archive being read here at once:
// one more is answered 503, which the machine asking reads as "try
// again"; once one ends, the next runs. Another machine isn't held up.
func TestReadsInFlightAreCapped(t *testing.T) {
	m, _ := receiver(t)
	release := make(chan struct{})
	var mu sync.Mutex
	running := 0
	m.Exec = func(_ devices.Device, c machines.Call) (int, []byte) {
		mu.Lock()
		running++
		mu.Unlock()
		<-release
		return http.StatusOK, []byte(`{"data":""}`)
	}
	var wg sync.WaitGroup
	for i := 0; i < MaxReads; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); act(m, readCall("r")) }()
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		mu.Lock()
		n := running
		mu.Unlock()
		if n == MaxReads {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d reads running", n)
		}
	}
	w := act(m, readCall("r5"))
	var a machines.Answer
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &a) != nil || a.Code != http.StatusServiceUnavailable || !strings.Contains(string(a.Body), "try again") {
		t.Fatalf("one more read: %d %s", w.Code, w.Body.String())
	}
	if !m.startRead("cellar") { // another machine's reads have their own places
		t.Fatal("another machine was held up")
	}
	m.endRead("cellar")
	close(release)
	wg.Wait()
	if w := act(m, readCall("r6")); !strings.Contains(w.Body.String(), `"code":200`) {
		t.Fatalf("after the reads ended: %s", w.Body.String())
	}
	m.readMu.Lock()
	left := len(m.reading)
	m.readMu.Unlock()
	if left != 0 {
		t.Errorf("places still taken: %d", left)
	}
}

// Only a part of an archive may answer up to MaxActAnswer; any other live
// call's answer over MaxCallAnswer doesn't read (no answer).
func TestLongAnswersOnlyForArchiveParts(t *testing.T) {
	big := `{"key":"k","code":200,"body":{"data":"` + strings.Repeat("A", MaxCallAnswer+1) + `"}}`
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(big))
	}))
	defer srv.Close()
	m, _ := sender(t)
	linked(t, m, srv)

	read := readCall("")
	if a, _, _, err := m.Forward(context.Background(), "attic", read, false); err != nil || a.Code != http.StatusOK {
		t.Fatalf("a long part of an archive: %v %+v", err, a.Code)
	}
	_, _, _, err := m.Forward(context.Background(), "attic", machines.Call{Method: "POST", Path: "/v1/agents/k3f9a2/interrupt"}, false)
	var away *machines.OutOfReach
	if !errors.As(err, &away) || away.Why != machinerule.NoAnswer {
		t.Fatalf("a long answer to another call: %v", err)
	}
}
