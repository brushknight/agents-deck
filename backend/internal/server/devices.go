package server

import (
	"net/http"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/certs"
	devicesvc "github.com/brushknight/agents-deck/backend/internal/application/services/device"
	"github.com/brushknight/agents-deck/backend/internal/domain/device"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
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

// ---- audit -------------------------------------------------------------------

// AuditRefused writes the audit line for a request beyond d's scope on the
// network listener, reads included (a Deck Link board's, an MCP token's and
// another machine's refusals have the same words): a caller probing for
// more than it may do leaves a trace.
func (s *Server) AuditRefused(d devices.Device, method, path string, need devices.Scope) {
	s.Audit.Log(devices.AuditEntry{Device: deviceCaller(d).String(), Action: method + " " + path, Status: http.StatusForbidden,
		Detail: "refused: " + string(d.Scope) + ", needs " + string(need)})
}

// LogsCall: a call with this method gets an audit line and traffic (it
// may change something, and the service keeps either).
func (s *Server) LogsCall(method string) bool {
	return method != http.MethodGet && (s.Audit != nil || s.Traffic != nil)
}

// LogCall writes the audit line of a call that changes something, and
// records its traffic once it has succeeded.
func (s *Server) LogCall(who, method, path string, code int, note string) {
	if s.Audit != nil {
		s.Audit.Log(devices.AuditEntry{Device: who, Action: method + " " + path, Status: code, Detail: note})
	}
	s.trafficAfter(who, method, path, code) // traffic.go
}

// ---- Deck Link boards: Wi-Fi certificates and credentials --------------------

// PairBoard issues an approved serial board its client certificate from a
// CSR (DER or PEM) for its own key, and records it on the board's entry: the
// same name, scope, revocation and audit log over Wi-Fi as over USB. It
// returns the certificate (DER) and its serial, or an HTTP status and error.
func (s *Server) PairBoard(d devices.Device, csr []byte) (cert []byte, serial string, code int, err error) {
	c, err := s.DeviceService().PairBoard(d, csr)
	if err != nil {
		return nil, "", httpapi.DeviceStatusOf(err), err
	}
	return c.DER, c.Serial, http.StatusOK, nil
}

// DeviceService is the device service over the server's registry, tokens and CA.
func (s *Server) DeviceService() *devicesvc.Service {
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
