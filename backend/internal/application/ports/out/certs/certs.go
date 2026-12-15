// Package certs is the port for the deck's certificate authority: it signs
// the client certificates devices and boards connect with. The adapter is
// pki.Issuer.
package certs

// Cert is a client certificate the deck signed.
type Cert struct {
	DER         []byte
	PEM         []byte
	Serial      string // hex: how the deck knows the device in a handshake
	Fingerprint string // "sha256:AB:CD:..." over DER
}

// Issuer signs client certificates. The certificate's name is the device's.
type Issuer interface {
	// Sign signs the request (PEM) of a key the device made itself.
	Sign(name string, csrPEM []byte) (Cert, error)
	// NewKey makes a key here and signs it: the certificate and the key (PEM).
	NewKey(name string) (Cert, []byte, error)
}
