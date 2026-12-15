package chat

import (
	"slices"
	"strconv"
	"time"
)

// The guard counts failed tries to get in: a wrong, expired or missing
// pairing code, or a /start or /link from an account that isn't paired.
// Each counts for the account and, in a group, for the group. Six within an
// hour of each other (a sliding window: the last six kept) open an alert:
// the waiting pairing code is cancelled, and the sender is ignored (no
// answer, even with a right code) for 24 hours, 24 more for each try after,
// never past 7 days. An alert stays open until it is acknowledged on this
// computer. Limits are fixed here.
const (
	FailWindow    = time.Hour
	FailsToAlert  = 6
	IgnoreFor     = 24 * time.Hour
	IgnoreMax     = 7 * 24 * time.Hour
	ForgetAfter   = 7 * 24 * time.Hour // a quiet sender with no open alert is forgotten
	BotWideFails  = 20                 // more than this many in an hour, from anyone: one bot-wide alert
	BotWideKeep   = 500                // bot-wide try times kept (the last hour only), so an attack can't grow the file
	MaxSenders    = 200                // per bot
	BotWideSender = "bot"
)

// Sender is one account or group that failed to get in, or "bot": every
// failed try. Names are anyone's text: cleaned and cut to 64 bytes.
type Sender struct {
	Key          string      `json:"key"` // user:<id>, chat:<id> or bot
	Name         string      `json:"name,omitempty"`
	Fails        int         `json:"fails"` // in the last hour
	Total        int         `json:"total"`
	Tries        []time.Time `json:"tries"` // the last 6, oldest first (bot: those in the last hour, at most 500)
	Last         time.Time   `json:"last"`
	IgnoredSince time.Time   `json:"ignoredSince,omitzero"`
	IgnoredUntil time.Time   `json:"ignoredUntil,omitzero"`
	AlertAt      time.Time   `json:"alertAt,omitzero"`
	AckedAt      time.Time   `json:"ackedAt,omitzero"`
}

// UserKey is an account's key; ChatKey a group's.
func UserKey(id int64) string { return "user:" + strconv.FormatInt(id, 10) }
func ChatKey(id int64) string { return "chat:" + strconv.FormatInt(id, 10) }

// Open: its alert waits to be acknowledged.
func (s *Sender) Open() bool { return s != nil && !s.AlertAt.IsZero() && s.AckedAt.Before(s.AlertAt) }

// Ignored: nothing it sends is answered now.
func (s *Sender) Ignored(now time.Time) bool { return s != nil && now.Before(s.IgnoredUntil) }

// ignore keeps a sender out from now, 24 hours more at each try, never past
// 7 days after it started.
func (s *Sender) ignore(now time.Time) {
	if !s.Ignored(now) {
		s.IgnoredSince, s.IgnoredUntil = now, now.Add(IgnoreFor)
		return
	}
	s.IgnoredUntil = s.IgnoredUntil.Add(IgnoreFor)
	if end := s.IgnoredSince.Add(IgnoreMax); s.IgnoredUntil.After(end) {
		s.IgnoredUntil = end
	}
}

// Senders is every sender a bot keeps.
type Senders []Sender

// Find is the sender with key, or nil.
func (ss Senders) Find(key string) *Sender {
	for i := range ss {
		if ss[i].Key == key {
			return &ss[i]
		}
	}
	return nil
}

func (ss *Senders) of(key, name string) *Sender {
	s := ss.Find(key)
	if s == nil {
		*ss = append(*ss, Sender{Key: key})
		s = &(*ss)[len(*ss)-1]
	}
	if name = Clip(Clean(name), 64); name != "" {
		s.Name = name
	}
	return s
}

// Fail counts one failed try for key. It returns true when this try opens
// an alert: the last 6 tries all within an hour, or more than 20 in the
// last hour for the bot-wide count.
func (ss *Senders) Fail(key, name string, now time.Time) bool {
	s := ss.of(key, name)
	s.Tries = append(s.Tries, now)
	if key == BotWideSender {
		s.Tries = slices.DeleteFunc(s.Tries, func(at time.Time) bool { return now.Sub(at) >= FailWindow })
		if len(s.Tries) > BotWideKeep {
			s.Tries = slices.Clone(s.Tries[len(s.Tries)-BotWideKeep:])
		}
	} else if len(s.Tries) > FailsToAlert {
		s.Tries = slices.Clone(s.Tries[len(s.Tries)-FailsToAlert:])
	}
	s.Fails = 0
	for _, at := range s.Tries {
		if now.Sub(at) < FailWindow {
			s.Fails++
		}
	}
	s.Total++
	s.Last = now
	full := len(s.Tries) == FailsToAlert && now.Sub(s.Tries[0]) < FailWindow
	if key == BotWideSender {
		if s.Fails > BotWideFails && !s.Open() {
			s.AlertAt, s.AckedAt = now, time.Time{}
			return true
		}
		return false
	}
	if s.Ignored(now) {
		s.ignore(now)
		return false
	}
	if full {
		s.ignore(now)
		s.AlertAt, s.AckedAt = now, time.Time{}
		return true
	}
	return false
}

// Block ignores a denied sender for 24 hours, with no alert.
func (ss *Senders) Block(key, name string, now time.Time) {
	s := ss.of(key, name)
	s.Last = now
	s.ignore(now)
}

// Ack closes key's alert ("": every open alert); the ignore lifts with
// time. It returns how many it closed.
func (ss Senders) Ack(key string, now time.Time) int {
	n := 0
	for i := range ss {
		s := &ss[i]
		if s.Open() && (key == "" || s.Key == key) {
			s.AckedAt = now
			n++
		}
	}
	return n
}

// Prune forgets quiet senders (7 days, no open alert, not ignored), then
// the oldest ones beyond 200, keeping open alerts while it can.
func (ss *Senders) Prune(now time.Time) {
	quiet := func(s Sender) bool { return !s.Open() && !s.Ignored(now) }
	*ss = slices.DeleteFunc(*ss, func(s Sender) bool { return quiet(s) && now.Sub(s.Last) >= ForgetAfter })
	for len(*ss) > MaxSenders {
		all := *ss
		drop := 0
		for i, s := range all {
			if quiet(s) != quiet(all[drop]) {
				if quiet(s) {
					drop = i
				}
				continue
			}
			if s.Last.Before(all[drop].Last) {
				drop = i
			}
		}
		*ss = slices.Delete(all, drop, drop+1)
	}
}

// Blocked is every sender ignored now with no open alert (acknowledged, or
// denied), soonest to lift first.
func (ss Senders) Blocked(now time.Time) []Sender {
	var out []Sender
	for _, s := range ss {
		if s.Ignored(now) && !s.Open() {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b Sender) int { return a.IgnoredUntil.Compare(b.IgnoredUntil) })
	return out
}

// Alerts is every open alert, oldest first.
func (ss Senders) Alerts() []Sender {
	var out []Sender
	for _, s := range ss {
		if s.Open() {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b Sender) int { return a.AlertAt.Compare(b.AlertAt) })
	return out
}
