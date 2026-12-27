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
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"sort"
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
	ca   *x509.Certificate // the CA that bound it, to check older bindings

	// Under mu: bindings of this key checked against ca (a CA signature is
	// new at every start, so seals made on an earlier start carry another).
	mu    sync.Mutex
	bound map[string]bool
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
	return &FeedSealer{name: name, key: key, pub: pub, bind: bind, ca: ca.Cert, bound: map[string]bool{}}, nil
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

// Current says whether seal is one this sealer makes: its key, bound to
// its name by the CA it has now. The binding need not be this start's:
// the CA's signature differs at every start, and a seal made on an earlier
// one is just as good while the CA is the same.
func (s *FeedSealer) Current(seal *replica.Seal) bool {
	if seal == nil || !bytes.Equal(seal.Key, s.pub) {
		return false
	}
	if bytes.Equal(seal.Bind, s.bind) {
		return true
	}
	if s.ca == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := string(seal.Bind)
	ok, seen := s.bound[k]
	if !seen {
		ok = Verify(s.ca, PurposeFeedKey, feedKeyBinding(s.name, s.pub), seal.Bind) == nil
		if len(s.bound) >= maxFailedBindings {
			clear(s.bound)
		}
		s.bound[k] = ok
	}
	return ok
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

	// Under mu: what was checked against the CAs as CAs last gave them
	// (cas, a digest of them); all of it starts over when they change.
	mu     sync.Mutex
	cas    [sha256.Size]byte
	parsed map[string]*x509.Certificate // PEM → CA
	bound  map[string]bool              // bindings checked good, by bindingKey
	failed map[string]bool              // bindings that didn't check, at most maxFailedBindings
}

// maxFailedBindings bounds the bindings remembered, good or bad: past it,
// that memory starts over (a sender making new bad bindings costs one CA check
// each, which is what checking them costs anyway).
const maxFailedBindings = 1024

// Verify says, for each entry, whether its seals are from the machines it
// names: nil, or replica.ErrUnsealed, ErrUnknownWriter or ErrBadSeal.
func (v *FeedVerifier) Verify(es []replica.Entry) []error {
	pems := v.CAs()
	v.mu.Lock()
	defer v.mu.Unlock()
	if d := digestCAs(pems); d != v.cas || v.parsed == nil {
		v.cas, v.parsed, v.bound, v.failed = d, map[string]*x509.Certificate{}, map[string]bool{}, map[string]bool{}
	}
	cas := make(map[string]*x509.Certificate, len(pems))
	caOf := func(name string) *x509.Certificate {
		if c, ok := cas[name]; ok {
			return c
		}
		var c *x509.Certificate
		if p, ok := pems[name]; ok {
			if x, ok := v.parsed[p]; ok {
				c = x
			} else if blk, _ := pem.Decode([]byte(p)); blk != nil {
				if x, err := x509.ParseCertificate(blk.Bytes); err == nil && x.IsCA {
					c = x
					v.parsed[p] = x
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

// digestCAs is a digest of the CAs by name, the same for the same map.
func digestCAs(pems map[string]string) [sha256.Size]byte {
	names := make([]string, 0, len(pems))
	for n := range pems {
		names = append(names, n)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		fmt.Fprintf(h, "%d:%s%d:%s", len(n), n, len(pems[n]), pems[n])
	}
	var d [sha256.Size]byte
	h.Sum(d[:0])
	return d
}

// bindingKey names a binding checked against a CA: the CA's whole
// certificate (its digest: the signature bytes alone are the holder's to
// choose), the name, the key and the binding.
func bindingKey(ca *x509.Certificate, name string, key, bind []byte) string {
	d := sha256.Sum256(ca.Raw)
	return string(d[:]) + "\x00" + name + "\x00" + string(key) + "\x00" + string(bind)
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

// check is one seal against its writer's CA. mu held.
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
	k := bindingKey(ca, name, s.Key, s.Bind)
	if !v.bound[k] {
		if v.failed[k] || Verify(ca, PurposeFeedKey, feedKeyBinding(name, s.Key), s.Bind) != nil {
			if len(v.failed) >= maxFailedBindings {
				clear(v.failed)
			}
			v.failed[k] = true
			return fmt.Errorf("%w: %s (its key isn't bound by its CA)", replica.ErrBadSeal, name)
		}
		if len(v.bound) >= maxFailedBindings {
			clear(v.bound)
		}
		v.bound[k] = true
	}
	if !ed25519.Verify(s.Key, msg, s.Sig) {
		return fmt.Errorf("%w: %s", replica.ErrBadSeal, name)
	}
	return nil
}
