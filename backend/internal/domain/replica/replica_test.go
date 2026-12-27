package replica

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
)

func ts(wall int64, logical uint32, node string) clock.Timestamp {
	return clock.Timestamp{Wall: wall, Logical: logical, Node: node}
}

func reg(key, value string, t clock.Timestamp) Entry {
	return Entry{Kind: Register, Collection: "project", Key: key, Stamp: t, Value: json.RawMessage(value)}
}

func add(elem string, t clock.Timestamp) Entry {
	return Entry{Kind: SetAdd, Collection: "project", Key: "p1/folders", Elem: elem, Stamp: t}
}

// mergeAll merges entries in order into an empty state, by ID.
func mergeAll(es ...Entry) map[ID]Entry {
	out := map[ID]Entry{}
	for _, e := range es {
		var have *Entry
		if h, ok := out[e.ID()]; ok {
			have = &h
		}
		m, _ := Merge(have, e)
		out[e.ID()] = m
	}
	return out
}

func same(t *testing.T, a, b map[ID]Entry) {
	t.Helper()
	if len(a) != len(b) {
		t.Fatalf("%d entries against %d", len(a), len(b))
	}
	for id, e := range a {
		f := b[id]
		if e.Stamp != f.Stamp || string(e.Value) != string(f.Value) || e.Deleted != f.Deleted || e.Removed != f.Removed {
			t.Fatalf("%v: %+v against %+v", id, e, f)
		}
	}
}

// Every order of the same entries, each one also twice, ends the same.
func TestMergeOrderFreeAndIdempotent(t *testing.T) {
	a1 := reg("p1/name", `"web"`, ts(100, 0, "studio"))
	b1 := reg("p1/name", `"site"`, ts(100, 0, "attic")) // same moment: the name breaks the tie
	a2 := Entry{Kind: Register, Collection: "project", Key: "p1/name", Stamp: ts(90, 3, "attic"), Deleted: true}
	x := add("studio:/src/web", ts(50, 0, "studio"))
	xRemoved := x
	xRemoved.Deleted, xRemoved.Removed = true, ts(120, 0, "attic")
	xRemovedLater := x
	xRemovedLater.Deleted, xRemovedLater.Removed = true, ts(130, 0, "studio")
	all := []Entry{a1, b1, a2, x, xRemoved, xRemovedLater}

	want := mergeAll(all...)
	if got := want[a1.ID()]; string(got.Value) != `"web"` {
		t.Fatalf("register: %s, want studio's (studio > attic at the same moment)", got.Value)
	}
	if got := want[x.ID()]; !got.Deleted || got.Removed != xRemovedLater.Removed {
		t.Fatalf("add: %+v, want deleted at the later removal", got)
	}
	perm(all, func(order []Entry) {
		same(t, want, mergeAll(order...))
		same(t, want, mergeAll(append(append([]Entry{}, order...), order...)...))
	})
}

func perm(es []Entry, f func([]Entry)) {
	var rec func(k int)
	rec = func(k int) {
		if k == len(es) {
			f(es)
			return
		}
		for i := k; i < len(es); i++ {
			es[k], es[i] = es[i], es[k]
			rec(k + 1)
			es[k], es[i] = es[i], es[k]
		}
	}
	rec(0)
}

func TestMergeReportsChange(t *testing.T) {
	old := reg("k", `1`, ts(10, 0, "a"))
	newer := reg("k", `2`, ts(11, 0, "a"))
	if _, ch := Merge(&newer, old); ch {
		t.Fatal("an older write changed a newer one")
	}
	if out, ch := Merge(&old, newer); !ch || string(out.Value) != `2` {
		t.Fatalf("a newer write: %s %v", out.Value, ch)
	}
	if _, ch := Merge(&newer, newer); ch {
		t.Fatal("the same entry twice changed something")
	}
}

