package server

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/certs"
	devicesvc "github.com/brushknight/agents-deck/backend/internal/application/services/device"
	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/device"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
	"github.com/brushknight/agents-deck/backend/internal/pki"
)

// ---- network listener: TLS 1.3, one client certificate per device ----------

// NeedScope is the scope an API request needs: reading is view; acting on an
// agent is act; stopping, restarting or adding agents, and changing links,
// ranks and projects (the agent map), is admin. A change it doesn't know
// needs admin: a new route gets act only by being listed here.
func NeedScope(method, path string) devices.Scope {
	if method == http.MethodGet {
		if path == "/v1/live" {
			return devices.Admin // lists sessions outside the deck, to add them
		}
		return devices.View
	}
	switch {
	case strings.HasSuffix(path, "/dismiss"), strings.HasSuffix(path, "/resume"), strings.HasSuffix(path, "/handoff"),
		path == "/v1/restore", strings.HasPrefix(path, "/v1/live/"), strings.HasPrefix(path, "/v1/links/"),
		strings.HasPrefix(path, "/v1/agents/") && (strings.HasSuffix(path, "/rank") || strings.HasSuffix(path, "/project")):
		return devices.Admin
	}
	if actRoutes[method+" "+path] {
		return devices.Act
	}
	if rest, ok := strings.CutPrefix(path, "/v1/agents/"); ok {
		switch parts := strings.Split(rest, "/"); {
		case parts[0] == "":
		case len(parts) == 2 && method == http.MethodPost && agentActs[parts[1]],
			len(parts) == 3 && method == http.MethodPost && parts[1] == "pet" && parts[2] == "hatch",
			len(parts) == 4 && method == http.MethodPost && parts[1] == "queue" && parts[3] == "cancel" && parts[2] != "":
			return devices.Act
		}
	}
	return devices.Admin
}

// actRoutes and agentActs are the changes act covers: the deck's own
// layout, and what you do with an agent (POST /v1/agents/{id}/<verb>).
var (
	actRoutes = map[string]bool{
		"PUT /v1/map/positions": true, "POST /v1/stash": true, "POST /v1/magic/view": true,
		"POST /v1/order": true, "POST /v1/hats": true,
	}
	agentActs = map[string]bool{
		"answer": true, "prompt": true, "focus": true, "interrupt": true, "move": true, "attention": true, "hat": true,
	}
)

type deviceKey struct{}

// DeviceHandler serves the API to paired devices. The TLS layer has already
// checked the certificate against the CA and the registry (TLSConfig); here
// the device's scope gates each request. A connection without a certificate
// may only pair (POST /v1/pair with a one-time code).
func (s *Server) DeviceHandler() http.Handler {
	routes := s.api()
	pair := httpserver.Pair(httpserver.Pairing{Pair: func(code, csr string) (devicesvc.Paired, error) { return s.devices().Pair(code, csr) },
		CA: func() []byte { return s.CA.PEM }})
	return secureHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d, ok := s.deviceOf(r)
		if strings.HasPrefix(r.URL.Path, "/node/v1/") {
			s.serveNode(w, r, d, ok)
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
		if r.URL.Path == "/v1/link" && s.DeviceLink != nil {
			// A board's Deck Link session over Wi-Fi: a transport, not an API
			// endpoint. Its commands go on the bus (BoardCall: scope, audit).
			s.Devices.Seen(d.Name)
			s.DeviceLink(w, r, d)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/v1/firmware/") && s.DeviceFirmware != nil {
			// A board's firmware update (Deck Link FirmwareOffer): boards only.
			s.Devices.Seen(d.Name)
			s.DeviceFirmware(w, r, d)
			return
		}
		if need := NeedScope(r.Method, r.URL.Path); !d.Scope.Allows(need) {
			s.auditRefused(d, r.Method, r.URL.Path, need)
			httpapi.WriteError(w, http.StatusForbidden, d.Name+" may "+string(d.Scope)+", this needs "+string(need)+": agentctl devices scope "+d.Name+" "+string(need))
			return
		}
		s.Devices.Seen(d.Name)
		s.audited(deviceCaller(d), routes).ServeHTTP(w, r)
	}))
}

// deviceOf is the active device whose verified certificate made this request.
func (s *Server) deviceOf(r *http.Request) (devices.Device, bool) {
	if s.Devices == nil || r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
		return devices.Device{}, false
	}
	return s.Devices.ByCertSerial(pki.SerialHex(r.TLS.VerifiedChains[0][0]))
}

