package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/certs"
	devicesvc "github.com/brushknight/agents-deck/backend/internal/application/services/device"
	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/device"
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
	api := s.api()
	return secureHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d, ok := s.deviceOf(r)
		if strings.HasPrefix(r.URL.Path, "/node/v1/") {
			s.serveNode(w, r, d, ok)
			return
		}
		if !ok {
			if r.Method == http.MethodPost && r.URL.Path == "/v1/pair" {
				s.pair(w, r)
				return
			}
			time.Sleep(300 * time.Millisecond) // slow down probing
			writeErr(w, http.StatusUnauthorized, "this device isn't paired: run `agentctl pair` on the Mac")
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/v1/") {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		if r.URL.Path == "/v1/link" && s.DeviceLink != nil {
			// A board's Deck Link session over Wi-Fi: a transport, not an API
			// endpoint. Its commands go through Dispatch (scope, audit).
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
			writeErr(w, http.StatusForbidden, d.Name+" may "+string(d.Scope)+", this needs "+string(need)+": agentctl devices scope "+d.Name+" "+string(need))
			return
		}
		s.Devices.Seen(d.Name)
		s.audited(deviceCaller(d), api).ServeHTTP(w, r)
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

// pair: POST /v1/pair {"code", "csr"} → {"name", "cert", "ca"}. The code
// (from `agentctl pair <name>`, 2 minutes, single use) names the device and
// its scope; the request's key becomes the device's.
func (s *Server) pair(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code string `json:"code"`
		CSR  string `json:"csr"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16384)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json")
		return
	}
	p, err := s.devices().Pair(body.Code, body.CSR)
	switch {
	case errors.Is(err, apperrors.ErrBadPairingCode):
		time.Sleep(300 * time.Millisecond)
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	case err != nil:
		writeErr(w, deviceStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": p.Name, "cert": string(p.Cert.PEM), "ca": string(s.CA.PEM)})
}

// Dispatch runs one API request for a device that isn't on the network
// listener (a Deck Link board): the same scope check, handlers and audit log.
// It returns the status code and the response body.
func (s *Server) Dispatch(d devices.Device, method, path string, body []byte) (int, []byte) {
	// The scope is read from the path as the API's mux will match it:
	// decoded, without its query. Read from the string as given, an encoded
	// letter ("ran%6B") or a query ("/v1/live?x=1") changed the scope a
	// route needs, but not the route.
	u, err := url.ParseRequestURI(path)
	if err != nil {
		b, _ := json.Marshal(map[string]string{"error": "bad path"})
		return http.StatusBadRequest, b
	}
	if need := NeedScope(method, u.Path); !d.Scope.Allows(need) {
		s.auditRefused(d, method, u.Path, need)
		b, _ := json.Marshal(map[string]string{"error": d.Name + " may " + string(d.Scope) + ", this needs " + string(need)})
		return http.StatusForbidden, b
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	// The request has no client to end it, so a command waits for a held
	// agent no longer than dispatchWait.
	r = r.WithContext(bus.WithLockWait(r.Context(), dispatchWait))
	w := httptest.NewRecorder()
	s.audited(deviceCaller(d), s.sharedAPI()).ServeHTTP(w, r)
	if s.Devices != nil {
		s.Devices.Seen(d.Name)
	}
	return w.Code, w.Body.Bytes()
}

// ---- audit -------------------------------------------------------------------

// auditRefused writes the audit line for a request beyond d's scope, on the
// network listener and through Dispatch alike, reads included: a board, a
// token or a machine probing for more than it may do leaves a trace.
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
		if r.Method == http.MethodGet || s.Audit == nil && s.Traffic == nil {
			h.ServeHTTP(w, r)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), auditedKey{}, true))
		sw := &statusWriter{ResponseWriter: w, code: http.StatusOK}
		r, note := withNote(r) // a handler may add a detail (queue.go)
		h.ServeHTTP(sw, r)
		s.logCall(who, r.Method, r.URL.Path, sw.code, *note)
	})
}

// logCall writes the audit line of a call that changes something, and
// records its traffic once it has succeeded.
func (s *Server) logCall(who, method, path string, code int, note string) {
	if s.Audit != nil {
		s.Audit.Log(devices.AuditEntry{Device: who, Action: method + " " + path, Status: code, Detail: note})
	}
	s.trafficAfter(who, method, path, code) // traffic.go
}

// ---- device management on the unix socket (agentctl devices / pair) ----------

// Bundle is what a provisioned device needs to connect: where, whom to trust,
// and its own certificate and key.
type Bundle struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	CA          string `json:"ca"`          // PEM: the deck's CA
	Fingerprint string `json:"fingerprint"` // the listener's certificate, for hosts its names don't cover
	Cert        string `json:"cert"`        // PEM: the device's certificate
	Key         string `json:"key"`         // PEM: the device's private key
}

func (s *Server) localDevices(mux *http.ServeMux) {
	ready := func(w http.ResponseWriter) bool {
		if s.Devices == nil || s.CA == nil {
			writeErr(w, http.StatusServiceUnavailable, "the network listener is off (deviceAddr in config.json)")
			return false
		}
		return true
	}
	mux.HandleFunc("GET /local/devices", func(w http.ResponseWriter, r *http.Request) {
		if !ready(w) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"devices": s.Devices.List(), "ca": s.CA.Fingerprint(), "url": s.DeviceURL,
			"autoApprove": s.Devices.Settings().AutoApprove})
	})
	// Approving boards plugged in over USB by themselves: on or off, and the scope they get.
	mux.HandleFunc("POST /local/devices/auto-approve", func(w http.ResponseWriter, r *http.Request) {
		if s.Devices == nil {
			writeErr(w, http.StatusServiceUnavailable, "no device registry")
			return
		}
		var b struct {
			USB   *bool  `json:"usb"`
			Scope string `json:"scope"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&b); err != nil || b.USB == nil {
			writeErr(w, http.StatusBadRequest, `body must be {"usb": true|false, "scope": "view"|"act"}`)
			return
		}
		aa, err := s.devices().SetAutoApprove("local", *b.USB, b.Scope)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, aa)
	})
	type nameScope struct {
		Name  string `json:"name"`
		Scope string `json:"scope"`
	}
	read := func(w http.ResponseWriter, r *http.Request) (string, devices.Scope, bool) {
		var b nameScope
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil {
			writeErr(w, http.StatusBadRequest, "bad json")
			return "", "", false
		}
		if b.Scope == "" {
			b.Scope = string(devices.Act)
		}
		sc, err := devices.ParseScope(b.Scope)
		if err == nil {
			err = devices.ValidName(b.Name)
		}
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return "", "", false
		}
		return b.Name, sc, true
	}
	// A one-time code for a device that makes its own key (POST /v1/pair).
	mux.HandleFunc("POST /local/devices/code", func(w http.ResponseWriter, r *http.Request) {
		if !ready(w) {
			return
		}
		name, sc, ok := read(w, r)
		if !ok {
			return
		}
		code, expires, err := s.devices().Code(name, sc)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"code": code, "url": s.DeviceURL, "ca": s.CA.Fingerprint(),
			"expires": expires.UTC().Format(time.RFC3339)})
	})
	// A key and certificate made here, for a device you set up over SSH.
	mux.HandleFunc("POST /local/devices/provision", func(w http.ResponseWriter, r *http.Request) {
		if !ready(w) {
			return
		}
		name, sc, ok := read(w, r)
		if !ok {
			return
		}
		cert, keyPEM, err := s.devices().Provision(name, sc)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, Bundle{Name: name, URL: s.DeviceURL, CA: string(s.CA.PEM), Fingerprint: s.ServerFingerprint,
			Cert: string(cert.PEM), Key: string(keyPEM)})
	})
	mux.HandleFunc("POST /local/devices/{name}/{action}", func(w http.ResponseWriter, r *http.Request) {
		if !ready(w) {
			return
		}
		name, svc := r.PathValue("name"), s.devices()
		var err error
		switch r.PathValue("action") {
		case "revoke":
			err = svc.Revoke(name)
		case "approve":
			err = svc.Approve(name)
		case "repair": // a board pairs again over USB (a new key and certificate)
			err = svc.Repair(name)
		case "remove":
			err = svc.Remove(name)
		case "scope":
			var b nameScope
			_ = json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&b)
			err = svc.SetScope(name, b.Scope)
		default:
			writeErr(w, http.StatusNotFound, "unknown action")
			return
		}
		switch {
		case errors.Is(err, devices.ErrUnknown):
			writeErr(w, http.StatusNotFound, err.Error())
		case err != nil:
			writeErr(w, http.StatusBadRequest, err.Error())
		default:
			s.Audit.Log(devices.AuditEntry{Device: "local", Action: r.PathValue("action") + " " + name, Status: http.StatusNoContent})
			w.WriteHeader(http.StatusNoContent)
		}
	})
}

