package node

import (
	"context"
	"crypto/tls"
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
	probe := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{
		MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, // checked by checkCA against the code
	}, DisableKeepAlives: true}} // a check every few keys: no connection left open
	defer probe.CloseIdleConnections()
	ca, theirCA, err := m.checkCA(ctx, probe, addr, fp) // the same checks as Join's first step
	if err != nil {
		return Checked{}, err
	}
	return Checked{Name: ca.Name, Fingerprint: pki.Fingerprint(theirCA.Raw)}, nil
}
