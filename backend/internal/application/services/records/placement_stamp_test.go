package records_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/application/services/records"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
)

type rcTrust struct {
	m   map[string]records.Trusted
	err error
}

func (f *rcTrust) Load() (map[string]records.Trusted, error) { return f.m, f.err }
func (f *rcTrust) Save(m map[string]records.Trusted) error {
	f.m = map[string]records.Trusted{}
	for k, v := range m {
		f.m[k] = v
	}
	return nil
}

func stampOf(t *testing.T, m *machine, key string) clock.Timestamp {
	all, err := m.f.ListStamped(records.CollSettings)
	must(t, err)
	return all[key].Stamp
}

func push(t *testing.T, m *machine, ts clock.Timestamp, val string, upto int64) {
	v, _ := json.Marshal(val)
	_, err := m.f.Apply("evil", feed.Batch{Epoch: "evil-e2", From: upto - 1, Upto: upto, Entries: []replica.Entry{
		{Kind: replica.Register, Collection: records.CollSettings, Key: records.SettingStartOn, Stamp: ts, Value: v},
	}})
	must(t, err)
}

// A trusted rule; a forged write with its very stamp and another value,
// then one with a copied stamp one tick later: neither keeps trust on
// another value.
func TestSameOrCopiedStamp(t *testing.T) {
	studio := newMachine(t, "studio", "evil")
	studio.settings.KeepTrust(&rcTrust{})
	must(t, studio.settings.SetStartOn("attic"))
	s := stampOf(t, studio, records.SettingStartOn)
	push(t, studio, s, "evil", 1)
	r := studio.settings.Placement()
	t.Logf("same stamp: %+v", r)
	if r.Default == "evil" && r.Writers[""].Trusted {
		t.Errorf("same stamp, other value, still trusted")
	}
	s2 := s
	s2.Logical++
	push(t, studio, s2, "evil", 2)
	r = studio.settings.Placement()
	t.Logf("copied stamp +1: %+v", r)
	if r.Default == "evil" && r.Writers[""].Trusted {
		t.Errorf("copied stamp, other value, trusted")
	}
}

// A trust file that can't be read trusts nothing; a missing one too.
func TestTrustFileFailsClosed(t *testing.T) {
	studio := newMachine(t, "studio", "evil")
	f := &rcTrust{}
	studio.settings.KeepTrust(f)
	must(t, studio.settings.SetStartOn("attic"))
	if !studio.settings.Placement().Writers[""].Trusted {
		t.Fatal("own write not trusted")
	}
	studio.settings.KeepTrust(&rcTrust{m: f.m, err: errors.New("bad json")})
	if studio.settings.Placement().Writers[""].Trusted {
		t.Errorf("corrupt trust file still trusts")
	}
	studio.settings.KeepTrust(&rcTrust{})
	if studio.settings.Placement().Writers[""].Trusted {
		t.Errorf("missing trust file still trusts")
	}
}

// A trust file that can't be read now is never saved over: trusting a rule
// says so instead.
func TestTrustFileUnreadableIsNotSavedOver(t *testing.T) {
	studio := newMachine(t, "studio", "evil")
	f := &rcTrust{m: map[string]records.Trusted{"kept": {}}, err: errors.New("too many open files")}
	studio.settings.KeepTrust(f)
	if err := studio.settings.SetStartOn("attic"); err == nil {
		t.Error("trusted a rule with the trust file unreadable")
	}
	if _, ok := f.m["kept"]; !ok || len(f.m) != 1 {
		t.Fatalf("the trust file was saved over: %v", f.m)
	}
}
