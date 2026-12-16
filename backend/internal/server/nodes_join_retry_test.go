package server

import (
	"context"
	"os"
	"runtime"
	"testing"
)

// A join whose machines.json can't be saved (it can't be read now) leaves
// no device behind, on either side, so the same join a moment later goes
// through instead of finding the name taken.
func TestJoinThatCantBeSavedLeavesNoDevice(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a file the test can't read")
	}
	join := func(a, b *deck) error {
		code, _, _ := a.s.Node.Invite()
		_, err := b.s.Node.Join(context.Background(), a.addr, code)
		return err
	}
	unreadable := func(d *deck) func() {
		os.WriteFile(d.s.Node.Path, []byte("{}"), 0o600)
		os.Chmod(d.s.Node.Path, 0o000)
		return func() { os.Chmod(d.s.Node.Path, 0o600) }
	}

	// The machine joined can't save: it answers 500 and keeps no device.
	a, b := newDeck(t, "studio"), newDeck(t, "attic")
	undo := unreadable(a)
	if err := join(a, b); err == nil {
		t.Fatal("joined while studio couldn't save machines.json")
	}
	if _, ok := a.s.Devices.Get("attic"); ok {
		t.Fatal("studio kept attic's device")
	}
	undo()
	if err := join(a, b); err != nil {
		t.Fatalf("the same join a moment later: %v", err)
	}

	// The joining machine can't save: it keeps no device either.
	a, b = newDeck(t, "studio"), newDeck(t, "attic")
	undo = unreadable(b)
	if err := join(a, b); err == nil {
		t.Fatal("joined while attic couldn't save machines.json")
	}
	if _, ok := b.s.Devices.Get("studio"); ok {
		t.Fatal("attic kept studio's device")
	}
	undo()
	if err := join(a, b); err != nil {
		t.Fatalf("the same join a moment later: %v", err)
	}
}
