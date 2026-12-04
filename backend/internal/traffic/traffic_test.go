package traffic

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func testLog(t *testing.T, dir string, days int) (*Log, *clock) {
	c := &clock{t: time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)} // a fake clock
	l := Open(dir, func() int { return days })
	l.now = c.now
	return l, c
}

func TestRingAndPairs(t *testing.T) {
	l, c := testLog(t, "", 90)
	for i := range RingSize + 20 {
		l.Add(Event{From: "lead01", To: "eng001", Kind: KindPrompt, Via: ViaMCP})
		if i == 0 {
			c.t = c.t.Add(2 * time.Hour) // the first one is older than an hour
		}
	}
	l.Add(Event{From: "web", To: "eng001", Kind: KindAnswer, Via: ViaWeb})
	if r := l.Recent(); len(r) != RingSize || r[len(r)-1].Kind != KindAnswer {
		t.Fatalf("ring: %d, last %+v", len(r), r[len(r)-1])
	}
	p := l.Pairs()
	if len(p) != 2 || p[0].From != "lead01" || p[0].Count1h != RingSize+19 || p[1].Count1h != 1 || !p[1].Last.Equal(c.t) {
		t.Fatalf("pairs: %+v", p)
	}
	// A day later the pairs are gone; the ring still has the last events.
	c.t = c.t.Add(25 * time.Hour)
	if p := l.Pairs(); len(p) != 0 {
		t.Errorf("pairs after a day: %+v", p)
	}
	if len(l.Recent()) != RingSize {
		t.Error("the ring emptied")
	}
}

func TestSubscribe(t *testing.T) {
	l, _ := testLog(t, "", 90)
	ch, stop := l.Subscribe()
	l.Add(Event{From: "a1", To: "b2", Kind: KindInterrupt, Via: ViaDevice})
	select {
	case e := <-ch:
		if e.To != "b2" || e.At.IsZero() {
			t.Errorf("event: %+v", e)
		}
	default:
		t.Fatal("no event")
	}
	stop()
	l.Add(Event{From: "a1", To: "b2", Kind: KindInterrupt})
	select {
	case e := <-ch:
		t.Errorf("after stop: %+v", e)
	default:
	}
}

func TestDayFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "traffic")
	l, c := testLog(t, dir, 3)
	l.Add(Event{From: "a1", To: "b2", Kind: KindPrompt, Via: ViaMCP, Machine: "attic"})
	c.t = c.t.Add(24 * time.Hour)
	l.Add(Event{From: "web", To: "b2", Kind: KindCancel, Via: ViaWeb})
	day1 := filepath.Join(dir, "2026-03-04.jsonl")
	fi, err := os.Stat(day1)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	f, _ := os.Open(day1)
	sc := bufio.NewScanner(f)
	var lines []map[string]any
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, m)
	}
	f.Close()
	if len(lines) != 1 || lines[0]["from"] != "a1" || lines[0]["machine"] != "attic" || lines[0]["via"] != "mcp" {
		t.Fatalf("day file: %v", lines)
	}
	for k := range lines[0] {
		switch k {
		case "at", "from", "to", "kind", "via", "machine":
		default:
			t.Errorf("a day file line has %q", k)
		}
	}
	// Pruning keeps the last 3 days (today counts), and only day files.
	for _, name := range []string{"2026-02-28.jsonl", "2026-03-02.jsonl", "2026-03-03.jsonl", "notes.txt", "x.jsonl"} {
		_ = os.WriteFile(filepath.Join(dir, name), []byte("{}\n"), 0o600)
	}
	l.Prune() // today is 2026-03-05
	for name, keep := range map[string]bool{"2026-02-28.jsonl": false, "2026-03-02.jsonl": false, "2026-03-03.jsonl": true,
		"2026-03-04.jsonl": true, "2026-03-05.jsonl": true, "notes.txt": true, "x.jsonl": true} {
		if _, err := os.Stat(filepath.Join(dir, name)); (err == nil) != keep {
			t.Errorf("%s: kept %v, want %v", name, err == nil, keep)
		}
	}
}

func TestMemoryOnly(t *testing.T) {
	l, _ := testLog(t, "", 90)
	l.Add(Event{From: "a1", To: "b2", Kind: KindPrompt})
	l.Prune() // nothing to do, and no panic
	if len(l.Recent()) != 1 {
		t.Error("memory only keeps the live part")
	}
}
