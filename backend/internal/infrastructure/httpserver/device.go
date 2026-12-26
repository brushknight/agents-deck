package httpserver

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// ---- network listener: TLS 1.3, one client certificate per device ----------

// DeviceDeps is what the network listener needs from the deck, asked on
// every request.
type DeviceDeps struct {
	// Devices are the paired devices (nil: none is known).
	Devices *devices.Registry
	// Need is the scope a request needs (server.Need: the Need of the
	// route's command or query on the bus); Refused writes the audit line
	// of a request beyond the device's scope.
	Need    func(method, path string) access.Scope
	Refused func(d devices.Device, method, path string, need access.Scope)
	// Node answers /node/v1/ (another machine of the workspace), paired or
	// not.
	Node func(w http.ResponseWriter, r *http.Request, d devices.Device, paired bool)
	// Link serves GET /v1/link, a board's Deck Link session over Wi-Fi, and
	// Firmware GET /v1/firmware/{board}/{version}. nil: not served.
	Link     func(w http.ResponseWriter, r *http.Request, d devices.Device)
	Firmware func(w http.ResponseWriter, r *http.Request, d devices.Device)
	// Audited serves a call as the device that sent it (Audit.Audited).
	Audited func(by access.Caller, h http.Handler) http.Handler
}

// Device serves the API to paired devices. The TLS layer has already
// checked the certificate against the CA and the registry (TLSConfig);
// here the device's scope gates each request. A connection without a
// certificate may only pair (pair: POST /v1/pair with a one-time code).
// A request under way follows the registry too (watch): revoked, removed
// or given a lower scope, the device's stream ends and its connection
// closes within RecheckEvery.
func Device(routes, pair http.Handler, deps func() DeviceDeps) http.Handler {
	return secureHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dd := deps()
		d, ok := DeviceOf(r, dd.Devices)
		if ok && r.URL.Path != "/v1/link" {
			// Deck Link over Wi-Fi follows the registry itself (a board's
			// scope changes on the open session; revoked, it is cut).
			var stop func()
			r, stop = watch(r, d, func() *devices.Registry { return deps().Devices })
			defer stop()
		}
		if strings.HasPrefix(r.URL.Path, "/node/v1/") {
			dd.Node(w, r, d, ok)
			return
		}
		if !ok {
			if r.Method == http.MethodPost && r.URL.Path == "/v1/pair" {
				pair.ServeHTTP(w, r)
				return
			}
			time.Sleep(300 * time.Millisecond) // slow down probing
			httpapi.WriteError(w, http.StatusUnauthorized, "this device isn't paired: run `agentctl pair` on the Mac")
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/v1/") {
			httpapi.WriteError(w, http.StatusNotFound, "not found")
			return
		}
		if r.URL.Path == "/v1/link" && dd.Link != nil {
			// A board's Deck Link session over Wi-Fi: a transport, not an API
			// endpoint. Its commands go on the bus (BoardCall: scope, audit).
			dd.Devices.Seen(d.Name)
			dd.Link(w, r, d)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/v1/firmware/") && dd.Firmware != nil {
			// A board's firmware update (Deck Link FirmwareOffer): boards only.
			dd.Devices.Seen(d.Name)
			dd.Firmware(w, r, d)
			return
		}
		if need := dd.Need(r.Method, r.URL.Path); !d.Scope.Allows(need) {
			dd.Refused(d, r.Method, r.URL.Path, need)
			httpapi.WriteError(w, http.StatusForbidden, d.Name+" may "+string(d.Scope)+", this needs "+string(need)+": agentctl devices scope "+d.Name+" "+string(need))
			return
		}
		dd.Devices.Seen(d.Name)
		dd.Audited(d.Caller(), routes).ServeHTTP(w, r)
	}))
}

// RecheckEvery is how often a request under way on the network listener
// looks its device up again in the registry (watch).
var RecheckEvery = time.Second

type connKey struct{}

// DeviceConnContext keeps each connection in its requests' context
// (http.Server.ConnContext on the network listener), so watch can close
// the connection of a device that was cut off.
func DeviceConnContext(ctx context.Context, c net.Conn) context.Context {
	return context.WithValue(ctx, connKey{}, c)
}

// watch follows a request of device d, under way, against the registry
// every RecheckEvery: once the certificate no longer belongs to an active
// device (revoked, removed, its certificate replaced), or the device now
// holds less than the scope the request started with, the request's
// context ends (a stream stops) and its connection closes (nothing more is
// written to it, whatever the handler does). stop ends the watch when the
// request is done.
func watch(r *http.Request, d devices.Device, reg func() *devices.Registry) (*http.Request, func()) {
	ctx, cancel := context.WithCancel(r.Context())
	done := make(chan struct{})
	conn, _ := r.Context().Value(connKey{}).(net.Conn)
	every := RecheckEvery // read once, here: a test may change it later
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if now, ok := DeviceOf(r, reg()); ok && now.Name == d.Name && now.Scope.Allows(d.Scope) {
				continue
			}
			cancel()
			if conn != nil {
				_ = conn.Close()
			}
			return
		}
	}()
	return r.WithContext(ctx), func() { close(done); cancel() }
}

// DeviceOf is the active device whose verified certificate made this
// request.
func DeviceOf(r *http.Request, reg *devices.Registry) (devices.Device, bool) {
	if reg == nil || r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
		return devices.Device{}, false
	}
	return reg.ByCertSerial(pki.SerialHex(r.TLS.VerifiedChains[0][0]))
}

// TLSConfig: TLS 1.3 only; a client certificate is optional at the
// handshake (so a new device can pair) but must be signed by the deck's CA
// and belong to an active device in reg() when given; revoked devices fail
// the handshake.
func TLSConfig(cert tls.Certificate, ca *pki.CA, reg func() *devices.Registry) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS13,
		ClientAuth:   tls.VerifyClientCertIfGiven,
		ClientCAs:    ca.Pool(),
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.VerifiedChains) == 0 {
				return nil // no certificate: pairing only (Device)
			}
			if _, ok := reg().ByCertSerial(pki.SerialHex(cs.VerifiedChains[0][0])); !ok {
				return errors.New("device revoked or unknown")
			}
			return nil
		},
	}
}