// ---- Deck Link boards: Wi-Fi certificates and credentials --------------------

// PairBoard issues an approved serial board its client certificate from a
// CSR (DER or PEM) for its own key, and records it on the board's entry: the
// same name, scope, revocation and audit log over Wi-Fi as over USB. It
// returns the certificate (DER) and its serial, or an HTTP status and error.
func (s *Server) PairBoard(d devices.Device, csr []byte) (cert []byte, serial string, code int, err error) {
	c, err := s.devices().PairBoard(d, csr)
	if err != nil {
		return nil, "", deviceStatus(err), err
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

// deviceStatus is the HTTP status for an error of the device service.
func deviceStatus(err error) int {
	switch {
	case errors.Is(err, apperrors.ErrNoListener):
		return http.StatusServiceUnavailable
	case errors.Is(err, apperrors.ErrBadPairingCode):
		return http.StatusUnauthorized
	case errors.Is(err, apperrors.ErrRefused):
		return http.StatusForbidden
	case errors.Is(err, apperrors.ErrInvalid):
		return http.StatusBadRequest
	case errors.Is(err, apperrors.ErrUnknownDevice):
		return http.StatusNotFound
	}
	return http.StatusInternalServerError
}

// linkWifi: POST /local/link/wifi {"device", "ssid", "password", "forget"}.
// Unix socket only: the password goes straight to the board over USB serial
// and is never stored, logged or audited on the Mac. There is deliberately no
// /v1 counterpart: /v1 is reachable from the network, and a Wi-Fi password
// shouldn't travel further than this Mac and the board's USB cable.
func (s *Server) linkWifi(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Device     string `json:"device"`
		SSID       string `json:"ssid"`
		Password   string `json:"password"`
		Forget     bool   `json:"forget"`
		UseDefault bool   `json:"useDefault"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.Device == "" {
		writeErr(w, http.StatusBadRequest, `body must be {"device", "ssid", "password"}, {"device", "forget": true} or {"device", "useDefault": true}`)
		return
	}
	if b.UseDefault {
		s.linkWifiUseDefault(w, b.Device)
		return
	}
	if !b.Forget {
		if err := CheckWifi(b.SSID, b.Password); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if s.LinkWifi == nil {
		writeErr(w, http.StatusServiceUnavailable, "Deck Link is off")
		return
	}
	code, msg := s.LinkWifi(b.Device, b.SSID, b.Password, b.Forget)
	what := "set"
	if b.Forget {
		what = "forget"
	}
	if s.Audit != nil {
		s.Audit.Log(devices.AuditEntry{Device: "local", Action: "wifi " + b.Device, Status: code, Detail: what})
	}
	if code >= 300 {
		writeErr(w, code, msg)
		return
	}
	// Its own network (or none): the default network leaves it alone.
	if s.Devices != nil {
		if err := s.Devices.SetWifiOwn(b.Device, true); err != nil {
			log.Printf("wifi %s: %v", b.Device, err)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// linkWifiUseDefault: the board follows the default network again; on USB
// right now, it gets it at once. Answers {"sent", "message"}.
func (s *Server) linkWifiUseDefault(w http.ResponseWriter, device string) {
	if s.Devices == nil {
		writeErr(w, http.StatusServiceUnavailable, "no device registry")
		return
	}
	if err := s.Devices.SetWifiOwn(device, false); err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, devices.ErrUnknown) {
			code = http.StatusNotFound
		}
		writeErr(w, code, err.Error())
		return
	}
	s.Audit.Log(devices.AuditEntry{Device: "local", Action: "wifi " + device, Status: http.StatusOK, Detail: "use default"})
	sent, msg := false, "it gets the default network next time it is plugged in"
	if s.LinkWifiUseDefault != nil {
		code, m := s.LinkWifiUseDefault(device)
		switch {
		case code < 300:
			sent, msg = true, "sent the default network: it is testing it"
		case code == http.StatusConflict || code == http.StatusNotFound:
			msg = m
		default:
			writeErr(w, code, m)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sent": sent, "message": msg})
}

// linkWifiDefault: POST /local/link/wifi-default {"ssid", "password"} or
// {"forget": true}. Unix socket only, like linkWifi: the password goes to the
// OS secret store (the Keychain) and to boards over USB, and is never logged
// or audited.
func (s *Server) linkWifiDefault(w http.ResponseWriter, r *http.Request) {
	var b struct {
		SSID     string `json:"ssid"`
		Password string `json:"password"`
		Forget   bool   `json:"forget"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil {
		writeErr(w, http.StatusBadRequest, `body must be {"ssid", "password"} or {"forget": true}`)
		return
	}
	if !b.Forget {
		if err := CheckWifi(b.SSID, b.Password); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if s.LinkWifiDefault == nil {
		writeErr(w, http.StatusServiceUnavailable, "Deck Link is off")
		return
	}
	what := "wifi default set"
	if b.Forget {
		what = "wifi default cleared"
	}
	if err := s.LinkWifiDefault(b.SSID, b.Password, b.Forget); err != nil {
		s.Audit.Log(devices.AuditEntry{Device: "local", Action: what, Status: http.StatusInternalServerError})
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.Audit.Log(devices.AuditEntry{Device: "local", Action: what, Status: http.StatusNoContent})
	w.WriteHeader(http.StatusNoContent)
}

// CheckWifi is device.CheckWifi.
func CheckWifi(ssid, password string) error { return device.CheckWifi(ssid, password) }

// ---- audit notes -----------------------------------------------------------------

type noteKey struct{}

// withNote gives the request a place for a handler's audit detail.
func withNote(r *http.Request) (*http.Request, *string) {
	note := new(string)
	return r.WithContext(context.WithValue(r.Context(), noteKey{}, note)), note
}

// auditNote adds a detail to the request's audit line (the queued prompt's id…).
func auditNote(r *http.Request, s string) {
	if p, ok := r.Context().Value(noteKey{}).(*string); ok {
		*p = s
	}
}
