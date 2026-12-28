package viewpass

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// KDF names the slow hash in a kept verifier.
const KDF = "pbkdf2-sha256"

// Verifier is what a machine keeps of its view password: the
// SCRAM-SHA-256 verifier (RFC 5802, RFC 7677). The password is not in it,
// and it is not enough to open a view: a proof needs the client key, and
// only that key's hash is kept.
type Verifier struct {
	V         int       `json:"v"`
	KDF       string    `json:"kdf"`
	Iter      int       `json:"iter"`
	Salt      []byte    `json:"salt"`
	StoredKey []byte    `json:"storedKey"`
	ServerKey []byte    `json:"serverKey"`
	Set       time.Time `json:"set"`
	// Reset and ResetBy: this password was set by a reset, which doesn't
	// ask for the one before it (zero: it wasn't, or that is over
	// ResetWarning ago). The owner is told for that long.
	Reset   time.Time `json:"reset,omitzero"`
	ResetBy string    `json:"resetBy,omitempty"`
}

// ErrTooShort and ErrTooLong are what CheckPassword refuses.
var (
	ErrTooShort = errors.New("a view password has at least " + strconv.Itoa(MinLength) + " characters")
	ErrTooLong  = errors.New("a view password has at most " + strconv.Itoa(MaxLength) + " characters")
)

// CheckPassword says whether p can be a view password: MinLength to
// MaxLength characters, and nothing else.
func CheckPassword(p string) error {
	n := utf8.RuneCountInString(p)
	if n < MinLength {
		return ErrTooShort
	}
	if n > MaxLength || !utf8.ValidString(p) {
		return ErrTooLong
	}
	return nil
}

// NewVerifier makes the verifier of password with salt (SaltBytes random
// bytes), set at.
func NewVerifier(password string, salt []byte, at time.Time) (Verifier, error) {
	if err := CheckPassword(password); err != nil {
		return Verifier{}, err
	}
	if len(salt) != SaltBytes {
		return Verifier{}, errors.New("a salt has " + strconv.Itoa(SaltBytes) + " bytes")
	}
	client, server, err := keys(password, salt, Iterations)
	if err != nil {
		return Verifier{}, err
	}
	stored := sha256.Sum256(client)
	return Verifier{V: 1, KDF: KDF, Iter: Iterations, Salt: append([]byte(nil), salt...),
		StoredKey: stored[:], ServerKey: server, Set: at}, nil
}

// Valid says whether v is a verifier this version can check a proof with.
// A file that isn't one means viewing is off, never open.
func (v Verifier) Valid() bool {
	return v.V == 1 && v.KDF == KDF && v.Iter >= MinIterations && v.Iter <= MaxIterations &&
		len(v.Salt) == SaltBytes && len(v.StoredKey) == sha256.Size && len(v.ServerKey) == sha256.Size
}

// Matches says whether password is the one v was made from. It runs the
// slow hash, so a caller holds no lock around it.
func (v Verifier) Matches(password string) bool {
	if !v.Valid() || CheckPassword(password) != nil {
		return false
	}
	client, _, err := keys(password, v.Salt, v.Iter)
	if err != nil {
		return false
	}
	stored := sha256.Sum256(client)
	return subtle.ConstantTimeCompare(stored[:], v.StoredKey) == 1
}

// keys derives the client key and the server key of password: the slow
// hash, then one HMAC each.
func keys(password string, salt []byte, iter int) (client, server []byte, err error) {
	salted, err := pbkdf2.Key(sha256.New, password, salt, iter, sha256.Size)
	if err != nil {
		return nil, nil, err
	}
	return mac(salted, []byte("Client Key")), mac(salted, []byte("Server Key")), nil
}

func mac(key, msg []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(msg)
	return h.Sum(nil)
}

// Exchange is what one check of the password is about: who views whom,
// under which CAs, and the random parts of both sides. Each side fills it
// in from what it holds itself (the target from the certificate the call
// came with, the viewer from the CA it pinned for the target), so a proof
// made for one machine checks on no other, and a proof from one machine
// checks as no other's.
type Exchange struct {
	Viewer, ViewerCA string // the viewing machine's name and CA fingerprint
	Target, TargetCA string // the same for the machine viewed
	ViewerNonce      []byte
	TargetNonce      []byte
	Salt             []byte
	Iter             int
}

// message is the text both sides sign: one field per line, the names as
// they are (letters, digits and dashes), the bytes as base64.
func (e Exchange) message() []byte {
	b64 := base64.StdEncoding.EncodeToString
	return []byte(strings.Join([]string{"agents-deck view v1", e.Viewer, e.ViewerCA, e.Target, e.TargetCA,
		b64(e.ViewerNonce), b64(e.TargetNonce), b64(e.Salt), strconv.Itoa(e.Iter)}, "\n"))
}

// complete says whether every part of e is there. A name or fingerprint
// with a line break could move a field, so there is none.
func (e Exchange) complete() bool {
	for _, s := range []string{e.Viewer, e.ViewerCA, e.Target, e.TargetCA} {
		if s == "" || strings.ContainsAny(s, "\r\n") {
			return false
		}
	}
	return len(e.ViewerNonce) >= NonceBytes && len(e.TargetNonce) >= NonceBytes && len(e.Salt) == SaltBytes &&
		e.Iter >= MinIterations && e.Iter <= MaxIterations
}

// Proof is the viewing machine's side: the proof of password for e, and
// the signature the target must answer with (Signed). It refuses an
// exchange with a part missing, a salt that isn't SaltBytes long, or a
// round count out of range: the target picks the salt and the count, and
// one that asks for fewer rounds than MinIterations would get a proof to
// guess the typed password against at a fraction of the cost.
func Proof(password string, e Exchange) (proof, expect []byte, err error) {
	if !e.complete() {
		return nil, nil, errors.New("the other machine's challenge is not one this version can answer")
	}
	return proofFor(password, e.Salt, e.Iter, e.message())
}

func proofFor(password string, salt []byte, iter int, msg []byte) (proof, expect []byte, err error) {
	client, server, err := keys(password, salt, iter)
	if err != nil {
		return nil, nil, err
	}
	stored := sha256.Sum256(client)
	sig := mac(stored[:], msg)
	proof = make([]byte, len(client))
	for i := range client {
		proof[i] = client[i] ^ sig[i]
	}
	return proof, mac(server, msg), nil
}

// Check is the target's side: whether proof was made from the password of
// v for e. signature is what it answers with when it was: it shows the
// viewer that this machine holds the verifier.
func (v Verifier) Check(proof []byte, e Exchange) (signature []byte, ok bool) {
	if !v.Valid() || !e.complete() {
		return nil, false
	}
	return v.checkFor(proof, e.message())
}

func (v Verifier) checkFor(proof, msg []byte) (signature []byte, ok bool) {
	if len(proof) != sha256.Size {
		return nil, false
	}
	sig := mac(v.StoredKey, msg)
	client := make([]byte, len(proof))
	for i := range proof {
		client[i] = proof[i] ^ sig[i]
	}
	stored := sha256.Sum256(client)
	if subtle.ConstantTimeCompare(stored[:], v.StoredKey) != 1 {
		return nil, false
	}
	return mac(v.ServerKey, msg), true
}

// Signed says whether signature is the one Proof expected.
func Signed(expect, signature []byte) bool {
	return len(expect) > 0 && subtle.ConstantTimeCompare(expect, signature) == 1
}
