// Package device is the device service: pairing a device or a board,
// approving, revoking and removing it, its scope, approving USB boards by
// themselves, MCP tokens, and boards over Bluetooth (bluetooth.go). The
// HTTP pairing, the unix socket's device commands, Deck Link pairing and
// the admin page all go through it.
//
// The security model is docs/protocol.md's, unchanged: a device is known by
// the certificate the deck signed for it, a name the deck keeps for itself
// (devices.Reserved) never becomes a device, and the transports check the
// caller's scope before they call in here.
package device

import (
	"crypto/subtle"
	"encoding/pem"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/audit"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/bluetooth"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/certs"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// Deps is what the service works with.
type Deps struct {
	Devices *devices.Registry
	Tokens  *devices.Tokens
	// CA signs certificates; nil while the network listener is off.
	CA    certs.Issuer
	Audit audit.Audit
	// Changed redraws the screens that list devices (the dashboard).
	Changed func()
	// NewCode makes a one-time pairing code.
	NewCode func() string
	Now     func() time.Time
	// Radio is Bluetooth on this computer (bluetooth.go); nil, or a nil
	// answer: none here.
	Radio func() bluetooth.Radio
}

// Service is the device service.
type Service struct{ d Deps }

// NewService is the device service over d.
func NewService(d Deps) *Service {
	if d.Changed == nil {
		d.Changed = func() {}
	}
	return &Service{d: d}
}

func (s *Service) log(e devices.AuditEntry) {
	if s.d.Audit != nil {
		s.d.Audit.Log(e)
	}
}

// Paired is a device that paired with a code: its name and certificate.
type Paired struct {
	Name  string
	Scope access.Scope
	Cert  certs.Cert
}

// Pair redeems a pairing code (`agentctl pair <name>`, two minutes, once)
// for the device that sent a request for its own key (PEM): the code names
// the device and its scope, never the request.
func (s *Service) Pair(code, csrPEM string) (Paired, error) {
	if s.d.CA == nil || s.d.Devices == nil {
		return Paired{}, apperrors.ErrNoListener
	}
	name, scope, ok := s.d.Devices.RedeemPairingCode(code, equal)
	if !ok {
		return Paired{}, apperrors.ErrBadPairingCode
	}
	c, err := s.d.CA.Sign(name, []byte(csrPEM))
	if err != nil {
		return Paired{}, apperrors.Invalid(err)
	}
	if err := s.d.Devices.AddNetwork(name, scope, c.Serial, c.Fingerprint); err != nil {
		return Paired{}, err
	}
	s.log(devices.AuditEntry{Device: name, Action: "pair", Status: 200, Detail: "scope " + string(scope)})
	log.Printf("paired %s (%s)", name, scope)
	return Paired{Name: name, Scope: scope, Cert: c}, nil
}

// equal compares a pairing code in constant time.
func equal(a, b string) bool {
	return len(a) > 0 && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// Code makes a one-time pairing code for the device name with scope sc,
// good until the time it returns.
func (s *Service) Code(name string, sc access.Scope) (string, time.Time, error) {
	code := s.d.NewCode()
	if err := s.d.Devices.NewPairingCode(name, sc, code); err != nil {
		return "", time.Time{}, apperrors.Invalid(err)
	}
	return code, s.d.Now().Add(devices.PairingCodeTTL), nil
}

// Provision makes a key and certificate here for the device name, for a
// device set up by hand (the bundle is copied to it once): the certificate
// and the key (PEM).
func (s *Service) Provision(name string, sc access.Scope) (certs.Cert, []byte, error) {
	if s.d.CA == nil || s.d.Devices == nil {
		return certs.Cert{}, nil, apperrors.ErrNoListener
	}
	c, key, err := s.d.CA.NewKey(name)
	if err == nil {
		err = s.d.Devices.AddNetwork(name, sc, c.Serial, c.Fingerprint)
	}
	if err != nil {
		return certs.Cert{}, nil, apperrors.Invalid(err)
	}
	s.log(devices.AuditEntry{Device: "local", Action: "provision " + name, Status: 200, Detail: "scope " + string(sc)})
	return c, key, nil
}

// PairBoard signs the certificate of an approved Deck Link board for its own
// key (a request in DER or PEM) and keeps it on the board's entry: the same
// name, scope, revocation and audit log over Wi-Fi as over USB.
func (s *Service) PairBoard(d devices.Device, csr []byte) (certs.Cert, error) {
	if s.d.CA == nil || s.d.Devices == nil {
		return certs.Cert{}, apperrors.ErrNoListener
	}
	if d.Kind != devices.Serial || !d.Active() {
		return certs.Cert{}, apperrors.Refused(errors.New(d.Name + " isn't approved: agentctl devices approve " + d.Name))
	}
	if !strings.HasPrefix(strings.TrimSpace(string(csr)), "-----BEGIN") {
		csr = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csr})
	}
	c, err := s.d.CA.Sign(d.Name, csr)
	if err != nil {
		return certs.Cert{}, apperrors.Invalid(err)
	}
	if err := s.d.Devices.SetBoardCert(d.Name, c.Serial, c.Fingerprint); err != nil {
		return certs.Cert{}, apperrors.Refused(err)
	}
	s.log(devices.AuditEntry{Device: d.Name, Action: "pair (deck link)", Status: 200, Detail: "certificate " + c.Serial})
	log.Printf("link: %s paired for Wi-Fi (certificate %s)", d.Name, c.Serial)
	s.d.Changed()
	return c, nil
}

