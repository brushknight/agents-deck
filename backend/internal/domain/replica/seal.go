package replica

// Seals: every entry is signed by the machine that wrote it, so the
// machine its stamp names is proven, not claimed.
//
// A register is sealed by its writer (Stamp.Node): the seal covers its
// collection, key, stamp, whether it is deleted, and its value. An add is
// sealed by the machine that added it (Stamp.Node) over its collection,
// key, element and tag; its removal, made by another machine maybe, is
// sealed apart by the remover (Removed.Node) over the add's identity and
// the removal's timestamp (RmSeal). An entry travels with its seals as
// they are, so a third machine passes on what it took in and the receiver
// still checks it against the writer, not the relay.
//
// A seal is the writer's Ed25519 signature (Sig) with the writer's public
// key (Key) and its certificate authority's signature over the writer's
// name and that key (Bind). Checking a seal needs the writer's CA, which a
// machine learns from joining or introductions (infrastructure/pki): this
// package only says what is signed (Sealed, RemovalSealed).

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"

	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
)

// Seal proves who wrote (or removed) an entry.
type Seal struct {
	Key  []byte `json:"k"` // the writer's Ed25519 public key
	Bind []byte `json:"b"` // the writer's CA's signature over its name and Key
	Sig  []byte `json:"s"` // Key's signature over Sealed (or RemovalSealed)
}

// Seal sizes: an Ed25519 key and signature, and a CA signature (ASN.1
// ECDSA P-256 is at most 72 bytes; room for a larger key later).
const (
	SealKey     = 32
	SealSig     = 64
	MaxSealBind = 256
)

// Errors a seal check gives (a Verifier, infrastructure/pki).
var (
	// ErrUnsealed: no seal where one is needed (an older version wrote or
	// passed it on).
	ErrUnsealed = errors.New("replica: an entry without its writer's seal")
	// ErrUnknownWriter: the machine the stamp names isn't one this machine
	// can check: not a member it knows (yet), or one that was removed.
	ErrUnknownWriter = errors.New("replica: an entry from a machine this one doesn't know")
	// ErrBadSeal: the seal isn't from the machine the stamp names.
	ErrBadSeal = errors.New("replica: an entry whose seal isn't from the machine its stamp names")
)

// checkSeal: a seal of the right shape, or none.
func checkSeal(s *Seal) bool {
	return s == nil || len(s.Key) == SealKey && len(s.Sig) == SealSig && len(s.Bind) > 0 && len(s.Bind) <= MaxSealBind
}

// Sealed is what the writer of e signs: its kind, collection, key and
// element, its stamp, whether it is deleted (registers), and its value as
// CanonicalValue. An add's removal is not in it (RemovalSealed).
func Sealed(e Entry) []byte {
	var b bytes.Buffer
	b.WriteString("agents-deck/feed-entry/v1")
	b.WriteByte(0)
	field(&b, []byte(e.Kind))
	field(&b, []byte(e.Collection))
	field(&b, []byte(e.Key))
	field(&b, []byte(e.Elem))
	stamp(&b, e.Stamp)
	deleted := byte(0)
	if e.Kind == Register && e.Deleted {
		deleted = 1
	}
	b.WriteByte(deleted)
	if e.Kind == Register {
		field(&b, CanonicalValue(e.Value))
	}
	return b.Bytes()
}

// RemovalSealed is what the remover of an add signs: the add's identity
// (collection, key, element, tag) and the removal's timestamp.
func RemovalSealed(e Entry) []byte {
	var b bytes.Buffer
	b.WriteString("agents-deck/feed-removal/v1")
	b.WriteByte(0)
	field(&b, []byte(e.Collection))
	field(&b, []byte(e.Key))
	field(&b, []byte(e.Elem))
	stamp(&b, e.Stamp)
	stamp(&b, e.Removed)
	return b.Bytes()
}

func field(b *bytes.Buffer, p []byte) {
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(p)))
	b.Write(n[:])
	b.Write(p)
}

func stamp(b *bytes.Buffer, t clock.Timestamp) {
	var n [12]byte
	binary.BigEndian.PutUint64(n[:8], uint64(t.Wall))
	binary.BigEndian.PutUint32(n[8:], t.Logical)
	b.Write(n[:])
	field(b, []byte(t.Node))
}

// CanonicalValue is a register's value as it is signed: compacted, and
// with the escapes Go's encoder may add for HTML (as ValueSize lists them)
// turned back into the characters they stand for. A value sent through
// json.Marshal on one machine and as written on another signs the same.
func CanonicalValue(v json.RawMessage) []byte {
	if len(v) == 0 {
		return nil
	}
	var c bytes.Buffer
	if err := json.Compact(&c, v); err != nil {
		return v // not JSON: Check refuses it before it is signed or checked
	}
	in := c.Bytes()
	out := make([]byte, 0, len(in))
	for i := 0; i < len(in); i++ {
		if in[i] != '\\' || i+1 >= len(in) {
			out = append(out, in[i])
			continue
		}
		if in[i+1] == 'u' && i+6 <= len(in) {
			if r, ok := htmlEscape(string(in[i+2 : i+6])); ok {
				out = append(out, r...)
				i += 5
				continue
			}
			out = append(out, in[i:i+6]...)
			i += 5
			continue
		}
		out = append(out, in[i], in[i+1]) // a two-byte escape: \" \\ \n...
		i++
	}
	return out
}

// htmlEscape is what an escape Go's encoder adds for HTML stands for.
func htmlEscape(hex string) (string, bool) {
	switch hex {
	case "003c", "003C":
		return "<", true
	case "003e", "003E":
		return ">", true
	case "0026":
		return "&", true
	case "2028":
		return "\u2028", true
	case "2029":
		return "\u2029", true
	}
	return "", false
}