// A remove takes out only the adds it saw: an add made at the same time
// elsewhere keeps the element in the set.
func TestAddWinsOverConcurrentRemove(t *testing.T) {
	first := add("studio:/src/web", ts(10, 0, "studio"))
	// attic removes the element, having seen only the first add...
	removed := Remove([]Entry{first}, first.Elem, ts(20, 0, "attic"))
	if len(removed) != 1 || !removed[0].Deleted {
		t.Fatalf("remove: %+v", removed)
	}
	// ...while studio adds it again, not having seen the remove.
	again := add("studio:/src/web", ts(15, 0, "studio"))
	state := mergeAll(first, again, removed[0])
	list := func() []Entry {
		var out []Entry
		for _, e := range state {
			out = append(out, e)
		}
		return out
	}
	if m := Members(list()); len(m) != 1 || m[0] != first.Elem {
		t.Fatalf("members %v: the add attic hadn't seen must win", m)
	}
	// Once a remove has seen both adds, the element is gone.
	for _, r := range Remove(list(), first.Elem, ts(30, 0, "attic")) {
		h := state[r.ID()]
		state[r.ID()], _ = Merge(&h, r)
	}
	if m := Members(list()); len(m) != 0 {
		t.Fatalf("members %v after a remove that saw every add", m)
	}
}

func TestMembersOrderAndDuplicates(t *testing.T) {
	adds := []Entry{add("b", ts(20, 0, "x")), add("a", ts(30, 0, "x")), add("b", ts(10, 0, "y"))}
	if m := Members(adds); strings.Join(m, ",") != "b,a" {
		t.Fatalf("members %v, want b,a (each once, by first add)", m)
	}
}

func TestCheck(t *testing.T) {
	good := []Entry{
		reg("k", `{"a":1}`, ts(1, 0, "a")),
		{Kind: Register, Collection: "c", Key: "k", Stamp: ts(1, 0, "a"), Deleted: true},
		add("e", ts(1, 0, "a")),
		{Kind: SetAdd, Collection: "c", Key: "k", Elem: "e", Stamp: ts(1, 0, "a"), Deleted: true, Removed: ts(2, 0, "b")},
	}
	for _, e := range good {
		if err := Check(e); err != nil {
			t.Errorf("%+v: %v", e, err)
		}
	}
	bad := []Entry{
		{Kind: "counter", Collection: "c", Key: "k", Stamp: ts(1, 0, "a")},
		{Kind: Register, Key: "k", Stamp: ts(1, 0, "a")},
		{Kind: Register, Collection: "c", Key: "k"},
		{Kind: Register, Collection: "c", Key: "k", Stamp: ts(1, 0, "a"), Value: json.RawMessage(`{`)},
		{Kind: Register, Collection: "c", Key: "k", Stamp: ts(1, 0, "a"), Value: json.RawMessage(`1`), Deleted: true},
		{Kind: Register, Collection: "c", Key: "k", Stamp: ts(1, 0, "a")}, // live, with no value
		{Kind: Register, Collection: "c", Key: "k", Elem: "e", Stamp: ts(1, 0, "a")},
		{Kind: Register, Collection: "c", Key: strings.Repeat("k", MaxName+1), Stamp: ts(1, 0, "a")},
		{Kind: Register, Collection: "c", Key: "k", Stamp: ts(1, 0, "a"), Value: json.RawMessage(`"` + strings.Repeat("v", MaxValue) + `"`)},
		{Kind: SetAdd, Collection: "c", Key: "k", Stamp: ts(1, 0, "a")},
		{Kind: SetAdd, Collection: "c", Key: "k", Elem: "e", Stamp: ts(1, 0, "a"), Deleted: true},
		{Kind: SetAdd, Collection: "c", Key: "k", Elem: "e", Stamp: ts(1, 0, "a"), Value: json.RawMessage(`1`)},
	}
	for _, e := range bad {
		if err := Check(e); !errors.Is(err, ErrBadEntry) {
			t.Errorf("%+v: %v, want ErrBadEntry", e, err)
		}
	}
}

