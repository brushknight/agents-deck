package server

import (
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
)

// The rest of what Deck Link needs from the deck (decklink.Core): Server
// implements the port, decklink doesn't import this package.

// BoardRegistry is the device registry boards register in (nil: none).
func (s *Server) BoardRegistry() *devices.Registry { return s.Devices }

// Changes is the store's change feed.
func (s *Server) Changes() (<-chan struct{}, func()) { return s.Store.Subscribe() }

// AuditLog appends e to the deck's audit log, if it has one.
func (s *Server) AuditLog(e devices.AuditEntry) {
	if s.Audit != nil {
		s.Audit.Log(e)
	}
}

// Touch tells the dashboard something changed (the devices list).
func (s *Server) Touch() {
	if s.Store != nil {
		s.Store.Touch()
	}
}

// BoardListener is where a paired board reaches the network listener: its
// names and addresses, its port, its certificate's fingerprint, and the
// deck's CA certificate.
func (s *Server) BoardListener() (hosts []string, port int, fingerprint string, ca []byte) {
	if s.CA != nil && s.CA.Cert != nil {
		ca = s.CA.Cert.Raw
	}
	return s.DeviceHosts, s.DevicePort, s.ServerFingerprint, ca
}

// Need is the scope the API reads from a route's method and path
// (NeedScope), for Deck Link's commands and MCP's tools.
func (s *Server) Need(method, path string) devices.Scope { return NeedScope(method, path) }

// Machines is GET /v1/machines's answer, for a board's read of it.
func (s *Server) Machines() map[string]any { return s.machinesBody() }
