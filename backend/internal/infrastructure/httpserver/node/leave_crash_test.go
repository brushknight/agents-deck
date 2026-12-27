package node

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// linkedTo is studio linked with garage and shed (their devices and
// machines.json entries), with a project on its shared feed.
func linkedTo(t *testing.T, dir string) *Manager {
	t.Helper()
	m, _ := linkedWith(t, dir)
	return m
}

// linkedWith is linkedTo, with garage's manager too.
func linkedWith(t *testing.T, dir string) (m, garage *Manager) {
	t.Helper()
	m = openManager(t, dir, "studio")
	m.Devices = &devices.Registry{Path: filepath.Join(dir, "devices.json"), Files: filestore.JSON{}}
	for _, name := range []string{"garage", "shed"} {
		x := sealedNamed(t, name)
		if name == "garage" {
			garage = x
		}
		// Port 1 refuses at once: telling it the removal fails fast.
		if err := m.put(Machine{Name: name, CA: string(x.CA.PEM), CAFingerprint: x.CA.Fingerprint(), Address: "127.0.0.1:1"}); err != nil {
			t.Fatal(err)
		}
		if err := m.Devices.AddNode(name, access.Admin, "0"+name, x.CA.Fingerprint(), x.CA.Fingerprint()); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Feed.Put("project", "p1/name", "made-up web"); err != nil {
		t.Fatal(err)
	}
	return m, garage
}

// A stop in the middle of leaving is finished at the next start: whatever
// step it stopped at, the machine ends linked with nobody, its member list
// holds only its own removal, and its shared feed was emptied once.
func TestLeaveFinishedAfterAStop(t *testing.T) {
	for _, step := range []string{"removal kept", "first forgotten", "before the reset"} {
		t.Run(step, func(t *testing.T) {
			dir := t.TempDir()
			m := linkedTo(t, dir)
			before := m.Feed.Epoch()
			m.leaveStop = func(s string) bool { return s == step }
			if _, err := m.Leave(context.Background()); err != nil {
				t.Fatal(err)
			}
			if m.Feed.Epoch() != before {
				t.Fatal("the feed was emptied before the stop")
			}
			_ = m.Feed.Close()

			// The next start, on the same folder.
			again := openManager(t, dir, "studio")
			again.Devices = &devices.Registry{Path: filepath.Join(dir, "devices.json"), Files: filestore.JSON{}}
			var lefts int
			again.OnLeft = func(string) { lefts++ }
			again.applyRemovals(context.Background())
			if got := again.List(); len(got) != 0 {
				t.Errorf("still linked with %v", got)
			}
			again.wmu.Lock()
			list := again.loadMembers()
			again.wmu.Unlock()
			if self, ok := list["studio"]; len(list) != 1 || !ok || !self.Removed {
				t.Errorf("member list: %+v", list)
			}
			emptied := again.Feed.Epoch()
			if emptied == before {
				t.Error("the shared feed wasn't emptied")
			}
			if again.leaving() {
				t.Error("left.json still says leaving")
			}
			// Later turns change nothing: the feed is emptied once.
			again.applyRemovals(context.Background())
			again.applyRemovals(context.Background())
			if again.Feed.Epoch() != emptied || lefts != 1 {
				t.Errorf("emptied again (%v) or told %d times", again.Feed.Epoch() != emptied, lefts)
			}
		})
	}
}

// A stop after the feed was emptied but before leaving was marked done
// doesn't empty it a second time: it is emptied only while it is the copy
// it was when leaving began.
func TestLeaveResetOnceAcrossAStopAfterIt(t *testing.T) {
	dir := t.TempDir()
	m := linkedTo(t, dir)
	if _, err := m.Leave(context.Background()); err != nil {
		t.Fatal(err)
	}
	emptied := m.Feed.Epoch()
	// As if the stop came just before doneLeaving.
	m.wmu.Lock()
	st := m.loadLeft()
	m.wmu.Unlock()
	st.Leaving, st.Reset = true, emptied
	m.wmu.Lock()
	m.saveLeft(st)
	m.wmu.Unlock()
	_ = m.Feed.Close()
	again := openManager(t, dir, "studio")
	again.Devices = &devices.Registry{Path: filepath.Join(dir, "devices.json"), Files: filestore.JSON{}}
	again.applyRemovals(context.Background())
	if again.Feed.Epoch() != emptied {
		t.Error("the feed was emptied a second time")
	}
	if again.leaving() {
		t.Error("left.json still says leaving")
	}
}

// A feed restored from a backup while leaving (not the copy the leaving's
// reset made) is emptied again: the old workspace's records don't stay.
func TestLeaveResetsARestoredFeed(t *testing.T) {
	dir := t.TempDir()
	m := linkedTo(t, dir)
	if _, err := m.Leave(context.Background()); err != nil {
		t.Fatal(err)
	}
	restored := m.Feed.Epoch()
	// As if the stop came before doneLeaving, and the file then came back
	// from a backup: the copy the reset made isn't the one on disk.
	m.wmu.Lock()
	st := m.loadLeft()
	st.Leaving, st.Reset = true, "the-copy-the-reset-made"
	m.saveLeft(st)
	m.wmu.Unlock()
	_ = m.Feed.Close()
	again := openManager(t, dir, "studio")
	again.Devices = &devices.Registry{Path: filepath.Join(dir, "devices.json"), Files: filestore.JSON{}}
	again.applyRemovals(context.Background())
	if again.Feed.Epoch() == restored {
		t.Error("a restored feed was kept")
	}
	if again.leaving() {
		t.Error("left.json still says leaving")
	}
}

// The same for a machine another member removed: a stop after its first
// machine was forgotten is finished at the next start, the feed emptied
// once.
func TestRemovedFinishedAfterAStop(t *testing.T) {
	dir := t.TempDir()
	m, garage := linkedWith(t, dir)
	before := m.Feed.Epoch()
	rm, err := garage.removal("studio", m.CA.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	m.leaveStop = func(s string) bool { return s == "first forgotten" }
	if _, err := m.takeMember(rm); err != nil {
		t.Fatal(err)
	}
	m.applyRemovals(context.Background())
	if len(m.List()) != 1 || m.Feed.Epoch() != before {
		t.Fatalf("the stop: linked with %d, feed emptied %v", len(m.List()), m.Feed.Epoch() != before)
	}
	_ = m.Feed.Close()
	again := openManager(t, dir, "studio")
	again.Devices = &devices.Registry{Path: filepath.Join(dir, "devices.json"), Files: filestore.JSON{}}
	again.applyRemovals(context.Background())
	emptied := again.Feed.Epoch()
	if len(again.List()) != 0 || emptied == before || again.leaving() {
		t.Errorf("after the start: linked with %v, emptied %v, leaving %v", again.List(), emptied != before, again.leaving())
	}
	again.applyRemovals(context.Background())
	if again.Feed.Epoch() != emptied {
		t.Error("emptied again")
	}
}

// A join that never finished (no certificate came back) is dropped once
// its 5 minutes are over, also after a restart lost the key it waited with.
func TestStaleJoinDropped(t *testing.T) {
	m := sealedNamed(t, "studio")
	m.Devices = &devices.Registry{Path: filepath.Join(m.Dir, "devices.json"), Files: filestore.JSON{}}
	garage := sealedNamed(t, "garage")
	base := time.Now()
	m.SetClock(func() time.Time { return base })
	if err := m.put(Machine{Name: "garage", CA: string(garage.CA.PEM), CAFingerprint: garage.CA.Fingerprint(), Joined: base}); err != nil {
		t.Fatal(err)
	}
	if err := m.Devices.AddNode("garage", access.Admin, "0garage", garage.CA.Fingerprint(), garage.CA.Fingerprint()); err != nil {
		t.Fatal(err)
	}
	m.dropStaleJoins()
	if _, ok := m.Get("garage"); !ok {
		t.Fatal("dropped within its 5 minutes")
	}
	m.SetClock(func() time.Time { return base.Add(JoinCodeTTL + time.Second) })
	m.dropStaleJoins()
	if _, ok := m.Get("garage"); ok {
		t.Error("still listed after its 5 minutes")
	}
	if _, ok := m.Devices.Get("garage"); ok {
		t.Error("its device stays")
	}
}
