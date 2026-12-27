package feeddb_test

import (
	"errors"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
)

// Two machines each used alone for months, each with a collected
// tombstone. They meet: each takes the other's batch in at once, nothing
// waits on the other's copy, and both end up with both projects.
func TestTwoMachinesWithCollectedTombstonesConverge(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	for _, m := range []*machine{a, b} {
		must(t, m.f.Put("project", m.name, m.name))
		must(t, m.f.Delete("setting", "tmp-"+m.name))
		m.w.step(31 * 24 * time.Hour)
		if n, _ := m.f.Collect(nil); n != 1 {
			t.Fatalf("%s collected %d", m.name, n)
		}
	}
	for _, p := range [][2]*machine{{a, b}, {b, a}} {
		from, to := p[0], p[1]
		nb, err := from.f.Next(to.name)
		must(t, err)
		have, err := to.f.Apply(from.name, nb)
		if err != nil {
			t.Fatalf("%s refused %s's first batch: %v", to.name, from.name, err)
		}
		must(t, from.f.Ack(to.name, nb.Epoch, have))
	}
	for _, m := range []*machine{a, b} {
		got := list(t, m, "project")
		if len(got) != 2 {
			t.Fatalf("%s has %v, want both projects", m.name, got)
		}
	}
}

// An OnReset hook writes back; the write would tell OnChange while Reset
// still keeps readers out, and a listener that reads (a screen redrawing)
// would wait for ever. The hook's change is told once, after.
func TestOnChangeListenerThatReadsDoesNotBlockReset(t *testing.T) {
	a := newMachine(t, "studio")
	must(t, a.f.Put("project", "p", "web"))
	var told [][]string
	a.f.OnChange(func(c []string) {
		_, _ = a.f.List("project")
		told = append(told, c)
	})
	a.f.OnReset(func(feed.ResetReason) { _ = a.f.Put("project", "p", "web") })
	done := make(chan error, 1)
	go func() { done <- a.f.Reset(feed.ResetLeft) }()
	select {
	case err := <-done:
		must(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("Reset deadlocked: an OnChange listener that reads waits on the gate Reset holds")
	}
	if len(told) != 1 || told[0] != nil {
		t.Fatalf("OnChange was told %v, want once, with no collections (everything)", told)
	}
	if _, ok := list(t, a, "project")["p"]; !ok {
		t.Fatal("the OnReset hook's write is missing")
	}
}

// within runs fn and fails if it doesn't return in time: a misused hook
// must fail, not hang.
func within(t *testing.T, fn func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("deadlocked")
		return nil
	}
}

// Reading from an OnReset hook returns ErrInResetHook instead of waiting
// for ever on the readers Reset keeps out.
func TestReadInOnResetHookIsRefused(t *testing.T) {
	a := newMachine(t, "studio")
	must(t, a.f.Put("project", "p", "web"))
	var errs []error
	a.f.OnReset(func(feed.ResetReason) {
		var v string
		_, err := a.f.Get("project", "p", &v)
		errs = append(errs, err)
		_, err = a.f.List("project")
		errs = append(errs, err)
		_, err = a.f.Members("agents", "web")
		errs = append(errs, err)
	})
	must(t, within(t, func() error { return a.f.Reset(feed.ResetLeft) }))
	if len(errs) != 3 {
		t.Fatalf("hook ran %d reads", len(errs))
	}
	for i, err := range errs {
		if !errors.Is(err, feed.ErrInResetHook) {
			t.Fatalf("read %d in an OnReset hook: %v, want ErrInResetHook", i, err)
		}
	}
	if _, err := a.f.List("project"); err != nil {
		t.Fatalf("a read after Reset: %v", err)
	}
}

// Writing from an OnBeforeReset hook returns ErrInResetHook instead of
// waiting for ever on the writes Reset keeps out; reading there works.
func TestWriteInOnBeforeResetHookIsRefused(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	must(t, a.f.Put("project", "p", "web"))
	must(t, a.f.Add("agents", "web", "one"))
	nb, err := b.f.Next("studio")
	must(t, err)
	var errs []error
	var read map[string]string
	a.f.OnBeforeReset(func(feed.ResetReason) {
		read = list(t, a, "project")
		errs = append(errs,
			a.f.Put("project", "q", "api"),
			a.f.Delete("project", "p"),
			a.f.Add("agents", "web", "two"),
			a.f.Remove("agents", "web", "one"),
			a.f.Forget("attic"))
		_, err := a.f.Apply("attic", nb)
		errs = append(errs, err)
		_, err = a.f.Collect(nil)
		errs = append(errs, err)
	})
	must(t, within(t, func() error { return a.f.Reset(feed.ResetLeft) }))
	if read["p"] == "" {
		t.Fatalf("an OnBeforeReset hook couldn't read: %v", read)
	}
	for i, err := range errs {
		if !errors.Is(err, feed.ErrInResetHook) {
			t.Fatalf("change %d in an OnBeforeReset hook: %v, want ErrInResetHook", i, err)
		}
	}
	must(t, a.f.Put("project", "q", "api"))
}

// Reset from a reset hook returns ErrInResetHook instead of waiting for
// itself.
func TestResetInResetHookIsRefused(t *testing.T) {
	a := newMachine(t, "studio")
	var before, after error
	a.f.OnBeforeReset(func(feed.ResetReason) { before = a.f.Reset(feed.ResetLeft) })
	a.f.OnReset(func(feed.ResetReason) { after = a.f.Reset(feed.ResetLeft) })
	must(t, within(t, func() error { return a.f.Reset(feed.ResetLeft) }))
	if !errors.Is(before, feed.ErrInResetHook) || !errors.Is(after, feed.ErrInResetHook) {
		t.Fatalf("Reset in hooks: before %v, after %v, want ErrInResetHook", before, after)
	}
}
