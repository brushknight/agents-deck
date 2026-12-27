package node

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"
)

// reachErr words why the machine at addr (host:port) didn't answer a join
// or a check, from your side: what to look at, not the dialer's words.
// The cause stays wrapped (errors.Is and As still see it).
func reachErr(addr string, err error) error {
	host, port, _ := net.SplitHostPort(addr)
	if port == "" {
		port = DefaultPort
	}
	var dns *net.DNSError
	var st *statusError
	var cert *tls.CertificateVerificationError
	var unknown x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var tlsRecord tls.RecordHeaderError
	var why string
	switch {
	case errors.As(err, &dns):
		why = fmt.Sprintf("no machine called %s on this network: check the name, or use its IP address", host)
	case errors.Is(err, syscall.ECONNREFUSED):
		why = fmt.Sprintf("nothing answers at %s: is agents deck running there, and is port %s open?", addr, port)
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) || isTimeout(err):
		why = fmt.Sprintf("%s doesn't answer: is the machine on and on this network, and is port %s open on it?", addr, port)
	case errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH):
		why = fmt.Sprintf("%s can't be reached from this machine: is it on this network?", addr)
	case errors.As(err, &tlsRecord) || errors.As(err, &cert) || errors.As(err, &unknown) || errors.As(err, &hostname) || notTLS(err):
		why = fmt.Sprintf("something answers at %s, but not agents deck: check the address and the port (%s)", addr, port)
	case errors.As(err, &st):
		why = fmt.Sprintf("%s answers, but not as agents deck for joining (%d): check the address and the port, and that it runs this version", addr, st.code)
	default:
		why = fmt.Sprintf("can't reach %s", addr)
	}
	return &wordedError{why: why, err: err}
}

// notTLS: plain HTTP answered (net/http says so in words only).
func notTLS(err error) bool {
	s := err.Error()
	return strings.Contains(s, "server gave HTTP response to HTTPS client") || strings.Contains(s, "does not look like a TLS handshake")
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// wordedError is an error said plainly (why), with its cause kept for
// errors.Is and As, and for the service log.
type wordedError struct {
	why string
	err error
}

func (e *wordedError) Error() string { return e.why }
func (e *wordedError) Unwrap() error { return e.err }
