package pki

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
)

func sealerFor(t *testing.T, name string) (*FeedSealer, *CA, Keystore) {
	t.Helper()
	ca, _, ks := newCA(t)
	s, err := LoadFeedSealer(ks, ca, name)
	if err != nil {
		t.Fatal(err)
	}
	return s, ca, ks
}

func verifierOf(cas map[string]*CA) *FeedVerifier {
	return &FeedVerifier{CAs: func() map[string]string {
		out := map[string]string{}
		for n, ca := range cas {
			out[n] = string(ca.PEM)
		}
		return out
	}}
}

func verify(v *FeedVerifier, e replica.Entry) error { return v.Verify([]replica.Entry{e})[0] }

// The feed key is made once and kept: a restart seals with the same key.
func TestFeedKeyKept(t *testing.T) {
	s, ca, ks := sealerFor(t, "studio")
	again, err := LoadFeedSealer(ks, ca, "studio")
	if err != nil {
		t.Fatal(err)
	}
	if string(s.pub) != string(again.pub) {
		t.Error("a second start made another feed key")
	}
	if b, err := ks.Load(FeedKeyName); err != nil || len(b) != 32 {
		t.Errorf("the key store holds %d bytes, %v", len(b), err)
	}
}

func TestFeedSealsCheck(t *testing.T) {
	studio, studioCA, _ := sealerFor(t, "studio")
	attic, atticCA, _ := sealerFor(t, "attic")
	v := verifierOf(map[string]*CA{"studio": studioCA, "attic": atticCA})

	e := replica.Entry{Kind: replica.Register, Collection: "project", Key: "p1/name",
		Stamp: clock.Timestamp{Wall: 100, Node: "studio"}, Value: json.RawMessage(`"a <b> & c"`)}
	studio.Seal(&e)
	if err := verify(v, e); err != nil {
		t.Fatalf("studio's own entry: %v", err)
	}

	// The same value with Go's HTML escapes, as json.Marshal sends it.
	esc := e
	esc.Value = json.RawMessage(`"a \u003cb\u003e \u0026 c"`)
	if err := verify(v, esc); err != nil {
		t.Errorf("escaped on the way: %v", err)
	}

	for name, bad := range map[string]func(*replica.Entry){
		"another value":   func(x *replica.Entry) { x.Value = json.RawMessage(`"z"`) },
		"another stamp":   func(x *replica.Entry) { x.Stamp.Wall++ },
		"another writer":  func(x *replica.Entry) { x.Stamp.Node = "attic" },
		"another key":     func(x *replica.Entry) { x.Key = "p2/name" },
		"deleted":         func(x *replica.Entry) { x.Deleted, x.Value = true, nil },
		"attic's binding": func(x *replica.Entry) { s := *x.Seal; s.Bind = attic.bind; x.Seal = &s },
	} {
		x := e
		bad(&x)
		if err := verify(v, x); !errors.Is(err, replica.ErrBadSeal) {
			t.Errorf("%s: %v, want a bad seal", name, err)
		}
	}

	// A machine's own key, bound by its own CA, under another machine's
	// name: the binding names the machine.
	forged := e
	forged.Stamp.Node, forged.Seal = "attic", nil
	studio2 := &FeedSealer{name: "attic", key: studio.key, pub: studio.pub, bind: studio.bind}
	studio2.Seal(&forged)
	if err := verify(v, forged); !errors.Is(err, replica.ErrBadSeal) {
		t.Errorf("studio's key under attic's name: %v", err)
	}

	unsealed := e
	unsealed.Seal = nil
	if err := verify(v, unsealed); !errors.Is(err, replica.ErrUnsealed) {
		t.Errorf("no seal: %v", err)
	}
	stranger := e
	stranger.Stamp.Node = "garage"
	if err := verify(v, stranger); !errors.Is(err, replica.ErrUnknownWriter) {
		t.Errorf("a machine not known here: %v", err)
	}
}

