package pki

import (
	"crypto/x509"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/certs"
)

// Issuer is the CA as the certificate port (certs.Issuer) for the device
// service.
type Issuer struct{ CA *CA }

var _ certs.Issuer = Issuer{}

// Sign signs a device's own key (SignCSR).
func (i Issuer) Sign(name string, csrPEM []byte) (certs.Cert, error) {
	c, certPEM, err := i.CA.SignCSR(name, csrPEM)
	if err != nil {
		return certs.Cert{}, err
	}
	return certOf(c, certPEM), nil
}

// NewKey makes a key and its certificate here (NewDeviceKey).
func (i Issuer) NewKey(name string) (certs.Cert, []byte, error) {
	c, certPEM, keyPEM, err := i.CA.NewDeviceKey(name)
	if err != nil {
		return certs.Cert{}, nil, err
	}
	return certOf(c, certPEM), keyPEM, nil
}

func certOf(c *x509.Certificate, certPEM []byte) certs.Cert {
	return certs.Cert{DER: c.Raw, PEM: certPEM, Serial: SerialHex(c), Fingerprint: Fingerprint(c.Raw)}
}
