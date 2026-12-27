package node

import (
	"net/http"
	"os"
	"strings"
	"testing"
)

// At most MaxWaiting calls wait for one machine; one more is refused with
// how to make room. The count is kept in memory: Pending reads no call.
func TestOutboxCapAndCountInMemory(t *testing.T) {
	old := MaxWaiting
	MaxWaiting = 20
	t.Cleanup(func() { MaxWaiting = old })
	m := sealedNamed(t, "studio")
	garage := sealedNamed(t, "garage")
	if err := m.put(Machine{Name: "garage", CA: string(garage.CA.PEM), CAFingerprint: garage.CA.Fingerprint()}); err != nil {
		t.Fatal(err)
	}
	for i := range MaxWaiting {
		if _, err := m.Enqueue("garage", "chief@studio", http.MethodPost, "/v1/agents/k3f9a2/prompt", []byte(`{}`)); err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
	}
	_, err := m.Enqueue("garage", "chief@studio", http.MethodPost, "/v1/agents/k3f9a2/prompt", []byte(`{}`))
	if err == nil || err.Error() != "20 calls already wait for garage: cancel some with agentctl machines cancel, or wait until it is back" {
		t.Fatalf("call 21: %v", err)
	}
	if n := m.Pending("garage"); n != MaxWaiting {
		t.Fatalf("pending %d", n)
	}
	// The calls go behind its back: the count in memory doesn't read them.
	if err := os.RemoveAll(m.outboxDir("garage")); err != nil {
		t.Fatal(err)
	}
	if n := m.Pending("garage"); n != MaxWaiting {
		t.Errorf("Pending read the outbox: %d", n)
	}
	if !strings.Contains(err.Error(), "agentctl machines cancel") {
		t.Fatal(err)
	}
}

// Cancelling a call makes room for one more.
func TestOutboxCancelMakesRoom(t *testing.T) {
	old := MaxWaiting
	MaxWaiting = 3
	t.Cleanup(func() { MaxWaiting = old })
	m := sealedNamed(t, "studio")
	garage := sealedNamed(t, "garage")
	if err := m.put(Machine{Name: "garage", CA: string(garage.CA.PEM), CAFingerprint: garage.CA.Fingerprint()}); err != nil {
		t.Fatal(err)
	}
	var first string
	for i := range 3 {
		c, err := m.Enqueue("garage", "chief@studio", http.MethodPost, "/v1/agents/k3f9a2/prompt", []byte(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = c.Key
		}
	}
	if _, err := m.Enqueue("garage", "chief@studio", http.MethodPost, "/x", nil); err == nil {
		t.Fatal("a fourth call waits")
	}
	if !m.Cancel("garage", first) {
		t.Fatal("not cancelled")
	}
	if n := m.Pending("garage"); n != 2 {
		t.Fatalf("pending after the cancel: %d", n)
	}
	if _, err := m.Enqueue("garage", "chief@studio", http.MethodPost, "/x", nil); err != nil {
		t.Fatalf("no room after the cancel: %v", err)
	}
}
