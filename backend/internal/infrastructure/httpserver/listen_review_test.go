package httpserver

import (
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type rvConn struct {
	net.Conn
	addr   net.Addr
	closed atomic.Bool
}

func (c *rvConn) RemoteAddr() net.Addr { return c.addr }
func (c *rvConn) Close() error         { c.closed.Store(true); return nil }

type rvListener struct{ ch chan net.Conn }

func (l rvListener) Accept() (net.Conn, error) { return <-l.ch, nil }
func (l rvListener) Close() error              { return nil }
func (l rvListener) Addr() net.Addr            { return &net.TCPAddr{} }

func rvFrom(ip string, port int) *rvConn {
	return &rvConn{addr: &net.TCPAddr{IP: net.ParseIP(ip), Port: port}}
}

// Review #418, N1 (first round): 8 sources × 64 stalled handshakes; a
// paired device's new connection must still be accepted.
func TestReview418EightSourcesFillTheListener(t *testing.T) {
	l := rvListener{ch: make(chan net.Conn, 1)}
	lim := limitConns(l, NetMaxConns, NetMaxConnsPerSource)
	for s := 0; s < NetMaxConns/NetMaxConnsPerSource; s++ {
		for i := 0; i < NetMaxConnsPerSource; i++ {
			l.ch <- rvFrom(fmt.Sprintf("192.0.2.%d", 10+s), 40000+i)
			lim.Accept()
		}
	}
	device := rvFrom("192.0.2.200", 50000)
	l.ch <- device
	lim.Accept()
	if device.closed.Load() {
		t.Fatal("a paired device's new connection is closed at accept")
	}
}

// Review #418 recheck, N2: a slow board (an ESP32's TLS handshake takes a
// second or more) is still counted until its first request. A flood from 9
// addresses (each under its 64, so each new one evicts the oldest of all)
// that opens NetMaxConns connections within that time closes the board's
// connection mid-handshake: ~256 connections a second for a 2 s handshake,
// every time it tries. Want: past the total, evict from the source with
// the most connections, so a source with one connection is the last to go.
func TestReview418FloodEvictsASlowBoardMidHandshake(t *testing.T) {
	l := rvListener{ch: make(chan net.Conn, 1)}
	lim := limitConns(l, NetMaxConns, NetMaxConnsPerSource)
	board := rvFrom("192.0.2.200", 50000)
	l.ch <- board
	lim.Accept() // the handshake starts, slowly
	for i := 0; i < NetMaxConns; i++ {
		l.ch <- rvFrom(fmt.Sprintf("192.0.2.%d", 10+i%9), 40000+i)
		lim.Accept()
	}
	if board.closed.Load() {
		t.Fatalf("%d connections from 9 addresses closed the board's connection during its handshake", NetMaxConns)
	}
}

// Regression (review of #418): counting under concurrent accept, close, verify and
// eviction (run with -race); every connection ends uncounted, and every
// evicted one was closed.
func TestReview418CountingRace(t *testing.T) {
	l := rvListener{ch: make(chan net.Conn)}
	c := limitConns(l, 32, 8).(*connLimit)
	const n = 2000
	var wg sync.WaitGroup
	var fakes []*rvConn
	go func() {
		for i := 0; i < n; i++ {
			f := rvFrom(fmt.Sprintf("192.0.2.%d", i%11), 40000+i)
			fakes = append(fakes, f)
			l.ch <- f
		}
	}()
	for i := 0; i < n; i++ {
		conn, _ := c.Accept()
		wg.Add(1)
		go func(i int, conn net.Conn) {
			defer wg.Done()
			time.Sleep(time.Duration(i%5) * time.Microsecond)
			switch i % 3 {
			case 0:
				verified(conn)
				conn.Close()
			case 1:
				conn.Close()
			case 2:
				conn.Close()
				verified(conn)
			}
		}(i, conn)
	}
	wg.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.unverified.Len() != 0 || len(c.open) != 0 {
		t.Fatalf("after every connection closed: %d still counted, open %v", c.unverified.Len(), c.open)
	}
	for _, f := range fakes {
		if !f.closed.Load() {
			t.Fatal("a connection was never closed")
		}
	}
}
