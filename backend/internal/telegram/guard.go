package telegram

import (
	"slices"
	"strconv"
	"time"
)

// The guard counts failed tries to get in: a wrong, expired or missing
// pairing code, or a /start or /link from an account that isn't paired.
// Each counts for the account and, in a group, for the group. Six within an
// hour of each other (a sliding window: the last six kept) open an alert: the waiting pairing code is cancelled, and the
// sender is ignored (no answer, even with a right code) for 24 hours, 24
// more for each try after, never past 7 days. An alert stays open until it
// is acknowledged on this computer. Limits are fixed here.
var (
	failWindow    = time.Hour
	failsToAlert  = 6
	ignoreFor     = 24 * time.Hour
	ignoreMax     = 7 * 24 * time.Hour
	forgetAfter   = 7 * 24 * time.Hour // a quiet sender with no open alert is forgotten
	botWideFails  = 20                 // more than this many in an hour, from anyone: one bot-wide alert
	botWideKeep   = 500                // bot-wide try times kept (the last hour only), so an attack can't grow the file
	maxSenders    = 200                // per bridge
	privateEvery  = 24 * time.Hour     // "This bot is private." once a day per sender
	botWideSender = "bot"
)

// Sender is one account or group that failed to get in, or "bot": every
// failed try. Names are anyone's text: cleaned and cut to 64 characters.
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

func userKey(id int64) string { return "user:" + strconv.FormatInt(id, 10) }
func chatKey(id int64) string { return "chat:" + strconv.FormatInt(id, 10) }

// Open: its alert waits to be acknowledged.
func (s *Sender) Open() bool { return s != nil && !s.AlertAt.IsZero() && s.AckedAt.Before(s.AlertAt) }

func (s *Sender) ignored(now time.Time) bool { return s != nil && now.Before(s.IgnoredUntil) }

func (c Config) sender(key string) *Sender {
	for i := range c.Senders {
		if c.Senders[i].Key == key {
			return &c.Senders[i]
		}
	}
	return nil
}

func (c *Config) senderFor(key, name string, now time.Time) *Sender {
	s := c.sender(key)
	if s == nil {
		c.Senders = append(c.Senders, Sender{Key: key})
		s = &c.Senders[len(c.Senders)-1]
	}
	if name = clip(clean(name), 64); name != "" {
		s.Name = name
	}
	return s
}

// ignore keeps a sender out from now, 24 hours more at each try, never past
// 7 days after it started.
func (s *Sender) ignore(now time.Time) {
	if !s.ignored(now) {
		s.IgnoredSince, s.IgnoredUntil = now, now.Add(ignoreFor)
		return
	}
	s.IgnoredUntil = s.IgnoredUntil.Add(ignoreFor)
	if end := s.IgnoredSince.Add(ignoreMax); s.IgnoredUntil.After(end) {
		s.IgnoredUntil = end
	}
}

