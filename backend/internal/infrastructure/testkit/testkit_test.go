package testkit

import (
	"log"
	"strings"
	"testing"
	"time"
)

func TestEventuallyReturnsOnceItHolds(t *testing.T) {
	n := 0
	start := time.Now()
	Eventually(t, "the third ask", time.Minute, func() bool { n++; return n == 3 })
	if n != 3 || time.Since(start) > 10*time.Second {
		t.Fatalf("asked %d times in %s", n, time.Since(start))
	}
}

type fatalT struct {
	testing.TB
	failed string
}

func (f *fatalT) Helper()                        {}
func (f *fatalT) Fatalf(format string, a ...any) { f.failed = format }

func TestEventuallyFailsAfterWithin(t *testing.T) {
	f := &fatalT{TB: t}
	Eventually(f, "never", 30*time.Millisecond, func() bool { return f.failed != "" })
	if f.failed == "" {
		t.Fatal("didn't fail")
	}
}

func TestClock(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	c := NewClock(t0)
	c.Add(time.Minute)
	if !c.Now().Equal(t0.Add(time.Minute)) {
		t.Fatalf("after Add: %v", c.Now())
	}
	c.Set(t0)
	if !c.Now().Equal(t0) {
		t.Fatalf("after Set: %v", c.Now())
	}
}

func TestCaptureLog(t *testing.T) {
	logged := CaptureLog(t)
	log.Printf("node: %s", "hello")
	if got := logged(); !strings.Contains(got, "node: hello") || strings.Contains(got, "2026/") {
		t.Fatalf("logged %q", got)
	}
}

// CaptureLog in a parallel test fails at once instead of mixing two tests'
// lines and putting back a dead buffer.
func TestCaptureLogRefusesAParallelTest(t *testing.T) {
	orig := log.Writer()
	t.Run("group", func(t *testing.T) {
		t.Run("parallel", func(t *testing.T) {
			t.Parallel()
			defer func() {
				if recover() == nil {
					t.Error("CaptureLog took the log in a parallel test")
				}
			}()
			CaptureLog(t)
		})
	})
	if log.Writer() != orig {
		t.Error("the standard logger was not put back")
	}
}
