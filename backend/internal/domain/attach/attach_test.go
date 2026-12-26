package attach

import (
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

func TestNeed(t *testing.T) {
	if Need(View) != access.View || Need(Type) != access.Act {
		t.Fatalf("view needs %s, type needs %s", Need(View), Need(Type))
	}
	if m, ok := ParseMode(""); !ok || m != View {
		t.Fatal("no mode is view")
	}
	if _, ok := ParseMode("admin"); ok {
		t.Fatal("a mode that isn't one")
	}
}

func TestClampSize(t *testing.T) {
	for _, c := range []struct{ c, r, wc, wr int }{{0, 0, 80, 24}, {-1, 10, 80, 10}, {9000, 9000, MaxCols, MaxRows}, {100, 30, 100, 30}} {
		if gc, gr := ClampSize(c.c, c.r); gc != c.wc || gr != c.wr {
			t.Errorf("ClampSize(%d, %d) = %d, %d", c.c, c.r, gc, gr)
		}
	}
}

func TestBucket(t *testing.T) {
	t0 := time.Unix(1000, 0)
	b := NewBucket(10, 20)
	if !b.Take(20, t0) || b.Take(1, t0) {
		t.Fatal("a full bucket gives its burst, then nothing")
	}
	if !b.Take(5, t0.Add(500*time.Millisecond)) || b.Take(1, t0.Add(500*time.Millisecond)) {
		t.Fatal("half a second refills 5")
	}
	if !b.Take(20, t0.Add(time.Hour)) || b.Take(1, t0.Add(time.Hour)) {
		t.Fatal("never more than the burst")
	}
}

func TestMeter(t *testing.T) {
	t0 := time.Unix(1000, 0)
	m := ViewerMeter()
	if why := m.Frame(InputBurst, t0); why != "" {
		t.Fatalf("a burst: %q", why)
	}
	if why := m.Frame(1, t0); why != "typed too fast" {
		t.Fatalf("past the burst: %q", why)
	}
	o := OwnerMeter()
	for i := range FrameBurst {
		if why := o.Frame(0, t0); why != "" {
			t.Fatalf("frame %d: %q", i, why)
		}
	}
	if why := o.Frame(0, t0); why != "too many frames" {
		t.Fatalf("past the frame burst: %q", why)
	}
}

func TestFit(t *testing.T) {
	lines := []string{"one", "\x1b[31mred text\x1b[0m here", "\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\ after", "héllo wörld"}
	got := Fit(lines, 4, 3)
	want := []string{"\x1b[31mred \x1b[0m", "\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\\x1b[0m", "héll\x1b[0m"}
	if len(got) != 3 {
		t.Fatalf("rows: %q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d: %q, want %q", i, got[i], want[i])
		}
	}
	if Fit([]string{"ab"}, 4, 3)[0] != "ab" {
		t.Error("a short line stays as it is")
	}
	if Plain("\x1b[1;32mok\x1b[0m \x1b]0;title\a!") != "ok !" {
		t.Errorf("plain: %q", Plain("\x1b[1;32mok\x1b[0m \x1b]0;title\a!"))
	}
}
