package records

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/placement"
	"github.com/brushknight/agents-deck/backend/internal/domain/project"
)

// Which placement rules this machine trusts. Any machine of the workspace
// writes the rules. Every entry is sealed, so a rule's stamp names the
// machine that really wrote it; still, a rule another machine wrote moves
// starts here only with this machine's own consent. So trust is kept here,
// never on the feed: for each rule this
// machine set, or the person here confirmed, the rule's stamp and the
// hash of its value as they were then. A rule counts as trusted only
// while the register on the feed still has both: a rule written again,
// by anyone, or a write that reuses the stamp with another value, needs
// confirming again.

// Trusted is one rule as this machine trusts it.
type Trusted struct {
	Stamp clock.Timestamp `json:"stamp"`
	Hash  string          `json:"hash"` // SHA-256 of the register's value, hex
}

// TrustFile keeps the trusted rules across restarts (a 0600 file in the
// data folder).
type TrustFile interface {
	Load() (map[string]Trusted, error)
	Save(map[string]Trusted) error
}

type trust struct {
	mu     sync.Mutex
	file   TrustFile
	loaded bool
	m      map[string]Trusted
}

// KeepTrust keeps the rules this machine trusts in f, reading what it
// kept before.
func (s *Settings) KeepTrust(f TrustFile) {
	s.trust.mu.Lock()
	defer s.trust.mu.Unlock()
	s.trust.file, s.trust.loaded = f, false
}

// get is the trusted rules (a copy).
func (t *trust) get() map[string]Trusted {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.load()
	out := make(map[string]Trusted, len(t.m))
	for k, v := range t.m {
		out[k] = v
	}
	return out
}

func (t *trust) load() {
	if t.loaded {
		return
	}
	t.loaded = true
	t.m = map[string]Trusted{}
	if t.file == nil {
		return
	}
	m, err := t.file.Load()
	if err != nil {
		// None is trusted for now; read again next time, and not saved
		// over meanwhile (change).
		log.Printf("settings: the placement rules this machine trusts can't be read, so none is trusted: %v", err)
		t.loaded = false
		return
	}
	for k, v := range m {
		t.m[k] = v
	}
}

// change applies fn to the trusted rules and keeps them. A save that
// fails changes nothing, in memory either: what this machine trusts is
// what its file says, so a restart never trusts less (or more) than it
// showed.
func (t *trust) change(fn func(m map[string]Trusted)) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.load()
	if !t.loaded {
		return errors.New("the placement rules this machine trusts can't be read now, so they are left as they are")
	}
	next := make(map[string]Trusted, len(t.m))
	for k, v := range t.m {
		next[k] = v
	}
	fn(next)
	if t.file != nil {
		if err := t.file.Save(next); err != nil {
			return err
		}
	}
	t.m = next
	return nil
}

func hashOf(raw []byte) string {
	h := sha256.Sum256(bytes.TrimSpace(raw))
	return hex.EncodeToString(h[:])
}

// isRule says whether key is a placement rule's register.
func isRule(key string) bool { return key == SettingStartOn || strings.HasPrefix(key, settingStartTag) }

// trustNow trusts the rule at key as it is on the feed now, when its value
// is still want (what this machine just wrote).
func (s *Settings) trustNow(key, want string) error {
	all, err := s.feed.ListStamped(CollSettings)
	if err != nil {
		return err
	}
	st, ok := all[key]
	var v string
	if !ok || json.Unmarshal(st.Value, &v) != nil || v != want {
		return nil // already written again: not trusted
	}
	return s.trust.change(func(m map[string]Trusted) { m[key] = Trusted{Stamp: st.Stamp, Hash: hashOf(st.Value)} })
}

// Placement is the workspace's placement rules, checked: what is on the
// feed was written by any machine of the workspace, so a value that isn't
// a machine's name or a valid tag is left out (placement.Rules.Clean).
// Each rule says the machine its stamp names and when, and whether this
// machine trusts it (trust, above).
func (s *Settings) Placement() placement.Rules {
	var r placement.Rules
	all, err := s.feed.ListStamped(CollSettings)
	if err != nil {
		log.Printf("settings: reading the shared feed: %v", err)
	}
	trusted := s.trust.get()
	put := func(rule, key string, st feed.Stamped) {
		w := placement.Writer{Machine: st.Stamp.Node, Stamp: st.Stamp, Key: key}
		if st.Stamp.Wall > 0 {
			w.At = time.UnixMilli(st.Stamp.Wall)
		}
		t, ok := trusted[key]
		w.Trusted = ok && t.Stamp == st.Stamp && t.Hash == hashOf(st.Value)
		if r.Writers == nil {
			r.Writers = map[string]placement.Writer{}
		}
		r.Writers[rule] = w
	}
	for k, st := range all {
		var m string
		if !isRule(k) || json.Unmarshal(st.Value, &m) != nil || m == "" {
			continue
		}
		if k == SettingStartOn {
			r.Default = m
			put("", k, st)
			continue
		}
		tag := strings.TrimPrefix(k, settingStartTag)
		if r.Tags == nil {
			r.Tags = map[string]string{}
		}
		r.Tags[tag] = m
		put(tag, k, st)
	}
	return r.Clean(project.ValidTag)
}

