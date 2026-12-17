package device

import (
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/certs"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// files is a state file store in memory.
type files map[string][]byte

func (f files) ReadJSON(path string, v any) error {
	b, ok := f[path]
	if !ok {
		return fs.ErrNotExist
	}
	return json.Unmarshal(b, v)
}

func (f files) WriteJSON(path string, v any) error {
	b, err := json.Marshal(v)
	f[path] = b
	return err
}

// ca signs anything that looks like a PEM request, as serial "s<n>".
type ca struct {
	n    int
	csrs []string // what it was asked to sign
}

func (c *ca) Sign(name string, csrPEM []byte) (certs.Cert, error) {
	c.csrs = append(c.csrs, string(csrPEM))
	if !strings.HasPrefix(string(csrPEM), "-----BEGIN CERTIFICATE REQUEST-----") {
		return certs.Cert{}, errors.New("not a PEM certificate request")
	}
	return c.cert(name), nil
}

func (c *ca) NewKey(name string) (certs.Cert, []byte, error) {
	return c.cert(name), []byte("KEY " + name), nil
}

func (c *ca) cert(name string) certs.Cert {
	c.n++
	s := "s" + string(rune('0'+c.n))
	return certs.Cert{DER: []byte("der " + name), PEM: []byte("pem " + name), Serial: s, Fingerprint: "sha256:" + s}
}

// auditLog keeps the lines.
type auditLog []devices.AuditEntry

func (a *auditLog) Log(e devices.AuditEntry) { *a = append(*a, e) }

type fixture struct {
	svc     *Service
	reg     *devices.Registry
	ca      *ca
	audit   *auditLog
	changed int
	now     time.Time
}

func newFixture(t *testing.T, withCA bool) *fixture {
	t.Helper()
	fs := files{}
	f := &fixture{
		reg:   &devices.Registry{Path: "devices.json", Files: fs},
		ca:    &ca{},
		audit: &auditLog{},
		now:   time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
	}
	d := Deps{Devices: f.reg, Tokens: &devices.Tokens{Path: "mcp-tokens.json", Files: fs}, Audit: f.audit,
		Changed: func() { f.changed++ }, NewCode: func() string { return "code-1" }, Now: func() time.Time { return f.now }}
	if withCA {
		d.CA = f.ca
	}
	f.svc = NewService(d)
	return f
}

const csr = "-----BEGIN CERTIFICATE REQUEST-----\nx\n-----END CERTIFICATE REQUEST-----\n"

func TestPair(t *testing.T) {
	f := newFixture(t, true)
	code, until, err := f.svc.Code("desk-panel", access.Act)
	if err != nil || code != "code-1" || !until.Equal(f.now.Add(devices.PairingCodeTTL)) {
		t.Fatalf("code: %q %v %v", code, until, err)
	}
	if _, err := f.svc.Pair("code-2", csr); !errors.Is(err, apperrors.ErrBadPairingCode) {
		t.Errorf("a wrong code: %v", err)
	}
	p, err := f.svc.Pair("code-1", csr)
	if err != nil || p.Name != "desk-panel" || p.Scope != access.Act || string(p.Cert.PEM) != "pem desk-panel" {
		t.Fatalf("pair: %+v %v", p, err)
	}
	d, ok := f.reg.Get("desk-panel")
	if !ok || d.Kind != devices.Network || d.Scope != access.Act || d.CertSerial != p.Cert.Serial || d.CertFingerprint != p.Cert.Fingerprint {
		t.Errorf("registry: %+v", d)
	}
	if got := *f.audit; len(got) != 1 || got[0].Device != "desk-panel" || got[0].Action != "pair" || got[0].Status != 200 || got[0].Detail != "scope act" {
		t.Errorf("audit: %+v", got)
	}
	if _, err := f.svc.Pair("code-1", csr); !errors.Is(err, apperrors.ErrBadPairingCode) {
		t.Errorf("a code works once: %v", err)
	}
	// What the device sends is checked: the request, never its name.
	f.svc.Code("desk-two", access.View)
	if _, err := f.svc.Pair("code-1", "junk"); !errors.Is(err, apperrors.ErrInvalid) || err.Error() != "not a PEM certificate request" {
		t.Errorf("a bad request: %v", err)
	}
	if _, ok := f.reg.Get("desk-two"); ok {
		t.Error("a bad request added the device")
	}
}

// An empty code never matches, even if one was made empty.
func TestEmptyCodeNeverPairs(t *testing.T) {
	f := newFixture(t, true)
	f.svc.d.NewCode = func() string { return "" }
	if _, _, err := f.svc.Code("desk-panel", access.Act); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Pair("", csr); !errors.Is(err, apperrors.ErrBadPairingCode) {
		t.Errorf("empty code: %v", err)
	}
}

// The names the deck keeps for itself (S01) never become a device, however
// it pairs.
func TestReservedNamesNeverPair(t *testing.T) {
	for _, name := range []string{"local", "web", "telegram"} {
		f := newFixture(t, true)
		if _, _, err := f.svc.Code(name, access.Act); !errors.Is(err, devices.ErrReservedName) || !errors.Is(err, apperrors.ErrInvalid) {
			t.Errorf("%s: code: %v", name, err)
		}
		if _, _, err := f.svc.Provision(name, access.Act); !errors.Is(err, devices.ErrReservedName) || !errors.Is(err, apperrors.ErrInvalid) {
			t.Errorf("%s: provision: %v", name, err)
		}
		if _, ok := f.reg.Get(name); ok || len(*f.audit) != 0 {
			t.Errorf("%s: added: %v", name, *f.audit)
		}
	}
}

func TestNoListener(t *testing.T) {
	f := newFixture(t, false)
	f.reg.NewPairingCode("desk-panel", access.Act, "code-1")
	b, _ := f.reg.Board("b1", "oled-tile", "1.0")
	_, err1 := f.svc.Pair("code-1", csr)
	_, _, err2 := f.svc.Provision("desk-panel", access.Act)
	_, err3 := f.svc.PairBoard(b, []byte(csr))
	for i, err := range []error{err1, err2, err3} {
		if !errors.Is(err, apperrors.ErrNoListener) {
			t.Errorf("%d: %v", i, err)
		}
	}
	if _, _, ok := f.reg.RedeemPairingCode("code-1", func(a, b string) bool { return a == b }); !ok {
		t.Error("the code was spent with the listener off")
	}
}

func TestProvision(t *testing.T) {
	f := newFixture(t, true)
	c, key, err := f.svc.Provision("desk-panel", access.View)
	if err != nil || string(key) != "KEY desk-panel" || string(c.PEM) != "pem desk-panel" {
		t.Fatalf("%+v %q %v", c, key, err)
	}
	if d, _ := f.reg.Get("desk-panel"); d.Scope != access.View || d.CertSerial != c.Serial {
		t.Errorf("registry: %+v", d)
	}
	if got := *f.audit; len(got) != 1 || got[0].Device != "local" || got[0].Action != "provision desk-panel" || got[0].Detail != "scope view" {
		t.Errorf("audit: %+v", got)
	}
}

func TestPairBoard(t *testing.T) {
	f := newFixture(t, true)
	b, _ := f.reg.Board("b1", "oled-tile", "1.0")
	if _, err := f.svc.PairBoard(b, []byte(csr)); !errors.Is(err, apperrors.ErrRefused) ||
		err.Error() != b.Name+" isn't approved: agentctl devices approve "+b.Name {
		t.Errorf("not approved: %v", err)
	}
	f.reg.Approve(b.Name)
	b, _ = f.reg.Get(b.Name)
	// A request in DER is wrapped as PEM before it is signed.
	c, err := f.svc.PairBoard(b, []byte("raw der"))
	if err != nil || !strings.HasPrefix(f.ca.csrs[len(f.ca.csrs)-1], "-----BEGIN CERTIFICATE REQUEST-----\n") {
		t.Fatalf("der: %v %q", err, f.ca.csrs)
	}
	if d, _ := f.reg.Get(b.Name); d.CertSerial != c.Serial || d.CertFingerprint != c.Fingerprint {
		t.Errorf("registry: %+v", d)
	}
	if f.changed != 1 { // the pairing; the approve above went to the registry
		t.Errorf("redrawn %d times", f.changed)
	}
	if got := (*f.audit)[len(*f.audit)-1]; got.Device != b.Name || got.Action != "pair (deck link)" || got.Detail != "certificate "+c.Serial {
		t.Errorf("audit: %+v", got)
	}
	// A revoked board, or a device on the network, gets nothing.
	f.reg.Revoke(b.Name)
	b, _ = f.reg.Get(b.Name)
	if _, err := f.svc.PairBoard(b, []byte(csr)); !errors.Is(err, apperrors.ErrRefused) {
		t.Errorf("revoked: %v", err)
	}
	// A device on the network is refused before anything is signed.
	f.reg.AddNetwork("desk-panel", access.Admin, "n1", "sha256:n1")
	panel, _ := f.reg.Get("desk-panel")
	signed := len(f.ca.csrs)
	if _, err := f.svc.PairBoard(panel, []byte(csr)); !errors.Is(err, apperrors.ErrRefused) ||
		err.Error() != "desk-panel isn't approved: agentctl devices approve desk-panel" || len(f.ca.csrs) != signed {
		t.Errorf("network device: %v, %d signed", err, len(f.ca.csrs)-signed)
	}
	if _, err := f.svc.PairBoard(devices.Device{Name: "ghost", Kind: devices.Serial, Approved: true, Scope: access.Act}, []byte(csr)); !errors.Is(err, apperrors.ErrRefused) {
		t.Errorf("a board the registry doesn't know: %v", err)
	}
}

func TestChanges(t *testing.T) {
	f := newFixture(t, true)
	b, _ := f.reg.Board("b1", "oled-tile", "1.0")
	for _, c := range []struct {
		name string
		do   func() error
		kind error // nil: it works
		want func(devices.Device, bool) bool
	}{
		{"approve", func() error { return f.svc.Approve(b.Name) }, nil, func(d devices.Device, _ bool) bool { return d.Approved }},
		{"scope", func() error { return f.svc.SetScope(b.Name, "admin") }, nil, func(d devices.Device, _ bool) bool { return d.Scope == access.Admin }},
		{"bad scope", func() error { return f.svc.SetScope(b.Name, "root") }, apperrors.ErrInvalid, func(d devices.Device, _ bool) bool { return d.Scope == access.Admin }},
		{"revoke", func() error { return f.svc.Revoke(b.Name) }, nil, func(d devices.Device, _ bool) bool { return d.Revoked }},
		{"repair", func() error { return f.svc.Repair(b.Name) }, nil, func(d devices.Device, _ bool) bool { return d.CertSerial == "" }},
		{"remove", func() error { return f.svc.Remove(b.Name) }, nil, func(_ devices.Device, ok bool) bool { return !ok }},
		{"approve unknown", func() error { return f.svc.Approve("ghost") }, apperrors.ErrUnknownDevice, nil},
		{"revoke unknown", func() error { return f.svc.Revoke("ghost") }, apperrors.ErrUnknownDevice, nil},
		{"scope unknown", func() error { return f.svc.SetScope("ghost", "view") }, apperrors.ErrUnknownDevice, nil},
		{"remove unknown", func() error { return f.svc.Remove("ghost") }, apperrors.ErrUnknownDevice, nil},
	} {
		before := f.changed
		err := c.do()
		switch {
		case c.kind == nil && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.kind != nil && !errors.Is(err, c.kind):
			t.Errorf("%s: %v, want %v", c.name, err, c.kind)
		case c.kind == apperrors.ErrUnknownDevice && errors.Is(err, apperrors.ErrInvalid):
			t.Errorf("%s: an unknown device reads as a bad request", c.name)
		}
		if (f.changed > before) != (c.kind == nil) {
			t.Errorf("%s: redrawn %d times", c.name, f.changed-before)
		}
		if c.want != nil {
			if d, ok := f.reg.Get(b.Name); !c.want(d, ok) {
				t.Errorf("%s: %+v %v", c.name, d, ok)
			}
		}
	}
}

func TestSetAutoApprove(t *testing.T) {
	f := newFixture(t, true)
	if aa, err := f.svc.SetAutoApprove("local", true, "view"); err != nil || !aa.USB || aa.Scope != access.View {
		t.Fatalf("on: %+v %v", aa, err)
	}
	if aa, err := f.svc.SetAutoApprove("local", false, ""); err != nil || aa.USB || aa.Scope != access.View {
		t.Errorf("off keeps the scope: %+v %v", aa, err)
	}
	if _, err := f.svc.SetAutoApprove("local", true, "admin"); !errors.Is(err, apperrors.ErrInvalid) {
		t.Errorf("admin is given by hand: %v", err)
	}
	if f.reg.Settings().AutoApprove.USB {
		t.Error("a refused change turned it on")
	}
	want := []string{"on, scope view", "off"}
	if got := *f.audit; len(got) != 2 || got[0].Detail != want[0] || got[1].Detail != want[1] || got[0].Device != "local" || got[0].Action != "auto-approve usb" {
		t.Errorf("audit: %+v", got)
	}
}

func TestTokens(t *testing.T) {
	f := newFixture(t, true)
	secret, tok, err := f.svc.CreateToken("  reviewer  ", access.View)
	if err != nil || tok.Name != "reviewer" || tok.Scope != access.View || !strings.HasPrefix(secret, devices.TokenPrefix) {
		t.Fatalf("%q %+v %v", secret, tok, err)
	}
	if _, _, err := f.svc.CreateToken("reviewer", access.View); !errors.Is(err, apperrors.ErrInvalid) {
		t.Errorf("the same name again: %v", err)
	}
	if err := f.svc.RevokeToken("reviewer", "local"); err != nil {
		t.Error(err)
	}
	if err := f.svc.RemoveToken("ghost"); !errors.Is(err, apperrors.ErrUnknownDevice) {
		t.Errorf("remove unknown: %v", err)
	}
}
