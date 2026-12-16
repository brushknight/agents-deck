package server

import (
	"net/http"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/certs"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	devicesvc "github.com/brushknight/agents-deck/backend/internal/application/services/device"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// ---- network listener: TLS 1.3, one client certificate per device ----------

// Need is the scope an API request needs, on the network listener and for
// Deck Link's commands and MCP's tools: the Need of the command or query
// its route sends on the bus (reading is view; acting on an agent is act;
// stopping, restarting or adding agents, and changing links, ranks and
// projects, is admin). A path no route of the bus serves needs view to
// read and admin to change, so a new route gets less than admin only
// through its command, and an id with a "/" in it still asks for admin.
func (s *Server) Need(method, path string) access.Scope {
	if m, ok := s.routeMessage(method, path); ok {
		return m.Need()
	}
	if method == http.MethodGet {
		return access.View
	}
	return access.Admin
}

// routeMessage is the command or query on the bus whose route ("POST
// /v1/agents/{id}/prompt") serves method and path: a {name} is one
// segment, never empty. The agent commands are on the bus only with a
// controller; their routes need what they need without one too (a machine
// that only forwards still asks act for an answer).
func (s *Server) routeMessage(method, path string) (bus.Message, bool) {
	s.routesOnce.Do(func() {
		agents := bus.New(nil, nil, nil)
		agentsvc.Register(agents, agentsvc.NewService(nil))
		for _, m := range append(s.Commands().Messages(), agents.Messages()...) {
			mm, pattern, ok := strings.Cut(m.Name(), " ")
			if ok && strings.HasPrefix(pattern, "/v1/") {
				s.routes = append(s.routes, busRoute{mm, strings.Split(pattern, "/"), m})
			}
		}
	})
	segs := strings.Split(path, "/")
	for _, r := range s.routes {
		if r.method == method && sameRoute(r.segs, segs) {
			return r.m, true
		}
	}
	return nil, false
}

// busRoute is one route of the bus, split at "/".
type busRoute struct {
	method string
	segs   []string
	m      bus.Message
}

func sameRoute(pattern, path []string) bool {
	if len(pattern) != len(path) {
		return false
	}
	for i, p := range pattern {
		if strings.HasPrefix(p, "{") && strings.HasSuffix(p, "}") {
			if path[i] == "" {
				return false
			}
		} else if p != path[i] {
			return false
		}
	}
	return true
}

// ---- audit -------------------------------------------------------------------

// AuditRefused writes the audit line for a request beyond d's scope on the
// network listener, reads included (a Deck Link board's, an MCP token's and
// another machine's refusals have the same words): a caller probing for
// more than it may do leaves a trace.
func (s *Server) AuditRefused(d devices.Device, method, path string, need access.Scope) {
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
		Changed: changed, NewCode: func() string { return pki.RandomToken()[:20] }, Now: time.Now})
}