// An add is sealed by the machine that added it, its removal by the one
// that removed it; each is checked against its own machine.
func TestFeedRemovalSealedByTheRemover(t *testing.T) {
	studio, studioCA, _ := sealerFor(t, "studio")
	attic, atticCA, _ := sealerFor(t, "attic")
	v := verifierOf(map[string]*CA{"studio": studioCA, "attic": atticCA})

	a := replica.Entry{Kind: replica.SetAdd, Collection: "project", Key: "p1/folders", Elem: "studio:/src",
		Stamp: clock.Timestamp{Wall: 100, Node: "studio"}}
	studio.Seal(&a)
	rm := replica.Remove([]replica.Entry{a}, "studio:/src", clock.Timestamp{Wall: 200, Node: "attic"})[0]
	attic.Seal(&rm)
	if rm.Seal != a.Seal || rm.RmSeal == nil {
		t.Fatalf("seals after the remove: %+v", rm)
	}
	if err := verify(v, rm); err != nil {
		t.Fatalf("the removed add: %v", err)
	}
	later := rm
	later.Removed.Wall = 300
	if err := verify(v, later); !errors.Is(err, replica.ErrBadSeal) {
		t.Errorf("another removal time: %v", err)
	}
	noRm := rm
	noRm.RmSeal = nil
	if err := verify(v, noRm); !errors.Is(err, replica.ErrUnsealed) {
		t.Errorf("a removal without its seal: %v", err)
	}
}

// A binding that doesn't check is remembered, so a stream of entries with
// it costs one CA check, not one each; the memory is bounded.
func TestFeedBadBindingsRemembered(t *testing.T) {
	studio, studioCA, _ := sealerFor(t, "studio")
	attic, atticCA, _ := sealerFor(t, "attic")
	v := verifierOf(map[string]*CA{"studio": studioCA, "attic": atticCA})
	es := make([]replica.Entry, 50)
	for i := range es {
		e := replica.Entry{Kind: replica.Register, Collection: "setting", Key: "k",
			Stamp: clock.Timestamp{Wall: int64(100 + i), Node: "studio"}, Value: json.RawMessage(`1`)}
		studio.Seal(&e)
		s := *e.Seal
		s.Bind = attic.bind // attic's binding, under studio's name
		e.Seal = &s
		es[i] = e
	}
	for i, err := range v.Verify(es) {
		if !errors.Is(err, replica.ErrBadSeal) {
			t.Fatalf("entry %d: %v", i, err)
		}
	}
	if len(v.failed) != 1 {
		t.Errorf("%d bad bindings remembered, want 1", len(v.failed))
	}
	for i := range maxFailedBindings + 10 {
		e := es[0]
		s := *e.Seal
		s.Bind = append([]byte{byte(i), byte(i >> 8)}, attic.bind...)
		e.Seal = &s
		_ = verify(v, e)
	}
	if len(v.failed) > maxFailedBindings {
		t.Errorf("%d bad bindings remembered, more than %d", len(v.failed), maxFailedBindings)
	}
}

// A seal made on an earlier start is current on the next one: the CA signs
// the binding afresh at every start, so the bindings differ, but they bind
// the same key to the same name under the same CA. Under another CA it
// isn't.
func TestFeedSealCurrentAcrossStarts(t *testing.T) {
	first, ca, ks := sealerFor(t, "studio")
	e := replica.Entry{Kind: replica.SetAdd, Collection: "project", Key: "k", Elem: "x",
		Stamp: clock.Timestamp{Wall: 1, Node: "studio"}, Deleted: true, Removed: clock.Timestamp{Wall: 2, Node: "studio"}}
	first.Seal(&e)
	second, err := LoadFeedSealer(ks, ca, "studio")
	if err != nil {
		t.Fatal(err)
	}
	if string(second.bind) == string(first.bind) {
		t.Log("the two bindings came out the same; the check below proves less")
	}
	if !second.Current(e.Seal) || !second.Current(e.RmSeal) {
		t.Error("a seal from the first start isn't current on the second")
	}
	if !second.Current(e.Seal) {
		t.Error("not current the second time asked (cached)")
	}

	other, _, _ := newCA(t)
	moved, err := LoadFeedSealer(ks, other, "studio")
	if err != nil {
		t.Fatal(err)
	}
	if moved.Current(e.Seal) || moved.Current(e.RmSeal) {
		t.Error("a seal bound by the old CA is current after the CA changed")
	}
	renamed, err := LoadFeedSealer(ks, ca, "attic")
	if err != nil {
		t.Fatal(err)
	}
	if renamed.Current(e.Seal) {
		t.Error("a seal bound to another name is current")
	}
	forged := *e.Seal
	forged.Bind = append([]byte(nil), forged.Bind...)
	forged.Bind[len(forged.Bind)-1] ^= 1
	if second.Current(&forged) {
		t.Error("a binding that doesn't check is current")
	}
}
