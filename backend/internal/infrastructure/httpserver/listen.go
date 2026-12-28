package httpserver

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"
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
	NetMaxConns          = 512      // open connections in all; past it a new one is closed at once
	NetMaxConnsPerSource = 64       // open connections from one IPv4 address or IPv6 /64
	NetMaxHeaderBytes    = 16 << 10 // request line and headers
	NetMaxStreams        = 100      // HTTP/2 streams at once on one connection
	// A request without a certificate (pairing, joining) gets this long to
	// send its body and this long for its answer, and a body of at most
	// NetAnonBody bytes.
	NetAnonTimeout = 30 * time.Second
	NetAnonBody    = int64(1 << 20)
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
			_ = rc.SetReadDeadline(now.Add(NetAnonTimeout))
			_ = rc.SetWriteDeadline(now.Add(NetAnonTimeout))
			r.Body = http.MaxBytesReader(w, r.Body, NetAnonBody)
		}
		h.ServeHTTP(w, r)
	})
}

// limitConns closes, as soon as it is accepted, a connection past max in
// all or past perSource from one source (an IPv4 address, or an IPv6 /64,
// since one machine can use any address in its /64).
func limitConns(l net.Listener, max, perSource int) net.Listener {
	return &connLimit{Listener: l, max: max, per: perSource, open: map[string]int{}}
}

type connLimit struct {
	net.Listener
	max, per int
	mu       sync.Mutex
	all      int
	open     map[string]int
}

func (c *connLimit) Accept() (net.Conn, error) {
	for {
		conn, err := c.Listener.Accept()
		if err != nil {
			return nil, err
		}
		src := connSource(conn.RemoteAddr())
		c.mu.Lock()
		ok := c.all < c.max && c.open[src] < c.per
		if ok {
			c.all++
			c.open[src]++
		}
		c.mu.Unlock()
		if !ok {
			_ = conn.Close()
			continue
		}
		return &limitedConn{Conn: conn, release: func() { c.release(src) }}, nil
	}
}

func (c *connLimit) release(src string) {
	c.mu.Lock()
	c.all--
	if c.open[src]--; c.open[src] <= 0 {
		delete(c.open, src)
	}
	c.mu.Unlock()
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
	once    sync.Once
	release func()
}

func (c *limitedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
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
