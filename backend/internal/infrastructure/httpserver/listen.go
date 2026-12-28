package httpserver

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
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
	return serveUntil(ctx, srv, func() error { return srv.ListenAndServeTLS("", "") })
}

// deviceServer is the network listener's server.
func deviceServer(addr string, cfg *tls.Config, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		TLSConfig:         cfg,
		ConnContext:       DeviceConnContext, // a cut-off device's connections close (watch)
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          log.New(io.Discard, "", 0), // device reconnects produce TLS noise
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
