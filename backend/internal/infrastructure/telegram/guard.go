package telegram

import (
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/botapi"
	chatrule "github.com/brushknight/agents-deck/backend/internal/domain/chat"
)

// The guard's rules (chat.Senders): failed tries to get in, the alert they
// open and how long a sender is ignored. What is fixed here is how often a
// private chat hears the bot is private.
const (
	privateEvery  = 24 * time.Hour // "This bot is private." once a day per sender
	botWideSender = chatrule.BotWideSender
)

func userKey(id int64) string { return chatrule.UserKey(id) }
func chatKey(id int64) string { return chatrule.ChatKey(id) }

// sender is a kept sender as the bridge reads it; nil when there is none.
type sender struct{ *chatrule.Sender }

func (s *sender) Open() bool                 { return s != nil && s.Sender.Open() }
func (s *sender) ignored(now time.Time) bool { return s != nil && s.Sender.Ignored(now) }

func (c Config) sender(key string) *sender {
	if s := chatrule.Senders(c.Senders).Find(key); s != nil {
		return &sender{s}
	}
	return nil
}

// fail counts one failed try for key (chat.Senders.Fail): true when it
// opens an alert.
func (c *Config) fail(key, name string, now time.Time) bool {
	return (*chatrule.Senders)(&c.Senders).Fail(key, name, now)
}

// block ignores a denied sender for 24 hours, with no alert.
func (c *Config) block(key, name string, now time.Time) {
	(*chatrule.Senders)(&c.Senders).Block(key, name, now)
}

// ack closes key's alert ("": every open alert). It returns how many it
// closed.
func (c *Config) ack(key string, now time.Time) int { return chatrule.Senders(c.Senders).Ack(key, now) }

// prune forgets quiet senders, then the oldest ones beyond 200.
func (c *Config) prune(now time.Time) { (*chatrule.Senders)(&c.Senders).Prune(now) }

// Blocked is every sender ignored now with no open alert (acknowledged, or
// denied), soonest to lift first. For the local handler only: names and ids.
func (c Config) Blocked(now time.Time) []chatrule.Sender {
	return chatrule.Senders(c.Senders).Blocked(now)
}

// Alerts is every open alert, oldest first.
func (c Config) Alerts() []chatrule.Sender { return chatrule.Senders(c.Senders).Alerts() }

// failed counts a failed try (b.mu not held) for the account and, in a
// group, the group, plus the bot-wide count. An alert cancels the waiting
// pairing code. A private chat gets "This bot is private." once a day; a
// group gets nothing.
func (b *Bridge) failed(m *botapi.Message) error {
	now := b.now()
	group := m.Chat.Type != "private"
	var alerts []string
	err := b.Update(func(c *Config) {
		c.rule(func(k *chatrule.Book) {
			alerts = k.Failed(m.From.ID, m.From.Name(), m.Chat.ID, m.Chat.Title, group, now)
		})
	})
	if err != nil {
		return err
	}
	for _, a := range alerts {
		if a == botWideSender {
			b.logf("alert: more than %d failed tries in an hour; the pairing code is cancelled", chatrule.BotWideFails)
		} else {
			b.logf("alert: %d failed tries in an hour from %s; ignored for 24 h, the pairing code is cancelled", chatrule.FailsToAlert, a)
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

func (b *Bridge) changed() {
	if b.Changed != nil {
		b.Changed()
	}
}