// ConfirmRules trusts each rule given, if it still has the stamp it was
// shown with; the others are skipped, with why.
func (s *Settings) ConfirmRules(want []placement.Confirm) (confirmed []string, skipped []placement.Skipped, err error) {
	all, err := s.feed.ListStamped(CollSettings)
	if err != nil {
		return nil, nil, err
	}
	add := map[string]Trusted{}
	for _, c := range want {
		st, ok := all[c.Rule]
		switch {
		case !isRule(c.Rule):
			skipped = append(skipped, placement.Skipped{Rule: c.Rule, Why: "not a placement rule"})
		case !ok:
			skipped = append(skipped, placement.Skipped{Rule: c.Rule, Why: "it is gone"})
		case st.Stamp != c.Stamp:
			skipped = append(skipped, placement.Skipped{Rule: c.Rule, Why: "it was written again since it was shown: look at it again"})
		default:
			add[c.Rule] = Trusted{Stamp: st.Stamp, Hash: hashOf(st.Value)}
			confirmed = append(confirmed, c.Rule)
		}
	}
	if len(add) == 0 {
		return confirmed, skipped, nil
	}
	return confirmed, skipped, s.trust.change(func(m map[string]Trusted) {
		for k, v := range add {
			m[k] = v
		}
	})
}

// DropRules removes each rule given that still has the stamp it was shown
// with (agentctl machines start-on --drop), and names the ones it skipped:
// one written again since, or gone. Only rules a person named go: no
// machine decides by itself that a rule's machine is gone, since a machine
// may not know every member of the workspace.
func (s *Settings) DropRules(want []placement.Confirm) (dropped []string, skipped []placement.Skipped, err error) {
	all, err := s.feed.ListStamped(CollSettings)
	if err != nil {
		return nil, nil, err
	}
	var ops []feed.Op
	for _, c := range want {
		st, ok := all[c.Rule]
		switch {
		case !isRule(c.Rule):
			skipped = append(skipped, placement.Skipped{Rule: c.Rule, Why: "not a placement rule"})
		case !ok:
			skipped = append(skipped, placement.Skipped{Rule: c.Rule, Why: "it is gone"})
		case st.Stamp != c.Stamp:
			skipped = append(skipped, placement.Skipped{Rule: c.Rule, Why: "it was written again since it was shown: look at it again"})
		default:
			ops = append(ops, feed.DeleteOp(CollSettings, c.Rule))
			dropped = append(dropped, c.Rule)
		}
	}
	if len(ops) == 0 {
		return dropped, skipped, nil
	}
	return dropped, skipped, s.feed.Do(ops...)
}

// ConfirmPlacement confirms every rule as it is now (for tests and a
// caller that has just shown them all), and gives how many it trusted
// that it didn't before.
func (s *Settings) ConfirmPlacement() (int, error) {
	r := s.Placement()
	var want []placement.Confirm
	for _, w := range r.Writers {
		if !w.Trusted {
			want = append(want, placement.Confirm{Rule: w.Key, Stamp: w.Stamp})
		}
	}
	got, _, err := s.ConfirmRules(want)
	return len(got), err
}

// Rename is records.Rename for this machine, carrying its trust over: a
// rule it trusted before the rename, rewritten to the new name, stays
// trusted.
func (s *Settings) Rename(from []string, new string) (Renamed, error) {
	before := s.Placement().Writers
	out, keys, err := rename(s.feed, from, new)
	if err != nil {
		return out, err
	}
	for _, key := range keys {
		for _, w := range before {
			if w.Key == key && w.Trusted {
				if err := s.trustNow(key, new); err != nil {
					return out, err
				}
			}
		}
	}
	return out, nil
}
