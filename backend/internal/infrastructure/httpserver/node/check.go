package node

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// Checked is what Check found at an address: the machine's name and its
// CA's fingerprint (pki.Fingerprint), which matched the code.
type Checked struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
}

// Check runs the first step of joining on its own, before Join: it fetches
// the CA of the machine at address, compares it with the fingerprint in
// the code and makes sure its listener is signed by that CA, and refuses a
// name that can't join (this machine's own, or one kept for the deck). It
// never sends the code, so the code stays good for Join, which checks the
// same again. The dashboard's Join a workspace asks it as you type.
func (m *Manager) Check(ctx context.Context, address, code string) (Checked, error) {
	_, fp, err := parseCode(code)
	if err != nil {
		return Checked{}, err
	}
	if devices.Reserved(m.Name) {
		return Checked{}, errorf("this machine is called %q, a name kept for the deck itself: set another machineName in config.json, restart and check again", m.Name)
	}
	addr := address
	if _, _, err := net.SplitHostPort(addr); err != nil {
		addr = net.JoinHostPort(strings.Trim(addr, "[]"), DefaultPort)
	}
	var ca caAnswer
	probe := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{
		MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, // checked below against the code
	}, DisableKeepAlives: true}} // a check every few keys: no connection left open
	defer probe.CloseIdleConnections()
	resp, err := get(ctx, probe, "https://"+addr+"/node/v1/ca", &ca)
	if err != nil {
		return Checked{}, fmt.Errorf("can't reach %s: %w", addr, err)
	}
	theirCA, err := parseCert([]byte(ca.CA))
	if err != nil {
		return Checked{}, fmt.Errorf("%s sent no CA: %w", addr, err)
	}
	if caShort(theirCA.Raw) != fp {
		return Checked{}, errorf("%s isn't the machine that made this code (its CA fingerprint differs): check the address", addr)
	}
	if resp.TLS == nil || len(resp.TLS.PeerCertificates) == 0 || resp.TLS.PeerCertificates[0].CheckSignatureFrom(theirCA) != nil {
		return Checked{}, errorf("%s answers with a certificate its CA didn't sign: don't join it", addr)
	}
	switch {
	case devices.Reserved(ca.Name):
		return Checked{}, errorf("%s is called %q, a name kept for the deck itself: set another machineName in its config.json, restart it and make a new code", addr, ca.Name)
	case ca.Name == m.Name:
		return Checked{}, errorf("%s has this machine's name, %q: give one of them another name (machineName in config.json, then restart it)", addr, m.Name)
	}
	return Checked{Name: ca.Name, Fingerprint: pki.Fingerprint(theirCA.Raw)}, nil
}