func TestCollectable(t *testing.T) {
	now := time.UnixMilli(1_000_000_000_000)
	day := 24 * time.Hour
	old := Entry{Kind: Register, Collection: "c", Key: "k", Stamp: ts(now.Add(-31*day).UnixMilli(), 0, "a"), Deleted: true}
	young := old
	young.Stamp = ts(now.Add(-time.Hour).UnixMilli(), 0, "a")
	live := reg("k", `1`, old.Stamp)
	removedAdd := add("e", ts(now.Add(-40*day).UnixMilli(), 0, "a"))
	removedAdd.Deleted, removedAdd.Removed = true, ts(now.Add(-day).UnixMilli(), 0, "b")
	for _, c := range []struct {
		e    Entry
		seen bool
		want bool
	}{
		{old, true, true},
		{old, false, false},
		{young, true, false},
		{live, true, false},
		{removedAdd, true, false}, // an old add, removed only a day ago: the removal counts
	} {
		if got := Collectable(c.e, c.seen, now, TombstoneTTL); got != c.want {
			t.Errorf("%+v seen %v: %v, want %v", c.e, c.seen, got, c.want)
		}
	}
}

func TestEntryJSON(t *testing.T) {
	e := add("e", ts(5, 1, "a"))
	b, _ := json.Marshal(e)
	if strings.Contains(string(b), "removed") || strings.Contains(string(b), "value") {
		t.Fatalf("a live add carries empty fields: %s", b)
	}
	var back Entry
	if err := json.Unmarshal(b, &back); err != nil || back.ID() != e.ID() {
		t.Fatalf("round trip: %+v %v", back, err)
	}
}

func TestValueSizeCountsHTMLEscapesAsCharacters(t *testing.T) {
	for v, want := range map[string]int{
		`"<a>&"`:                6,
		`"\u003ca\u003e\u0026"`: 6,
		`"\u2028"`:              5, // three bytes of UTF-8, and the quotes
		`"\\u003c"`:             9, // an escaped backslash, then text: not shortened
		`"\"x"`:                 5,
	} {
		if got := ValueSize([]byte(v)); got != want {
			t.Errorf("%s: %d, want %d", v, got, want)
		}
	}
	escaped, _ := json.Marshal(strings.Repeat("<", MaxValue-2))
	if err := Check(Entry{Kind: Register, Collection: "c", Key: "k", Stamp: ts(1, 0, "a"), Value: escaped}); err != nil {
		t.Fatalf("a value at the limit, escaped: %v", err)
	}
}

// A ranked collection: the higher rank wins whatever the stamps, then the
// later stamp, still in any order and any number of times.
func TestRankedRegisters(t *testing.T) {
	RankBy("ranked", func(e Entry) int {
		if e.Deleted || strings.Contains(string(e.Value), "hand") {
			return 1
		}
		return 0
	})
	t.Cleanup(func() { delete(rankers, "ranked") })
	r := func(v string, t clock.Timestamp) Entry {
		return Entry{Kind: Register, Collection: "ranked", Key: "k", Stamp: t, Value: json.RawMessage(v)}
	}
	hand := r(`"hand at 1"`, ts(100, 0, "studio"))
	auto := r(`"auto at 3"`, ts(300, 0, "attic"))
	hand2 := r(`"hand at 2"`, ts(200, 0, "attic"))
	all := []Entry{hand, auto, hand2}
	want := mergeAll(all...)
	if got := want[hand.ID()]; string(got.Value) != `"hand at 2"` {
		t.Fatalf("got %s, want the later hand write over the later automatic one", got.Value)
	}
	perm(all, func(order []Entry) {
		same(t, want, mergeAll(order...))
		same(t, want, mergeAll(append(append([]Entry{}, order...), order...)...))
	})
}
