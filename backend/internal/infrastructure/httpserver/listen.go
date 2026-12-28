package httpserver

import (
	"container/list"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
)

// The three listeners:
//   - unix socket: hooks, CLI and the menu bar app (trusted by filesystem
//     permissions: only this user may open it);
//   - 127.0.0.1:7340: web UI + API, cookie session from a one-time login
//     code (Dashboard);
//   - network :7341: TLS 1.3 with a client certificate per paired device,
//     signed by the deck's own CA (Device, TLSConfig).

// LoopbackOnly refuses a dashboard address that isn't 127.0.0.1:<port>:
// the web UI and its API are loopback-only.
func LoopbackOnly(addr string) error {
	if addr == "" || !strings.HasPrefix(addr, "127.0.0.1:") {
		return errors.New("localAddr must be 127.0.0.1:<port> (the web UI is loopback-only)")
	}
	return nil
}

// ServeLocal serves the loopback dashboard until it fails or ctx ends.
func ServeLocal(ctx context.Context, addr string, h http.Handler) error {
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second}
	return serveUntil(ctx, srv, srv.ListenAndServe)
}

// ServeUnix serves the unix socket at path until it fails or ctx ends.
func ServeUnix(ctx context.Context, path string, h http.Handler) error {
	if len(path) >= paths.SocketMax {
		return fmt.Errorf("unix socket %s: the path is too long, and there is no folder only you can use for it ($XDG_RUNTIME_DIR, or a 0700 folder in the temp folder): set XDG_RUNTIME_DIR or a shorter AGENTSTERM_HOME", path)
	}
	// Whoever can write to its folder can put their own socket in its place.
	if err := paths.OwnDir(filepath.Dir(path), 0o022); err != nil {
		return fmt.Errorf("unix socket %s: not served from a folder others can write to: %w", path, err)
	}
	_ = os.Remove(path)
	l, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if err := restrictSocket(path); err != nil {
		l.Close()
		return err
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second}
	return serveUntil(ctx, srv, func() error { return srv.Serve(l) })
}

// ServeDevice runs the network listener until it fails or ctx ends.
func ServeDevice(ctx context.Context, addr string, cfg *tls.Config, h http.Handler) error {
	srv := deviceServer(addr, cfg, h)
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	l = limitConns(l, NetMaxConns, NetMaxConnsPerSource)
	return serveUntil(ctx, srv, func() error { return srv.ServeTLS(l, "", "") })
}

// The network listener's limits: it is the one listener anyone on the
// network can reach, and pairing and joining are served there before a
// caller has a certificate.
var (
	NetMaxConns          = 512      // open connections without a certificate yet; past it the oldest is closed
	NetMaxConnsPerSource = 64       // the same from one IPv4 address or IPv6 /64
	NetMaxHeaderBytes    = 16 << 10 // request line and headers
	NetMaxStreams        = 100      // HTTP/2 streams at once on one connection
	// A request without a certificate (pairing, joining) gets this long to
	// send its body and this long for its answer, and a body of at most
	// NetAnonBody bytes.
	NetAnonTimeout = 30 * time.Second
	NetAnonBody    = int64(1 << 20)
	// NetJoinTimeout is the answer's deadline for POST /node/v1/join: it can
	// wait behind a removal under way, which tells the other machines first.
	NetJoinTimeout = 2 * time.Minute
)

// deviceServer is the network listener's server.
func deviceServer(addr string, cfg *tls.Config, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           anonLimits(h),
		TLSConfig:         cfg,
		ConnContext:       DeviceConnContext, // a cut-off device's connections close (watch)
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    NetMaxHeaderBytes,
		HTTP2:             &http.HTTP2Config{MaxConcurrentStreams: NetMaxStreams},
		ErrorLog:          log.New(io.Discard, "", 0), // device reconnects produce TLS noise
	}
}

// anonLimits puts deadlines and a body limit on requests made without a
// certificate. A device's or machine's requests have none: their streams
// stay open for hours.
func anonLimits(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
			rc := http.NewResponseController(w)
			now := time.Now()
			write := NetAnonTimeout
			if r.URL.Path == "/node/v1/join" {
				write = NetJoinTimeout
			}
			_ = rc.SetReadDeadline(now.Add(NetAnonTimeout))
			_ = rc.SetWriteDeadline(now.Add(write))
			r.Body = http.MaxBytesReader(w, r.Body, NetAnonBody)
		} else if c, ok := r.Context().Value(connKey{}).(net.Conn); ok {
			verified(c) // a device or machine: its connection leaves the limits for ones without
		}
		h.ServeHTTP(w, r)
	})
}

