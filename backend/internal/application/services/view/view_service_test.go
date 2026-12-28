package view

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
)

const password = "correct horse battery"

type deck struct {
	*Service
	store *fakeStore
	audit *fakeAudit
	clock *fakeClock
}

func newDeck(t *testing.T) *deck {
	t.Helper()
	d := &deck{store: &fakeStore{}, audit: &fakeAudit{}, clock: &fakeClock{t: time.Unix(1_700_000_000, 0)}}
	d.Service = NewService(d.store, d.audit, d.clock.now)
	return d
}

func TestNoPasswordMeansViewingIsOff(t *testing.T) {
	d := newDeck(t)
	if st := d.Status(); st.Set || !st.Since.IsZero() {
		t.Fatalf("a new machine: %+v", st)
	}
	d.store.broken = true
	if st := d.Status(); st.Set {
		t.Fatal("a verifier that can't be read counts as set")
	}
}

// A verifier that can't be read is logged once, not at every hello, and
// once more when it reads again.
func TestAnUnreadableVerifierIsLoggedOnce(t *testing.T) {
	d := newDeck(t)
	if err := d.SetPassword("local", password); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	d.store.mu.Lock()
	d.store.broken = true
	d.store.mu.Unlock()
	for range 20 {
		if d.Status().Set {
			t.Fatal("set while the file can't be read")
		}
	}
	if n := strings.Count(buf.String(), "viewing is off"); n != 1 {
		t.Fatalf("logged %d times:\n%s", n, buf.String())
	}
	d.store.mu.Lock()
	d.store.broken = false
	d.store.mu.Unlock()
	if st := d.Status(); !st.Set {
		t.Fatal("the password is gone after the file reads again")
	}
	d.Status()
	if n := strings.Count(buf.String(), "reads again"); n != 1 {
		t.Fatalf("logged the recovery %d times:\n%s", n, buf.String())
	}
}

func TestSetAndClearPassword(t *testing.T) {
	d := newDeck(t)
	if err := d.SetPassword("local", "short"); err != viewpass.ErrTooShort {
		t.Fatalf("a short password: %v", err)
	}
	if d.Status().Set || len(d.audit.take()) != 0 {
		t.Fatal("a refused password changed something")
	}
	d.store.tries = map[string]viewpass.Attempts{"studio": {Wrong: 3}}
	if err := d.SetPassword("local", password); err != nil {
		t.Fatal(err)
	}
	st := d.Status()
	if !st.Set || !st.Since.Equal(d.clock.now()) {
		t.Fatalf("after set: %+v", st)
	}
	if d.store.tries["studio"].Wrong != 3 || d.store.saves != 0 {
		t.Error("a new password took a machine's wrong tries back")
	}
	lines := d.audit.take()
	if len(lines) != 1 || lines[0].Device != "local" || lines[0].Action != "view-password set" || lines[0].Status != 200 {
		t.Fatalf("audit: %+v", lines)
	}
	if strings.Contains(lines[0].Detail+lines[0].Action, password) {
		t.Error("the password is in the audit log")
	}
	// Changing it makes another salt and another verifier.
	first := *d.store.v
	d.clock.add(time.Hour)
	if err := d.SetPassword("web", password); err != nil {
		t.Fatal(err)
	}
	if string(first.Salt) == string(d.store.v.Salt) || string(first.StoredKey) == string(d.store.v.StoredKey) {
		t.Error("the same password twice gave the same verifier")
	}
	d.audit.take()
	if err := d.ClearPassword("web"); err != nil {
		t.Fatal(err)
	}
	if d.Status().Set {
		t.Fatal("set after clear")
	}
	if l := d.audit.take(); len(l) != 1 || l[0].Action != "view-password clear" || l[0].Device != "web" {
		t.Fatalf("audit: %+v", l)
	}
}

func TestSetPasswordThatCantBeSavedChangesNothing(t *testing.T) {
	d := newDeck(t)
	d.store.failSave = true
	if err := d.SetPassword("local", password); err == nil {
		t.Fatal("no error")
	}
	if d.Status().Set || len(d.audit.take()) != 0 {
		t.Fatal("a failed save left a password or an audit line")
	}
}