// fail counts one failed try for key. It returns true when this try opens
// an alert: the last 6 tries all within an hour, or more than 20 in the
// last hour for the bot-wide count.
func (c *Config) fail(key, name string, now time.Time) bool {
	s := c.senderFor(key, name, now)
	s.Tries = append(s.Tries, now)
	if key == botWideSender {
		s.Tries = slices.DeleteFunc(s.Tries, func(at time.Time) bool { return now.Sub(at) >= failWindow })
		if len(s.Tries) > botWideKeep {
			s.Tries = slices.Clone(s.Tries[len(s.Tries)-botWideKeep:])
		}
	} else if len(s.Tries) > failsToAlert {
		s.Tries = slices.Clone(s.Tries[len(s.Tries)-failsToAlert:])
	}
	s.Fails = 0
	for _, at := range s.Tries {
		if now.Sub(at) < failWindow {
			s.Fails++
		}
	}
	s.Total++
	s.Last = now
	full := len(s.Tries) == failsToAlert && now.Sub(s.Tries[0]) < failWindow
	if key == botWideSender {
		if s.Fails > botWideFails && !s.Open() {
			s.AlertAt, s.AckedAt = now, time.Time{}
			return true
		}
		return false
	}
	if s.ignored(now) {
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

// block ignores a denied sender for 24 hours, with no alert.
func (c *Config) block(key, name string, now time.Time) {
	s := c.senderFor(key, name, now)
	s.Last = now
	s.ignore(now)
}

// ack closes key's alert ("": every open alert); the ignore lifts with
// time. It returns how many it closed.
func (c *Config) ack(key string, now time.Time) int {
	n := 0
	for i := range c.Senders {
		s := &c.Senders[i]
		if s.Open() && (key == "" || s.Key == key) {
			s.AckedAt = now
			n++
		}
	}
	return n
}

// prune forgets quiet senders (7 days, no open alert, not ignored), then
// the oldest ones beyond 200, keeping open alerts while it can.
func (c *Config) prune(now time.Time) {
	quiet := func(s Sender) bool { return !s.Open() && !s.ignored(now) }
	c.Senders = slices.DeleteFunc(c.Senders, func(s Sender) bool { return quiet(s) && now.Sub(s.Last) >= forgetAfter })
	for len(c.Senders) > maxSenders {
		drop := 0
		for i, s := range c.Senders {
			if quiet(s) != quiet(c.Senders[drop]) {
				if quiet(s) {
					drop = i
				}
				continue
			}
			if s.Last.Before(c.Senders[drop].Last) {
				drop = i
			}
		}
		c.Senders = slices.Delete(c.Senders, drop, drop+1)
	}
}

// Blocked is every sender ignored now with no open alert (acknowledged, or
// denied), soonest to lift first. For the local handler only: names and ids.
func (c Config) Blocked(now time.Time) []Sender {
	var out []Sender
	for _, s := range c.Senders {
		if s.ignored(now) && !s.Open() {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b Sender) int { return a.IgnoredUntil.Compare(b.IgnoredUntil) })
	return out
}

// Alerts is every open alert, oldest first.
func (c Config) Alerts() []Sender {
	var out []Sender
	for _, s := range c.Senders {
		if s.Open() {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b Sender) int { return a.AlertAt.Compare(b.AlertAt) })
	return out
}

// failed counts a failed try (b.mu not held) for the account and, in a
// group, the group, plus the bot-wide count. An alert cancels the waiting
// pairing code. A private chat gets "This bot is private." once a day; a
// group gets nothing.
func (b *Bridge) failed(m *Message) error {
	now := b.now()
	group := m.Chat.Type != "private"
	var alerts []string
	err := b.Update(func(c *Config) {
		if c.fail(userKey(m.From.ID), m.From.Name(), now) {
			alerts = append(alerts, userKey(m.From.ID))
		}
		if group && c.fail(chatKey(m.Chat.ID), m.Chat.Title, now) {
			alerts = append(alerts, chatKey(m.Chat.ID))
		}
		if c.fail(botWideSender, "", now) {
			alerts = append(alerts, botWideSender)
		}
		if len(alerts) > 0 {
			c.PairCode, c.PairUntil = "", time.Time{}
		}
		c.prune(now)
	})
	if err != nil {
		return err
	}
	for _, a := range alerts {
		if a == botWideSender {
			b.logf("alert: more than %d failed tries in an hour; the pairing code is cancelled", botWideFails)
		} else {
			b.logf("alert: %d failed tries in an hour from %s; ignored for 24 h, the pairing code is cancelled", failsToAlert, a)
		}
	}
	if len(alerts) > 0 {
		b.changed()
	}
	b.mu.Lock()
	cfg := b.cfg
	quiet := cfg.sender(userKey(m.From.ID)).ignored(now) || now.Sub(b.saidPrivate[m.From.ID]) < privateEvery
	if !group && !quiet {
		if b.saidPrivate == nil {
			b.saidPrivate = map[int64]time.Time{}
		}
		b.saidPrivate[m.From.ID] = now
	}
	b.mu.Unlock()
	if !group && !quiet {
		b.reply(b.context(), m.Chat.ID, txtPrivate)
	}
	return nil
}

// shut: the message comes from a sender that is ignored now, so nothing
// is answered. A /start or /link from it is still a failed try (each pushes
// the end out). The paired account is never ignored, except that its /link
// in a group that is (a denied one) goes unanswered too.
func (b *Bridge) shut(m *Message, cmd string) (bool, error) {
	now := b.now()
	cfg := b.Config()
	group := m.Chat.Type != "private"
	if cfg.UserID != 0 && m.From.ID == cfg.UserID {
		return group && cmd == "/link" && cfg.sender(chatKey(m.Chat.ID)).ignored(now), nil
	}
	if !cfg.sender(userKey(m.From.ID)).ignored(now) && !(group && cfg.sender(chatKey(m.Chat.ID)).ignored(now)) {
		return false, nil
	}
	if cmd == "/start" || cmd == "/link" {
		return true, b.failed(m)
	}
	return true, nil
}

func (b *Bridge) changed() {
	if b.Changed != nil {
		b.Changed()
	}
}
