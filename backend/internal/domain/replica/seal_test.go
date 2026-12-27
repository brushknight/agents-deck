package replica

import (
	"bytes"
	"encoding/json"
	"testing"
)

func aSeal(b byte) *Seal {
	return &Seal{Key: bytes.Repeat([]byte{b}, SealKey), Bind: []byte{b}, Sig: bytes.Repeat([]byte{b}, SealSig)}
}

// The same write, sealed, replaces a copy kept without the seal; a sealed
// copy is never replaced by an unsealed one. Either order ends sealed.
func TestMergeTakesTheSeal(t *testing.T) {
	r := reg("p1/name", `"web"`, ts(100, 0, "studio"))
	rs := r
	rs.Seal = aSeal(1)
	for _, order := range [][2]Entry{{r, rs}, {rs, r}} {
		got := mergeAll(order[0], order[1])[r.ID()]
		if got.Seal == nil {
			t.Errorf("register merged %v then %v: no seal", order[0].Seal != nil, order[1].Seal != nil)
		}
	}
	if _, changed := Merge(&rs, r); changed {
		t.Error("an unsealed copy changed a sealed one")
	}

	a := add("studio:/src", ts(50, 0, "studio"))
	as := a
	as.Seal = aSeal(2)
	rm := a
	rm.Deleted, rm.Removed, rm.RmSeal = true, ts(120, 0, "attic"), aSeal(3)
	rmUnsealed := rm
	rmUnsealed.RmSeal = nil
	for _, es := range [][]Entry{{a, as, rm}, {rm, as, a}, {rmUnsealed, rm, as}, {as, rmUnsealed, rm}} {
		got := mergeAll(es...)[a.ID()]
		if got.Seal == nil || got.RmSeal == nil || !got.Deleted {
			t.Errorf("add merged: %+v", got)
		}
	}
	later := rm
	later.Removed, later.RmSeal = ts(130, 0, "garage"), aSeal(4)
	got := mergeAll(rm, later)[a.ID()]
	if got.Removed != later.Removed || got.RmSeal != later.RmSeal {
		t.Errorf("the later removal keeps its own seal: %+v", got)
	}
}

func TestCheckSeals(t *testing.T) {
	r := reg("p1/name", `"web"`, ts(100, 0, "studio"))
	r.Seal = aSeal(1)
	if err := Check(r); err != nil {
		t.Errorf("a sealed register: %v", err)
	}
	short := r
	short.Seal = &Seal{Key: []byte{1}, Bind: []byte{1}, Sig: bytes.Repeat([]byte{1}, SealSig)}
	if Check(short) == nil {
		t.Error("a seal with a short key passed")
	}
	rmOnReg := r
	rmOnReg.RmSeal = aSeal(2)
	if Check(rmOnReg) == nil {
		t.Error("a removal seal on a register passed")
	}
}

// What is signed of a value doesn't depend on how it was escaped or
// spaced on the way, and an escaped backslash stays one.
func TestCanonicalValue(t *testing.T) {
	for in, want := range map[string]string{
		`"a <b> & c"`:                         `"a <b> & c"`,
		`"a \u003cb\u003e \u0026 c"`:          `"a <b> & c"`,
		`{ "x" : [1, 2] }`:                    `{"x":[1,2]}`,
		`"\\u003c stays"`:                     `"\\u003c stays"`,
		`"\u2028\u2029"`:                      "\"\u2028\u2029\"",
		`"\u00e9 is left as written: \u0041"`: `"\u00e9 is left as written: \u0041"`,
	} {
		if got := string(CanonicalValue(json.RawMessage(in))); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}
