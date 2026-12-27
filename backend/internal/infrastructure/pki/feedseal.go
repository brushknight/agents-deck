package pki

// Feed seals (domain/replica, seal.go): each machine signs what it writes
// to the shared feed with its own Ed25519 key, and every machine checks
// the seals of what it takes in, so the machine an entry's stamp names is
// the one that wrote it.
//
// The key is this machine's feed key: made once, kept in the Keystore next
// to the CA key (the Keychain on macOS, files elsewhere), never sent. It is
// bound to the machine's name by its CA: the CA signs (purpose
// feed-key/v1) the name and the public key, and that binding travels in
// every seal. A machine checks a seal against the CA it has pinned for the
// machine the stamp names (joined, or introduced), so a seal is only as
// good as that trust, and needs nothing more: no key exchange, no new
// call. A machine whose CA is no longer known here (removed) seals
// nothing that is taken in here any more.

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"sync"

	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
)

// FeedKeyName is the feed key's name in a Keystore.
const FeedKeyName = "feed-key"

// PurposeFeedKey: a CA's binding of its machine's name to its feed key.
const PurposeFeedKey = "feed-key/v1"

// feedKeyBinding is what the CA signs for a feed key.
func feedKeyBinding(name string, pub ed25519.PublicKey) []byte {
	var b bytes.Buffer
	b.WriteString(name)
	b.WriteByte(0)
	b.Write(pub)
	return b.Bytes()
}

// FeedSealer seals this machine's writes to the feed. Safe for use from
// any goroutine.
type FeedSealer struct {
	name string
	key  ed25519.PrivateKey
	pub  ed25519.PublicKey
	bind []byte
}

// LoadFeedSealer reads this machine's feed key from ks, making it on first
// use, and has ca bind it to name.
func LoadFeedSealer(ks Keystore, ca *CA, name string) (*FeedSealer, error) {
	seed, err := ks.Load(FeedKeyName)
	switch {
	case errors.Is(err, ErrNoKey):
		seed = make([]byte, ed25519.SeedSize)
		if _, err := rand.Read(seed); err != nil {
			return nil, err
		}
		if err := ks.Save(FeedKeyName, seed); err != nil {
			return nil, fmt.Errorf("the feed key: %w", err)
		}
	case err != nil:
		return nil, fmt.Errorf("the feed key: %w", err)
	case len(seed) != ed25519.SeedSize:
		return nil, fmt.Errorf("the feed key in the %s is %d bytes, not %d", ks.Where(), len(seed), ed25519.SeedSize)
	}
	key := ed25519.NewKeyFromSeed(seed)
	pub := key.Public().(ed25519.PublicKey)
	bind, err := ca.Sign(PurposeFeedKey, feedKeyBinding(name, pub))
	if err != nil {
		return nil, err
	}
	return &FeedSealer{name: name, key: key, pub: pub, bind: bind}, nil
}

// Name is the machine whose writes it seals.
func (s *FeedSealer) Name() string { return s.name }

// Seal seals what this machine wrote of e and isn't sealed yet: the entry
// when its stamp names this machine, an add's removal when it does.
func (s *FeedSealer) Seal(e *replica.Entry) {
	if e.Stamp.Node == s.name && e.Seal == nil {
		e.Seal = s.seal(replica.Sealed(*e))
	}
	if e.Kind == replica.SetAdd && e.Deleted && e.Removed.Node == s.name && e.RmSeal == nil {
		e.RmSeal = s.seal(replica.RemovalSealed(*e))
	}
}

// Current says whether seal is one this sealer makes: its key, bound by
// the CA it has now.
func (s *FeedSealer) Current(seal *replica.Seal) bool {
	return seal != nil && bytes.Equal(seal.Key, s.pub) && bytes.Equal(seal.Bind, s.bind)
}