// TLSConfig: TLS 1.3 only; a client certificate is optional at the handshake
// (so a new device can pair) but must be signed by the deck's CA and belong
// to an active device when given; revoked devices fail the handshake.
func (s *Server) TLSConfig(cert tls.Certificate) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS13,
		ClientAuth:   tls.VerifyClientCertIfGiven,
		ClientCAs:    s.CA.Pool(),
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.VerifiedChains) == 0 {
				return nil // no certificate: pairing only (DeviceHandler)
			}
			if _, ok := s.Devices.ByCertSerial(pki.SerialHex(cs.VerifiedChains[0][0])); !ok {
				return errors.New("device revoked or unknown")
			}
			return nil
		},
	}
}

// ServeDevice runs the network listener until it fails or ctx ends.
func ServeDevice(ctx context.Context, addr string, cfg *tls.Config, h http.Handler) error {
	srv := &http.Server{
		Addr:              addr,
		Handler:           h,
		TLSConfig:         cfg,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          log.New(io.Discard, "", 0), // device reconnects produce TLS noise
	}
	return serveUntil(ctx, srv, func() error { return srv.ListenAndServeTLS("", "") })
}

// ---- audit -------------------------------------------------------------------

// auditRefused writes the audit line for a request beyond d's scope on the
// network listener, reads included (a Deck Link board's, an MCP token's and
// another machine's refusals have the same words): a caller probing for
// more than it may do leaves a trace.
func (s *Server) auditRefused(d devices.Device, method, path string, need devices.Scope) {
	s.Audit.Log(devices.AuditEntry{Device: deviceCaller(d).String(), Action: method + " " + path, Status: http.StatusForbidden,
		Detail: "refused: " + string(d.Scope) + ", needs " + string(need)})
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(c int) { w.code = c; w.ResponseWriter.WriteHeader(c) }
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// audited logs every request that changes something, under by: the caller
// the listener checked (commands.go). The bus leaves a command's audit line
// and traffic to it, with the HTTP status.
func (s *Server) audited(by access.Caller, h http.Handler) http.Handler {
	who := by.String()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = withChecked(r, by) // the stash and the bus know who asks (stash.go)
		if !s.logsCall(r.Method) {
			h.ServeHTTP(w, r)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), auditedKey{}, true))
		sw := &statusWriter{ResponseWriter: w, code: http.StatusOK}
		r, note := httpapi.WithNote(r) // a handler may add a detail (queue.go)
		h.ServeHTTP(sw, r)
		s.logCall(who, r.Method, r.URL.Path, sw.code, *note)
	})
}

// logsCall: a call with this method gets an audit line and traffic (it
// may change something, and the service keeps either).
func (s *Server) logsCall(method string) bool {
	return method != http.MethodGet && (s.Audit != nil || s.Traffic != nil)
}

// logCall writes the audit line of a call that changes something, and
// records its traffic once it has succeeded.
func (s *Server) logCall(who, method, path string, code int, note string) {
	if s.Audit != nil {
		s.Audit.Log(devices.AuditEntry{Device: who, Action: method + " " + path, Status: code, Detail: note})
	}
	s.trafficAfter(who, method, path, code) // traffic.go
}

// Bundle is what a provisioned device needs to connect (POST
// /local/devices/provision, served by the HTTP adapter's /local routes).
type Bundle = httpserver.Bundle

// ---- Deck Link boards: Wi-Fi certificates and credentials --------------------

// PairBoard issues an approved serial board its client certificate from a
// CSR (DER or PEM) for its own key, and records it on the board's entry: the
// same name, scope, revocation and audit log over Wi-Fi as over USB. It
// returns the certificate (DER) and its serial, or an HTTP status and error.
func (s *Server) PairBoard(d devices.Device, csr []byte) (cert []byte, serial string, code int, err error) {
	c, err := s.devices().PairBoard(d, csr)
	if err != nil {
		return nil, "", httpapi.DeviceStatusOf(err), err
	}
	return c.DER, c.Serial, http.StatusOK, nil
}

// devices is the device service over the server's registry, tokens and CA.
func (s *Server) devices() *devicesvc.Service {
	var ca certs.Issuer
	if s.CA != nil {
		ca = pki.Issuer{CA: s.CA}
	}
	var changed func()
	if s.Store != nil {
		changed = s.Store.Touch // the devices list on the web dashboard
	}
	return devicesvc.NewService(devicesvc.Deps{Devices: s.Devices, Tokens: s.Tokens, CA: ca, Audit: s.Audit,
		Changed: changed, NewCode: func() string { return RandomToken()[:20] }, Now: time.Now})
}

// CheckWifi is device.CheckWifi.
func CheckWifi(ssid, password string) error { return device.CheckWifi(ssid, password) }
