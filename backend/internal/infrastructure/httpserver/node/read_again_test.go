//go:build unix

package node

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// unreadable makes path unreadable for a moment, as too many open files
// would, and gives it back.
func unreadable(t *testing.T, path string) (back func()) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root reads any file")
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	return func() { _ = os.Chmod(path, 0o600) }
}

// members.json that can't be read for a moment is not saved over: the
// removals and notes in it stay, and it is read again afterwards.
func TestMembersNotSavedOverAfterABadRead(t *testing.T) {
	m := sealedNamed(t, "studio")
	garage := sealedNamed(t, "garage")
	if err := m.put(Machine{Name: "garage", CA: string(garage.CA.PEM), CAFingerprint: garage.CA.Fingerprint()}); err != nil {
		t.Fatal(err)
	}
	r, err := m.record("shed", string(sealedNamed(t, "shed").CA.PEM), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.takeMember(r); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(m.stateDir(), membersFile)
	before, _ := os.ReadFile(path)

	again := openManager(t, m.Dir, "studio") // a fresh start: nothing read yet
	back := unreadable(t, path)
	again.wmu.Lock()
	during := len(again.loadMembers())
	saveErr := again.saveMembers()
	again.wmu.Unlock()
	again.clearMembers()
	r2, _ := again.record("loft", string(sealedNamed(t, "loft").CA.PEM), nil, false)
	_, _ = again.takeMember(r2) // logs that it couldn't save
	back()

	if during != 0 || saveErr == nil {
		t.Errorf("during: %d members, save err %v", during, saveErr)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Errorf("members.json was saved over:\n%s", after)
	}
	again.wmu.Lock()
	_, ok := again.loadMembers()["shed"]
	again.wmu.Unlock()
	if !ok {
		t.Error("not read again afterwards")
	}
}

// introductions.json likewise.
func TestIntrosNotSavedOverAfterABadRead(t *testing.T) {
	m := sealedNamed(t, "studio")
	m.wmu.Lock()
	f := m.loadIntros()
	f.Issued = append(f.Issued, issued{Hash: "made-up", Name: "garage", Expires: time.Now().Add(time.Hour)})
	if err := m.saveIntros(); err != nil {
		m.wmu.Unlock()
		t.Fatal(err)
	}
	m.wmu.Unlock()
	path := filepath.Join(m.stateDir(), introsFile)
	before, _ := os.ReadFile(path)

	again := openManager(t, m.Dir, "studio")
	back := unreadable(t, path)
	again.wmu.Lock()
	during := len(again.loadIntros().Issued)
	saveErr := again.saveIntros()
	again.wmu.Unlock()
	back()
	if during != 0 || saveErr == nil {
		t.Errorf("during: %d tokens, save err %v", during, saveErr)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Errorf("introductions.json was saved over:\n%s", after)
	}
	again.wmu.Lock()
	n := len(again.loadIntros().Issued)
	again.wmu.Unlock()
	if n != 1 {
		t.Errorf("not read again afterwards: %d tokens", n)
	}
}