func (s *FeedSealer) seal(msg []byte) *replica.Seal {
	return &replica.Seal{Key: s.pub, Bind: s.bind, Sig: ed25519.Sign(s.key, msg)}
}

// FeedVerifier checks the seals of entries from other machines. CAs is
// the CA this machine trusts for each machine, by name, as PEM: its own,
// and the one pinned for each machine it joined or was introduced to;
// read once per batch. Safe for use from any goroutine.
type FeedVerifier struct {
	CAs func() map[string]string

	parsed sync.Map // PEM → *x509.Certificate
	bound  sync.Map // binding checked: CA, name, key and binding → true

	failMu sync.Mutex
	failed map[string]bool // bindings that didn't check, at most maxFailedBindings
}

// maxFailedBindings bounds the bindings remembered as bad: past it, the
// memory starts over (a sender making new bad bindings costs one CA check
// each, which is what checking them costs anyway).
const maxFailedBindings = 1024

// Verify says, for each entry, whether its seals are from the machines it
// names: nil, or replica.ErrUnsealed, ErrUnknownWriter or ErrBadSeal.
func (v *FeedVerifier) Verify(es []replica.Entry) []error {
	pems := v.CAs()
	cas := make(map[string]*x509.Certificate, len(pems))
	caOf := func(name string) *x509.Certificate {
		if c, ok := cas[name]; ok {
			return c
		}
		var c *x509.Certificate
		if p, ok := pems[name]; ok {
			if x, ok := v.parsed.Load(p); ok {
				c = x.(*x509.Certificate)
			} else if blk, _ := pem.Decode([]byte(p)); blk != nil {
				if x, err := x509.ParseCertificate(blk.Bytes); err == nil && x.IsCA {
					c = x
					v.parsed.Store(p, x)
				}
			}
		}
		cas[name] = c
		return c
	}
	out := make([]error, len(es))
	for i, e := range es {
		out[i] = v.verify(e, caOf)
	}
	return out
}

func (v *FeedVerifier) verify(e replica.Entry, caOf func(string) *x509.Certificate) error {
	if err := v.check(caOf(e.Stamp.Node), e.Stamp.Node, e.Seal, replica.Sealed(e)); err != nil {
		return err
	}
	if e.Kind == replica.SetAdd && e.Deleted {
		return v.check(caOf(e.Removed.Node), e.Removed.Node, e.RmSeal, replica.RemovalSealed(e))
	}
	return nil
}

func (v *FeedVerifier) check(ca *x509.Certificate, name string, s *replica.Seal, msg []byte) error {
	if s == nil {
		return replica.ErrUnsealed
	}
	if ca == nil {
		return fmt.Errorf("%w: %s", replica.ErrUnknownWriter, name)
	}
	if len(s.Key) != ed25519.PublicKeySize || len(s.Sig) != ed25519.SignatureSize {
		return fmt.Errorf("%w: %s", replica.ErrBadSeal, name)
	}
	// The binding is the same in every seal a machine makes: checked once.
	k := string(ca.Signature) + "\x00" + name + "\x00" + string(s.Key) + "\x00" + string(s.Bind)
	if _, ok := v.bound.Load(k); !ok {
		v.failMu.Lock()
		bad := v.failed[k]
		v.failMu.Unlock()
		if bad || Verify(ca, PurposeFeedKey, feedKeyBinding(name, s.Key), s.Bind) != nil {
			if !bad {
				v.failMu.Lock()
				if v.failed == nil || len(v.failed) >= maxFailedBindings {
					v.failed = map[string]bool{}
				}
				v.failed[k] = true
				v.failMu.Unlock()
			}
			return fmt.Errorf("%w: %s (its key isn't bound by its CA)", replica.ErrBadSeal, name)
		}
		v.bound.Store(k, true)
	}
	if !ed25519.Verify(s.Key, msg, s.Sig) {
		return fmt.Errorf("%w: %s", replica.ErrBadSeal, name)
	}
	return nil
}
