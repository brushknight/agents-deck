package viewstore_test

// From the security review of "view another machine": VA-04, with the
// real files under the real service.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	viewsvc "github.com/brushknight/agents-deck/backend/internal/application/services/view"
	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/viewstore"
)

// VA-04. Both files were read with filestore.ReadJSON, which sets a file
// aside on any read error. A view-attempts.json that couldn't be read for
// a moment lost every lock, and a view-password.json lost the password
// until the owner set it again. Now neither file is touched: while the
// attempts can't be read every machine is locked out, while the password
// can't be read viewing is off, and both are as they were when they read
// again.
func TestAReadErrorKeepsTheLocksAndThePassword(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file without permission")
	}
	dir := t.TempDir()
	files := viewstore.Files{Password: filepath.Join(dir, "view-password.json"), Tries: filepath.Join(dir, "view-attempts.json")}
	now := time.Now()

	// studio is locked out for 24 hours, and the file says so.
	until := now.Add(24 * time.Hour)
	if err := files.SaveAttempts(viewpass.Tries{Machines: map[string]viewpass.Attempts{"studio": {Locks: 7, LockedUntil: until, Last: now}}}); err != nil {
		t.Fatal(err)
	}
	v, err := viewpass.NewVerifier("correct horse battery", make([]byte, viewpass.SaltBytes), now)
	if err != nil {
		t.Fatal(err)
	}
	if err := files.SaveVerifier(v); err != nil {
		t.Fatal(err)
	}
	aside := func(path string) []string {
		got, _ := filepath.Glob(path + ".bad-*")
		return got
	}

	// The service starts at a moment the attempts file can't be read.
	if err := os.Chmod(files.Tries, 0); err != nil {
		t.Fatal(err)
	}
	svc := viewsvc.NewService(files, nil, time.Now)
	self := viewsvc.Self{Name: "garage", CA: "aa:11"}
	studio := viewsvc.Viewer{Name: "studio", CA: "bb:22", Serial: "1001"}
	attic := viewsvc.Viewer{Name: "attic", CA: "cc:33", Serial: "1002"}
	nonce := make([]byte, viewpass.NonceBytes)
	for _, from := range []viewsvc.Viewer{studio, attic} {
		var l *viewsvc.LockedError
		if _, err := svc.Start(self, from, nonce); !errors.As(err, &l) || !l.All {
			t.Fatalf("%s starts a check while the attempts can't be read: %v", from.Name, err)
		}
	}
	if _, err := os.Stat(files.Tries); err != nil || len(aside(files.Tries)) != 0 {
		t.Fatalf("view-attempts.json: %v, set aside as %v", err, aside(files.Tries))
	}
	// The bad moment is over: attic starts a check, studio is locked out
	// until the same time as before.
	if err := os.Chmod(files.Tries, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Start(self, attic, nonce); err != nil {
		t.Fatalf("attic once the attempts read: %v", err)
	}
	var l *viewsvc.LockedError
	if _, err := svc.Start(self, studio, nonce); !errors.As(err, &l) || l.All || !l.Until.Equal(until) {
		t.Fatalf("studio once the attempts read: %v", err)
	}
	if locks := svc.Locks(); len(locks) != 1 || locks[0].Viewer != "studio" {
		t.Fatalf("locks: %+v", locks)
	}

	// The same for the password: while it can't be read viewing is off,
	// and when it reads again the password is the one that was set.
	if err := os.Chmod(files.Password, 0); err != nil {
		t.Fatal(err)
	}
	if st := svc.Status(); st.Set {
		t.Fatal("set while the file can't be read")
	}
	if _, err := svc.Start(self, attic, nonce); !errors.Is(err, viewsvc.ErrOff) {
		t.Fatalf("a check while the password can't be read: %v", err)
	}
	if err := svc.SetPassword("local", "another long password"); !errors.Is(err, viewsvc.ErrUnreadable) {
		t.Fatalf("a new password over the unreadable one: %v", err)
	}
	if err := os.Chmod(files.Password, 0o600); err != nil {
		t.Fatal(err)
	}
	if st := svc.Status(); !st.Set || len(aside(files.Password)) != 0 {
		t.Fatalf("the password after the file reads again: %+v, set aside as %v", st, aside(files.Password))
	}
	if back, ok, err := files.Verifier(); !ok || err != nil || !back.Matches("correct horse battery") {
		t.Fatalf("the verifier after the file reads again: ok=%v err=%v", ok, err)
	}
}
