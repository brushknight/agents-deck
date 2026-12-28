package pki

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"errors"
)

// Signing statements with the CA key (multi-node: member records and the
// proof that comes with an introduction token, and a machine's question
// whether it was removed).
//
// The CA key signs certificates; a statement signed with it must never read
// as one. So what is signed is SHA-256 over "agents-deck/<purpose>", a zero
// byte, then the message: a certificate's signed part is DER and starts
// with 0x30, never with "a", and two purposes never share a digest.

// Purposes a statement is signed for.
const (
	PurposeMember     = "member/v1"      // a member record (domain/workspace)
	PurposeJoinToken  = "join-token/v1"  // a join with an introduction token
	PurposeRemovedAsk = "removed-ask/v1" // a removed machine asking whether it was removed
	// An introducer's word on who first brought a machine in (node/held.go).
	PurposeIntroOrigin = "intro-origin/v1"
)

func statementDigest(purpose string, msg []byte) []byte {
	h := sha256.New()
	h.Write([]byte("agents-deck/" + purpose))
	h.Write([]byte{0})
	h.Write(msg)
	return h.Sum(nil)
}

// Sign signs msg for purpose with the CA key (ASN.1 ECDSA).
func (ca *CA) Sign(purpose string, msg []byte) ([]byte, error) {
	return ca.key.Sign(rand.Reader, statementDigest(purpose, msg), crypto.SHA256)
}

// ErrBadSignature: a statement isn't signed by the CA named.
var ErrBadSignature = errors.New("the signature isn't from that machine's CA")

// Verify checks that sig is ca's signature over msg for purpose.
func Verify(ca *x509.Certificate, purpose string, msg, sig []byte) error {
	pub, ok := ca.PublicKey.(*ecdsa.PublicKey)
	if !ok || !ca.IsCA {
		return ErrBadSignature
	}
	if !ecdsa.VerifyASN1(pub, statementDigest(purpose, msg), sig) {
		return ErrBadSignature
	}
	return nil
}
