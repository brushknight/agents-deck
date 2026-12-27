package pki

// Recheck proof for PR #365: the binding caches are keyed by the CA's
// Signature bytes, which a certificate's holder can set to anything
// (x509.ParseCertificate doesn't check a self-signature). Package pki.

import (
	"encoding/asn1"
	"encoding/pem"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
)

// withSignature is cert's DER with its signature bytes replaced by sig.
func withSignature(t *testing.T, der, sig []byte) []byte {
	t.Helper()
	var outer struct {
		TBS asn1.RawValue
		Alg asn1.RawValue
		Sig asn1.BitString
	}
	if _, err := asn1.Unmarshal(der, &outer); err != nil {
		t.Fatal(err)
	}
	outer.Sig = asn1.BitString{Bytes: sig, BitLength: 8 * len(sig)}
	out, err := asn1.Marshal(outer)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// An attacker's CA, pinned for "studio" for a while (a record, a join
// under the name), carrying a copy of studio's real CA's signature bytes:
// its binding is cached as good, and stays good after studio's real CA is
// pinned again.
func TestRecheckBindingCacheKeyedBySignatureBytes(t *testing.T) {
	_, real, _ := sealerFor(t, "studio")
	evil, evilCA, _ := sealerFor(t, "studio")
	crafted := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: withSignature(t, evilCA.Cert.Raw, real.Cert.Signature)})

	pinned := string(crafted)
	v := &FeedVerifier{CAs: func() map[string]string { return map[string]string{"studio": pinned} }}
	e := replica.Entry{Kind: replica.Register, Collection: "setting", Key: "a", Value: []byte(`1`),
		Stamp: clock.Timestamp{Wall: 1, Node: "studio"}}
	evil.Seal(&e)
	if err := v.Verify([]replica.Entry{e})[0]; err != nil {
		t.Fatalf("setup: the crafted CA isn't taken: %v", err)
	}

	pinned = string(real.PEM) // studio's real CA is pinned again
	e2 := e
	e2.Stamp.Wall, e2.Seal = 2, nil
	evil.Seal(&e2)
	if err := v.Verify([]replica.Entry{e2})[0]; err == nil {
		t.Errorf("CACHE: an entry sealed by evil's key passes against studio's real CA")
	}
}
