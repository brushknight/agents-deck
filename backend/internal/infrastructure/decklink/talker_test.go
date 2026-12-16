//go:build darwin || linux

package decklink

import (
	"context"
	"errors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// openFull opens the pty's other end the way a port is opened (raw,
// blocking), with its output buffer already full: the board's receive side
// is dead, so the deck's next write blocks.
func openFull(path string) (io.ReadWriteCloser, error) {
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if err := makeRaw(fd); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	junk := make([]byte, 256)
	for {
		if _, err := syscall.Write(fd, junk); err != nil {
			if errors.Is(err, syscall.EAGAIN) {
				break
			}
			syscall.Close(fd)
			return nil, err
		}
	}
	if err := syscall.SetNonblock(fd, false); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

// A board that keeps saying Hello but never reads: closing a blocking port
// doesn't end the deck's write that got stuck. The Manager must not open
// the port again while that write is left, or each round leaves one more
// stuck write and open port, without end. Once the board reads, the port
// opens again.
func TestTalkerThatNeverReadsIsOpenedOnce(t *testing.T) {
	master, slave, err := openPTY()
	if err != nil {
		t.Skipf("no pty: %v", err)
	}
	defer master.Close()
	for _, v := range []struct {
		p   *time.Duration
		val time.Duration
	}{{&WriteTimeout, 100 * time.Millisecond}, {&tickEvery, 20 * time.Millisecond}, {&reopenAfter, 40 * time.Millisecond}} {
		old := *v.p
		*v.p = v.val
		t.Cleanup(func() { *v.p = old })
	}
	srv, _ := testDeck(t)
	var opens atomic.Int32
	m := &Manager{Deck: ServerDeck{srv},
		Ports:   func() []boardlink.PortConfig { return []boardlink.PortConfig{{Path: slave}} },
		Holders: func([]string) map[string]string { return map[string]string{} },
		Open: func(path string, _ int) (io.ReadWriteCloser, error) {
			opens.Add(1)
			return openFull(path)
		}}
	ctx, cancel := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() { m.Run(ctx); close(ran) }()
	var stopOnce sync.Once
	stop := func() { stopOnce.Do(func() { cancel(); <-ran }) }
	defer stop()

	// The board's send side: Hello every 20 ms.
	quiet := make(chan struct{})
	defer close(quiet)
	go func() {
		w, _ := Encode(hi("AA:BB:CC:00:11:22"))
		for {
			select {
			case <-quiet:
				return
			case <-time.After(20 * time.Millisecond):
				master.Write(w)
			}
		}
	}()

	state := func() string {
		for _, st := range m.Status() {
			if st.Path == slave {
				return st.State
			}
		}
		return ""
	}
	deadline := time.Now().Add(10 * time.Second)
	for state() != "waiting for the board to take bytes" {
		if time.Now().After(deadline) {
			t.Fatalf("state %q after %d opens", state(), opens.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond) // many ticks, and many reopens without the fix
	if n := opens.Load(); n != 1 {
		t.Fatalf("opened %d times while the deck's write was stuck", n)
	}

	// The board reads again: the stuck write returns, the port opens again.
	go io.Copy(io.Discard, master)
	for opens.Load() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("not opened again once the board read: state %q", state())
		}
		time.Sleep(5 * time.Millisecond)
	}
}