// Approve lets a board in, with the scope it has.
func (s *Service) Approve(name string) error { return s.change(s.d.Devices.Approve(name)) }

// Revoke stops a device at once; it stays listed.
func (s *Service) Revoke(name string) error { return s.change(s.d.Devices.Revoke(name)) }

// Repair makes a board pair again over USB, with a new key and certificate.
func (s *Service) Repair(name string) error { return s.change(s.d.Devices.ClearBoardCert(name)) }

// Remove forgets a device.
func (s *Service) Remove(name string) error { return s.change(s.d.Devices.Remove(name)) }

// SetScope gives a device the scope named sc: view, act or admin.
func (s *Service) SetScope(name, sc string) error {
	scope, err := access.ParseScope(sc)
	if err != nil {
		return apperrors.Invalid(err)
	}
	return s.change(s.d.Devices.SetScope(name, scope))
}

// change: a device changed, or why not.
func (s *Service) change(err error) error {
	switch {
	case errors.Is(err, devices.ErrUnknown):
		return err
	case err != nil:
		return apperrors.Invalid(err)
	}
	s.d.Changed()
	return nil
}

// SetAutoApprove turns approving boards plugged in over USB on or off, with
// the scope they get (view or act; "" keeps the one set). by is who asked,
// for the audit log.
func (s *Service) SetAutoApprove(by string, on bool, sc string) (devices.AutoApprove, error) {
	scope := s.d.Devices.Settings().AutoApprove.Scope
	if sc != "" {
		scope = access.Scope(sc)
	}
	if err := s.d.Devices.SetAutoApprove(on, scope); err != nil {
		return devices.AutoApprove{}, apperrors.Invalid(err)
	}
	state := "off"
	if on {
		state = "on, scope " + string(scope)
	}
	s.log(devices.AuditEntry{Device: by, Action: "auto-approve usb", Status: 200, Detail: state})
	return s.d.Devices.Settings().AutoApprove, nil
}

// CreateToken makes an MCP token: the secret, shown this once, and the token.
func (s *Service) CreateToken(name string, sc access.Scope) (string, devices.Token, error) {
	secret, t, err := s.d.Tokens.Create(strings.TrimSpace(name), sc)
	if err != nil {
		return "", devices.Token{}, apperrors.Invalid(err)
	}
	return secret, t, nil
}

// RevokeToken stops a token at once; it stays listed, with who revoked it
// (a caller's name).
func (s *Service) RevokeToken(name, by string) error { return s.d.Tokens.RevokeBy(name, by) }

// RemoveToken forgets a token.
func (s *Service) RemoveToken(name string) error { return s.d.Tokens.Remove(name) }