// limitConns limits the connections that haven't shown a certificate yet
// (a handshake under way, pairing, joining): at most perSource from one
// source (an IPv4 address, or an IPv6 /64, since one machine can use any
// address in its /64) and max in all. Past either, the oldest such
// connection of that source, or (past max) of the source with the most
// open, is closed to make room: a new
// connection is never refused, so a flood of stalled handshakes can't
// keep a paired device out. Once a request on a connection comes with a
// verified certificate (verified), it no longer counts.
func limitConns(l net.Listener, max, perSource int) net.Listener {
	return &connLimit{Listener: l, max: max, per: perSource, unverified: list.New(), open: map[string]int{}}
}

type connLimit struct {
	net.Listener
	max, per   int
	mu         sync.Mutex
	unverified *list.List // *limitedConn, oldest first
	open       map[string]int
}

func (c *connLimit) Accept() (net.Conn, error) {
	conn, err := c.Listener.Accept()
	if err != nil {
		return nil, err
	}
	lc := &limitedConn{Conn: conn, src: connSource(conn.RemoteAddr()), lim: c}
	c.mu.Lock()
	var out *limitedConn
	if c.open[lc.src] >= c.per {
		for e := c.unverified.Front(); e != nil; e = e.Next() {
			if x := e.Value.(*limitedConn); x.src == lc.src {
				out = x
				break
			}
		}
	} else if c.unverified.Len() >= c.max {
		// Fair share: the oldest of the source with the most open goes, so
		// a flood from many sources pushes out its own connections, not a
		// slow board's handshake.
		most := ""
		for src, n := range c.open {
			if n > c.open[most] || (n == c.open[most] && src < most) {
				most = src
			}
		}
		for e := c.unverified.Front(); e != nil; e = e.Next() {
			if x := e.Value.(*limitedConn); x.src == most {
				out = x
				break
			}
		}
	}
	if out != nil {
		c.dropLocked(out)
	}
	lc.elem = c.unverified.PushBack(lc)
	c.open[lc.src]++
	c.mu.Unlock()
	if out != nil {
		_ = out.Conn.Close()
	}
	return lc, nil
}

// dropLocked stops counting x (verified, closed or pushed out).
func (c *connLimit) dropLocked(x *limitedConn) {
	if x.elem == nil {
		return
	}
	c.unverified.Remove(x.elem)
	x.elem = nil
	if c.open[x.src]--; c.open[x.src] <= 0 {
		delete(c.open, x.src)
	}
}

// connSource is the source a connection counts against.
func connSource(a net.Addr) string {
	ap, err := netip.ParseAddrPort(a.String())
	if err != nil {
		return a.String()
	}
	ip := ap.Addr().Unmap().WithZone("")
	if ip.Is4() {
		return ip.String()
	}
	p, _ := ip.Prefix(64)
	return p.String()
}

type limitedConn struct {
	net.Conn
	src  string
	lim  *connLimit
	elem *list.Element // under lim.mu; nil once it no longer counts
	done atomic.Bool   // verified or closed
}

func (c *limitedConn) Close() error {
	c.stopCounting()
	return c.Conn.Close()
}

func (c *limitedConn) stopCounting() {
	if c.done.Swap(true) {
		return
	}
	c.lim.mu.Lock()
	c.lim.dropLocked(c)
	c.lim.mu.Unlock()
}

// verified: a request on conn (the connection in a request's context, a
// *tls.Conn on the network listener) came with a verified certificate, so
// conn no longer counts against the limits for connections without one.
func verified(conn net.Conn) {
	if tc, ok := conn.(*tls.Conn); ok {
		conn = tc.NetConn()
	}
	if lc, ok := conn.(*limitedConn); ok {
		lc.stopCounting()
	}
}

// serveUntil runs serve until it fails or ctx ends. Then srv shuts down:
// it stops taking connections, and requests under way (their contexts end
// with ctx, so streams close) get up to shutdownWait to finish.
func serveUntil(ctx context.Context, srv *http.Server, serve func() error) error {
	srv.BaseContext = func(net.Listener) context.Context { return ctx }
	errc := make(chan error, 1)
	go func() { errc <- serve() }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), shutdownWait)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		srv.Close() // still busy: cut what's left
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// shutdownWait is how long a stop waits for requests under way.
const shutdownWait = 5 * time.Second
