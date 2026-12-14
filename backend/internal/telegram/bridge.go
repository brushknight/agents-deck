package telegram

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/botapi"
)

// Config is one bridge's settings and progress. It holds no secret: the bot
// token is in the keystore.
type Config struct {
	ID              string    `json:"id"`                   // a short name: "default", "design"…
	UserID          int64     `json:"userId,omitempty"`     // the one Telegram account this bridge listens to
	UserName        string    `json:"userName,omitempty"`   // its name, for the prompt's first line
	Agent           string    `json:"agent,omitempty"`      // before pairing only: the agent the private chat will go to
	AgentTitle      string    `json:"agentTitle,omitempty"` // its title, last known
	DebounceSeconds int       `json:"debounceSeconds,omitempty"`
	Offset          int64     `json:"offset,omitempty"` // the next Telegram update to read
	PairCode        string    `json:"pairCode,omitempty"`
	PairUntil       time.Time `json:"pairUntil,omitempty"`
	// Chats: the private chat (once paired) and the groups linked with /link.
	Chats []ChatLink `json:"chats,omitempty"`
	// Senders: accounts and groups that failed to get in (guard.go).
	Senders []Sender `json:"senders,omitempty"`
}

// Result is how the deck took a prompt.
type Result struct {
	Queued   bool   // false: typed in now
	Position int    // queued: its place in the agent's queue (1 = next)
	ID       string // queued: its id in the queue, for InQueue
}

// AgentInfo is what the bridge knows about its linked agent.
type AgentInfo struct {
	Title  string
	Status string
	Queued int
	Ended  bool // exited: prompts can't go in
}

// Timings, variables so tests can shorten them.
var (
	DefaultDebounce = 8 * time.Second
	maxWait         = 60 * time.Second // a batch closes at the latest this long after its first message
	retryDeliver    = time.Minute      // a delivery that failed (not held) is tried again after this
	pollTimeout     = 50 * time.Second
	followEvery     = 4 * time.Second  // a queued batch's place is checked, and typing… sent, this often
	followQueued    = 12 * time.Hour   // a batch's place in line is followed this long at most
	followTyping    = 30 * time.Minute // typing… shows this long at most
	followGrace     = 15 * time.Second // a turn that doesn't start working by then shows no typing…
)

const (
	maxBatch   = 30 // a batch closes at once with this many messages
	PairTTL    = 10 * time.Minute
	awaitEvery = 10 * time.Minute // a chat waiting for approval is told so at most this often
)

// Bridge is one bot bound to one Telegram account. Each of its chats (the
// private chat, groups) goes to its own agent. Set its fields, then Run it.
type Bridge struct {
	API     botapi.BotAPI
	Inbox   string // <data>/telegram/<id>/inbox
	Deliver func(agent, text string) (Result, error)
	Agent   func(id string) (AgentInfo, bool)
	// InQueue: a queued prompt's place in its agent's queue (1 = next);
	// false once it left the queue (its turn started). Optional.
	InQueue func(agent, id string) (int, bool)
	Save    func(Config) error // persists the config (offset, pairing, link)
	Limit   int                // the longest prompt the deck takes, in bytes
	Logf    func(format string, args ...any)
	// Changed: a chat asked for approval or an alert opened. Optional.
	Changed func()
	Now     func() time.Time

	mu       sync.Mutex
	cfg      Config
	chats    map[int64]*chatQ // each chat's open and waiting batches
	lost     []int64          // chats with a batch set aside on load, not told yet
	botID    int64
	ctx      context.Context
	lastErr  string
	errSince time.Time // when the current error started
	retryAt  time.Time // the next try after it
	ignored  int
	loaded   bool

	ignoredDay   string // the day ignoredToday counts
	ignoredToday int

	saidAwait   map[int64]time.Time // when each waiting chat was last told it waits
	saidFirst   map[int64]time.Time // when each waiting account was last told to approve its direct chat first
	saidPrivate map[int64]time.Time // when each account was last told the bot is private

	work sync.Mutex // closing and delivering batches, one at a time

	// stopped: Stop was called; no timer or background job starts after it.
	stopped bool
	quit    chan struct{}  // closed by Stop: a job that waits gives up
	jobs    sync.WaitGroup // running timer callbacks and background jobs
}

// NewBridge is a bridge for cfg; set its fields, then Load or Run it. A
// paired cfg always has its private chat.
func NewBridge(cfg Config) *Bridge {
	cfg = cfg.clone()
	cfg.ensureDM(time.Now())
	return &Bridge{cfg: cfg, quit: make(chan struct{})}
}

// begin counts one more background job, unless the bridge has stopped
// (false: don't run it). Stop waits for every job counted.
func (b *Bridge) begin() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stopped {
		return false
	}
	b.jobs.Add(1)
	return true
}

// after runs f once d has passed, as a background job; not at all once the
// bridge has stopped.
func (b *Bridge) after(d time.Duration, f func()) *time.Timer {
	return time.AfterFunc(d, func() {
		if !b.begin() {
			return
		}
		defer b.jobs.Done()
		f()
	})
}

// spawn runs f in its own goroutine, as a background job; not at all once
// the bridge has stopped. Not with b.mu held.
func (b *Bridge) spawn(f func()) {
	if !b.begin() {
		return
	}
	go func() {
		defer b.jobs.Done()
		f()
	}()
}

// Stop stops the bridge's timers and waits for the work they or its other
// background jobs already started (a delivery, saving a batch). Nothing
// starts after it: an open batch stays open on disk and a waiting one waits,
// for the next bridge that loads the inbox. Run should have returned, or
// its context ended, first. Safe to call more than once.
func (b *Bridge) Stop() {
	b.mu.Lock()
	if !b.stopped {
		b.stopped = true
		close(b.quit)
	}
	for _, q := range b.chats {
		if q.timer != nil {
			q.timer.Stop()
		}
		if q.retry != nil {
			q.retry.Stop()
		}
	}
	b.mu.Unlock()
	b.jobs.Wait()
}

func (b *Bridge) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

func (b *Bridge) logf(format string, args ...any) {
	format = "telegram " + b.cfg.ID + ": " + format
	args = briefArgs(args) // files by base name: no folder, no chat id
	if b.Logf != nil {
		b.Logf(format, args...)
		return
	}
	log.Printf(format, args...)
}

func (b *Bridge) debounce() time.Duration {
	if b.cfg.DebounceSeconds > 0 {
		return time.Duration(b.cfg.DebounceSeconds) * time.Second
	}
	return DefaultDebounce
}

func (b *Bridge) context() context.Context {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ctx != nil {
		return b.ctx
	}
	return context.Background()
}

// Load reads the inbox: an open batch resumes, ready and held ones wait in
// order. Safe to call more than once.
func (b *Bridge) Load() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.loaded {
		return nil
	}
	all, err := loadBatches(b.Inbox, func(chat int64) {
		if !slices.Contains(b.lost, chat) {
			b.lost = append(b.lost, chat)
		}
	})
	if err != nil {
		return err
	}
	for _, bt := range all {
		q := b.q(bt.Chat)
		if bt.State == stateOpen {
			if q.open != nil { // two open ones (shouldn't happen): the older goes first, as it is
				q.open.State = stateReady
				q.queue = append(q.queue, q.open)
			}
			q.open = bt
		} else {
			q.queue = append(q.queue, bt)
		}
	}
	b.loaded = true
	for id, q := range b.chats {
		if q.open != nil {
			q.timer = b.after(b.debounce(), func() { b.closeOpen(id) })
		}
	}
	return nil
}

// tellLost tells each approved chat that had a batch set aside on load
// that its message is gone, once.
func (b *Bridge) tellLost(ctx context.Context) {
	b.mu.Lock()
	chats := b.lost
	b.lost = nil
	cfg := b.cfg.clone()
	b.mu.Unlock()
	for _, chat := range chats {
		if !cfg.chat(chat).IsApproved() {
			continue
		}
		b.logf("telling chat %d a batch it sent couldn't be read", chat)
		b.reply(ctx, chat, txtLost)
	}
}

// Status is a bridge's config plus how many messages are arriving, how many
// batches are held or waiting to go, and its last error.
type Status struct {
	Config
	Pending int `json:"pending,omitempty"`
	Held    int `json:"held,omitempty"`
	Waiting int `json:"waiting,omitempty"`
	Ignored int `json:"ignored,omitempty"` // messages from accounts that aren't paired, since the service started
	// IgnoredToday: the same, today only.
	IgnoredToday int    `json:"ignoredToday,omitempty"`
	Error        string `json:"error,omitempty"`
	// ErrorSince: when the current error started; RetryAt: the next try.
	ErrorSince time.Time `json:"errorSince,omitzero"`
	RetryAt    time.Time `json:"retryAt,omitzero"`
	// HeldSince: when the oldest held batch came in; zero with none held.
	HeldSince time.Time `json:"heldSince,omitzero"`
	// HeldMessages: how many messages the held batches hold.
	HeldMessages int `json:"heldMessages,omitempty"`
	// ChatStatus: each chat, with its own counts (the ones above add them up).
	ChatStatus []ChatStatus `json:"chatStatus,omitempty"`
}

// ChatStatus is one chat and its batches.
type ChatStatus struct {
	ChatLink
	Pending      int       `json:"pending,omitempty"`
	Held         int       `json:"held,omitempty"`
	Waiting      int       `json:"waiting,omitempty"`
	Ignored      int       `json:"ignored,omitempty"`
	HeldSince    time.Time `json:"heldSince,omitzero"`
	HeldMessages int       `json:"heldMessages,omitempty"`
	// Failed: batches whose delivery failed and will be tried again;
	// FailedSince: when the oldest of them came in.
	Failed      int       `json:"failed,omitempty"`
	FailedSince time.Time `json:"failedSince,omitzero"`
	Last        *Delivery `json:"last,omitempty"`       // the newest delivery
	AgentEnded  bool      `json:"agentEnded,omitempty"` // its agent has exited or left the deck
}

// count adds a chat's batches to a status.
func (cs *ChatStatus) count(q *chatQ) {
	if q == nil {
		return
	}
	cs.Ignored = q.ignored
	if q.open != nil {
		cs.Pending = len(q.open.Messages)
	}
	cs.countBatches(q.queue)
}

func (cs *ChatStatus) countBatches(bts []*Batch) {
	for _, bt := range bts {
		switch bt.State {
		case stateHeld:
			cs.Held++
			cs.HeldMessages += len(bt.Messages)
			if cs.HeldSince.IsZero() || bt.Opened.Before(cs.HeldSince) {
				cs.HeldSince = bt.Opened
			}
		case stateOpen:
		default:
			cs.Waiting++
			if bt.Error != "" {
				cs.Failed++
				if cs.FailedSince.IsZero() || bt.Opened.Before(cs.FailedSince) {
					cs.FailedSince = bt.Opened
				}
			}
		}
	}
}

// chatStatuses is every chat of cfg with its counts, from q.
func chatStatuses(cfg Config, q func(int64) *chatQ) []ChatStatus {
	out := make([]ChatStatus, 0, len(cfg.Chats))
	for _, l := range cfg.Chats {
		cs := ChatStatus{ChatLink: l}
		cs.count(q(l.ChatID))
		out = append(out, cs)
	}
	return out
}

// Status reports the bridge.
func (b *Bridge) Status() Status {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := Status{Config: b.cfg.clone(), Error: b.lastErr, Ignored: b.ignored, ErrorSince: b.errSince, RetryAt: b.retryAt}
	if b.ignoredDay == b.now().Format("2006-01-02") {
		s.IgnoredToday = b.ignoredToday
	}
	s.ChatStatus = chatStatuses(b.cfg, func(id int64) *chatQ { return b.chats[id] })
	for _, id := range b.chatIDs() {
		var cs ChatStatus
		cs.count(b.chats[id])
		s.Pending += cs.Pending
		s.Held += cs.Held
		s.Waiting += cs.Waiting
		s.HeldMessages += cs.HeldMessages
		if !cs.HeldSince.IsZero() && (s.HeldSince.IsZero() || cs.HeldSince.Before(s.HeldSince)) {
			s.HeldSince = cs.HeldSince
		}
	}
	return s
}

// Recent is the newest delivered batches, newest first.
func (b *Bridge) Recent(n int) []Delivery { return recentDeliveries(b.Inbox, n) }

// DropHeld deletes every batch waiting in the queue (held, or behind a held
// one) from this computer: its folder, text and files. The messages stay in
// the Telegram chat. A one-line tombstone ("dropped 3 messages") takes their
// place in the recent deliveries. It returns how many batches and messages
// went.
func (b *Bridge) DropHeld() (int, int, error) {
	b.work.Lock()
	defer b.work.Unlock()
	b.mu.Lock()
	ids := b.chatIDs()
	b.mu.Unlock()
	batches, msgs := 0, 0
	for _, id := range ids {
		n, m, err := b.dropChat(id)
		batches, msgs = batches+n, msgs+m
		if err != nil {
			return batches, msgs, err
		}
	}
	if batches > 0 {
		b.logf("dropped %s (%s), deleted from this computer", plural(batches, "batch"), plural(msgs, "message"))
	}
	return batches, msgs, nil
}

// DropChat drops one chat's waiting batches (held, or behind a held one)
// from this computer, like DropHeld for one chat. It returns how many
// messages went.
func (b *Bridge) DropChat(chat int64) (int, error) {
	b.work.Lock()
	defer b.work.Unlock()
	n, msgs, err := b.dropChat(chat)
	if n > 0 {
		b.logf("chat %d: dropped %s (%s), deleted from this computer", chat, plural(n, "batch"), plural(msgs, "message"))
	}
	return msgs, err
}

// dropChat drops one chat's waiting batches (b.work held) and leaves a
// tombstone in its inbox.
func (b *Bridge) dropChat(chat int64) (int, int, error) {
	b.mu.Lock()
	q := b.q(chat)
	bts := q.queue
	q.queue = nil
	b.mu.Unlock()
	batches, msgs := 0, 0
	var firstErr error
	for i, bt := range bts {
		if err := b.removeBatch(bt); err != nil {
			firstErr = err
			b.mu.Lock()
			q.queue = append(bts[i:], q.queue...) // keep what couldn't be deleted
			b.mu.Unlock()
			break
		}
		batches++
		msgs += len(bt.Messages)
	}
	if batches > 0 {
		now := b.now()
		tomb := &Batch{ID: now.Format("20060102-150405") + "-dropped", State: stateDropped, Opened: now, Delivered: now, Chat: chat,
			Dropped: msgs, dir: filepath.Join(b.chatInbox(chat), now.Format("2006-01-02"), now.Format("150405")+"-dropped")}
		if err := tomb.save(); err != nil {
			b.logf("dropped: writing the note: %v", err)
		}
	}
	return batches, msgs, firstErr
}

// removeBatch deletes one batch's folder; only ever a folder inside this
// bridge's inbox.
func (b *Bridge) removeBatch(bt *Batch) error {
	inbox, dir := filepath.Clean(b.Inbox), filepath.Clean(bt.dir)
	if inbox == "." || inbox == "" || !strings.HasPrefix(dir, inbox+string(filepath.Separator)) {
		return fmt.Errorf("batch %s is not in the inbox", bt.ID)
	}
	return os.RemoveAll(dir)
}

// Config is the bridge's current config.
func (b *Bridge) Config() Config {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg.clone()
}

// Update changes the config and saves it.
func (b *Bridge) Update(f func(*Config)) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	f(&b.cfg)
	b.cfg.ensureDM(b.now())
	return b.saveLocked()
}

func (b *Bridge) saveLocked() error {
	if b.Save == nil { // a test bridge
		return nil
	}
	return b.Save(b.cfg.clone())
}

// Link points the private chat (before pairing: the bridge) at an agent and
// delivers what was held, in order. It returns how many batches went.
func (b *Bridge) Link(agent string) (int, error) {
	if err := b.Load(); err != nil {
		return 0, err
	}
	if err := b.Update(func(c *Config) { _, t := c.DMAgent(); c.setDM(agent, t) }); err != nil {
		return 0, err
	}
	return b.process(), nil
}

// Run polls Telegram until ctx ends, or the token is refused.
func (b *Bridge) Run(ctx context.Context) error {
	b.mu.Lock()
	b.ctx = ctx
	b.mu.Unlock()
	if err := b.Load(); err != nil {
		return err
	}
	b.spawn(func() { b.tellLost(ctx) })
	b.spawn(func() { b.process() }) // what waited when the service stopped
	backoff := time.Second
	for ctx.Err() == nil {
		b.mu.Lock()
		offset := b.cfg.Offset
		b.mu.Unlock()
		ups, err := b.API.GetUpdates(ctx, offset, pollTimeout)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			b.setErrRetry(err.Error(), backoff)
			if errors.Is(err, ErrUnauthorized) {
				b.logf("%v", err)
				return err
			}
			b.logf("%v (again in %s)", err, backoff)
			select {
			case <-ctx.Done():
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, time.Minute)
			continue
		}
		backoff = time.Second
		b.setErr("")
		// The offset moves past an update only once it is on disk: after a
		// crash it is read again (a message already in the open batch is
		// skipped).
		moved, stuck := false, false
		for _, u := range ups {
			var err error
			switch {
			case u.Message != nil:
				err = b.handle(ctx, u.Message)
			case u.MyChatMember != nil:
				err = b.member(ctx, u.MyChatMember)
			}
			if err != nil {
				b.setErr("saving a message: " + err.Error())
				b.logf("saving a message: %v (it will be read again)", err)
				stuck = true
				break
			}
			b.mu.Lock()
			b.cfg.Offset, moved = u.ID+1, true
			b.mu.Unlock()
		}
		if moved {
			b.mu.Lock()
			err := b.saveLocked()
			b.mu.Unlock()
			if err != nil {
				b.logf("saving the offset: %v", err)
			}
		}
		if stuck {
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
			}
		}
	}
	b.mu.Lock()
	for _, q := range b.chats {
		if q.timer != nil {
			q.timer.Stop()
		}
		if q.retry != nil {
			q.retry.Stop()
		}
	}
	b.mu.Unlock()
	return nil
}

func (b *Bridge) setErr(s string) { b.setErrRetry(s, 0) }

// setErrRetry keeps an error, when it started and, with wait, when the
// next try is; "" clears all three.
func (b *Bridge) setErrRetry(s string, wait time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	switch {
	case s == "":
		b.errSince, b.retryAt = time.Time{}, time.Time{}
	case b.lastErr == "" || b.errSince.IsZero():
		b.errSince = now
	}
	b.retryAt = time.Time{}
	if s != "" && wait > 0 {
		b.retryAt = now.Add(wait)
	}
	b.lastErr = s
}

// pairDigits is a pairing code as typed, without the dashes and spaces
// the app shows it with ("8DHV-9PBT").
func pairDigits(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

// handle takes one message: pairing, a command, or part of its chat's open
// batch (saved before it returns). Anyone but the paired account is ignored
// without an answer, in every chat.
func (b *Bridge) handle(ctx context.Context, m *Message) error {
	if m.Chat.Type == "group" || m.Chat.Type == "supergroup" {
		// A group that became a supergroup is followed whoever upgraded it.
		if m.MigrateToChatID != 0 {
			return b.migrate(m.Chat.ID, m.MigrateToChatID)
		}
		if m.MigrateFromChatID != 0 {
			return b.migrate(m.MigrateFromChatID, m.Chat.ID)
		}
	}
	if m.From == nil || m.From.IsBot {
		return nil
	}
	cmd, arg := command(m)
	switch m.Chat.Type {
	case "group", "supergroup", "private":
	default:
		return nil
	}
	if shut, err := b.shut(m, cmd); shut {
		b.stranger(m.Chat.ID)
		return err
	}
	if m.Chat.Type != "private" {
		return b.group(ctx, m, cmd, arg)
	}
	cfg := b.Config()
	if cfg.UserID == 0 || m.From.ID != cfg.UserID {
		if cfg.UserID == 0 && cfg.pendingDM(m.From.ID) != nil { // waiting: nothing kept
			b.awaiting(ctx, m.Chat.ID, txtAwaitingApproval)
			return nil
		}
		if cmd == "/start" && cfg.UserID == 0 && cfg.PairCode != "" && b.now().Before(cfg.PairUntil) &&
			strings.EqualFold(pairDigits(arg), pairDigits(cfg.PairCode)) {
			return b.askApproval(ctx, m)
		}
		b.stranger(m.Chat.ID)
		if cmd == "/start" || cmd == "/link" { // a wrong, expired or missing code
			return b.failed(m)
		}
		return nil
	}
	switch cmd {
	case "/start", "/help":
		b.reply(ctx, m.Chat.ID, txtHelp(b.nameOf(cfg.DMAgent())))
		return nil
	case "/status":
		b.reply(ctx, m.Chat.ID, b.statusText(m.Chat.ID))
		return nil
	}
	return b.add(m)
}

// askApproval: a right pairing code never lets anyone in by itself. The
// code is used up, and the private chat waits, with who sent it, until it
// is approved on this computer.
func (b *Bridge) askApproval(ctx context.Context, m *Message) error {
	now := b.now()
	if err := b.Update(func(c *Config) {
		c.PairCode, c.PairUntil = "", time.Time{}
		l := c.chat(m.From.ID)
		if l == nil {
			c.Chats = append(c.Chats, ChatLink{ChatID: m.From.ID})
			l = &c.Chats[len(c.Chats)-1]
		}
		name := clip(clean(m.From.Name()), 64)
		*l = ChatLink{ChatID: m.From.ID, Kind: KindDM, Title: name, LinkedAt: now, ReadState: ReadAll,
			Approval: Pending, RequestedAt: now, FromID: m.From.ID, FromName: name}
	}); err != nil {
		return err
	}
	b.logf("the right pairing code came in: the private chat waits for approval")
	b.changed()
	b.mu.Lock()
	noteSaid(&b.saidAwait, m.Chat.ID, now)
	b.mu.Unlock()
	b.reply(ctx, m.Chat.ID, txtApprovalAsked)
	return nil
}

// awaiting tells a chat that waits for approval that nothing is kept, at
// most once every awaitEvery.
func (b *Bridge) awaiting(ctx context.Context, chat int64, text string) {
	b.sayEvery(ctx, &b.saidAwait, chat, chat, text)
}

// sayEvery sends text to chat at most once every awaitEvery for key, as
// kept in *said.
func (b *Bridge) sayEvery(ctx context.Context, said *map[int64]time.Time, key, chat int64, text string) {
	b.mu.Lock()
	last := (*said)[key]
	now := b.now()
	say := last.IsZero() || now.Sub(last) >= awaitEvery
	if say {
		noteSaid(said, key, now)
	}
	b.mu.Unlock()
	if say {
		b.reply(ctx, chat, text)
	}
}

// noteSaid notes when key was last told (b.mu held).
func noteSaid(said *map[int64]time.Time, key int64, at time.Time) {
	if *said == nil {
		*said = map[int64]time.Time{}
	}
	(*said)[key] = at
}

// Approve lets a waiting chat in: a private chat pairs its account, a
// group starts going to its agent. The chat is told.
func (b *Bridge) Approve(ctx context.Context, chat int64) error {
	var kind string
	if err := b.Update(func(c *Config) { kind = c.approveChat(chat, b.now()) }); err != nil {
		return err
	}
	if kind == "" {
		return nil
	}
	b.mu.Lock()
	delete(b.saidAwait, chat)
	b.mu.Unlock()
	cfg := b.Config()
	l := cfg.chat(chat)
	b.logf("chat %d: approved", chat)
	msg := txtApproved(b.nameOf(l.Agent, l.AgentTitle))
	if kind != KindDM && l.ReadState != ReadAll {
		msg = txtApprovedNotAdmin
	}
	b.reply(ctx, chat, msg)
	return nil
}

// Deny removes a waiting chat and tells it once. A private chat's account
// stays unpaired: it needs a new code.
func (b *Bridge) Deny(ctx context.Context, chat int64) error {
	found := false
	if err := b.Update(func(c *Config) { found = c.denyChat(chat, b.now()) }); err != nil {
		return err
	}
	if !found {
		return nil
	}
	b.mu.Lock()
	delete(b.saidAwait, chat)
	b.mu.Unlock()
	b.logf("chat %d: denied", chat)
	b.reply(ctx, chat, txtDenied)
	return nil
}

// nameOf is how an agent shows in the chat: its title, else the title it
// had when linked, else "your agent"; never its id. "" for no agent.
func (b *Bridge) nameOf(agent, title string) string {
	if agent == "" {
		return ""
	}
	if info, ok := b.Agent(agent); ok && info.Title != "" {
		title = info.Title
	}
	if title = clip(clean(title), 64); title != "" {
		return title
	}
	return someAgent
}

// statusText is /status in one chat: its agent, and its own batches.
func (b *Bridge) statusText(chat int64) string {
	st := b.Status()
	var cs ChatStatus
	for _, c := range st.ChatStatus {
		if c.ChatID == chat {
			cs = c
		}
	}
	s := txtNotLinkedState
	if cs.Agent != "" {
		info, ok := b.Agent(cs.Agent)
		s = txtStatus(b.nameOf(cs.Agent, cs.AgentTitle), info, ok)
	}
	if st.UserName != "" && cs.Kind == KindDM {
		s += " " + txtPairedWith(clean(st.UserName))
	}
	if cs.ReadState == ReadCommands {
		s += " " + notAdmin
	}
	switch {
	case cs.Held > 0:
		s += " " + txtHeldCount(cs.HeldMessages)
	case cs.Waiting > 0:
		s += " " + txtWaiting
	}
	if cs.Pending > 0 {
		s += " " + txtArriving(cs.Pending)
	}
	return s
}

// command returns a message's /command and its argument; "" for a forward
// or a plain message.
func command(m *Message) (string, string) {
	if m.Origin != nil || m.ForwardDate != 0 || !strings.HasPrefix(m.Text, "/") {
		return "", ""
	}
	cmd, arg, _ := strings.Cut(strings.TrimSpace(m.Text), " ")
	cmd, _, _ = strings.Cut(cmd, "@") // /status@somebot
	return strings.ToLower(cmd), strings.TrimSpace(arg)
}

func (b *Bridge) reply(ctx context.Context, chat int64, text string) int64 {
	id, err := b.API.SendMessage(ctx, chat, text)
	if err != nil {
		b.logf("answering: %v", err)
	}
	return id
}

// say is the one answer about a batch: the first is sent, later ones edit
// it, so the chat gets one line per batch. A failed edit sends it anew.
func (b *Bridge) say(ctx context.Context, bt *Batch, text string) {
	if bt.Reply != 0 {
		err := b.API.EditMessageText(ctx, bt.Chat, bt.Reply, text)
		if err == nil {
			return
		}
		b.logf("batch %s: editing the answer: %v", bt.ID, err)
	}
	if id := b.reply(ctx, bt.Chat, text); id != 0 {
		bt.Reply = id
	}
}

// sayAfterStop is how long the chat can still be answered after the bridge
// stops: a delivery the stop waits for still says it went.
const sayAfterStop = 5 * time.Second

// outlasting is ctx, except that its end comes sayAfterStop later.
func outlasting(ctx context.Context) (context.Context, context.CancelFunc) {
	out, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() { time.AfterFunc(sayAfterStop, cancel) })
	return out, func() { stop(); cancel() }
}

// add puts m in the open batch, saves it, and (re)sets its timer: the batch
// closes once no message came for the debounce time, at most maxWait after
// its first, or at once when it holds maxBatch messages.
func (b *Bridge) add(m *Message) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	chat := m.Chat.ID
	if !b.cfg.chat(chat).IsApproved() { // the gate: nothing from a chat that isn't approved is kept
		return nil
	}
	q := b.q(chat)
	if q.open == nil {
		q.open = newBatch(b.chatInbox(chat), now, m)
	}
	if q.open.has(m.ID) { // read again after a crash
		return nil
	}
	q.open.Messages = append(q.open.Messages, *m)
	if err := q.open.save(); err != nil {
		q.open.Messages = q.open.Messages[:len(q.open.Messages)-1]
		return err
	}
	wait := b.debounce()
	if left := maxWait - now.Sub(q.open.Opened); left < wait {
		wait = max(left, 0)
	}
	if len(q.open.Messages) >= maxBatch {
		wait = 0
	}
	if q.timer != nil {
		q.timer.Stop()
	}
	q.timer = b.after(wait, func() { b.closeOpen(chat) })
	return nil
}

// closeOpen closes a chat's open batch: its files are downloaded, it joins
// that chat's queue, and the queues are worked.
func (b *Bridge) closeOpen(chat int64) {
	b.work.Lock()
	b.mu.Lock()
	q := b.q(chat)
	bt := q.open
	q.open = nil
	b.mu.Unlock()
	if bt != nil && len(bt.Messages) > 0 {
		b.download(bt)
		bt.State = stateReady
		if err := bt.save(); err != nil {
			b.logf("saving batch %s: %v", bt.ID, err)
		}
		b.mu.Lock()
		q.queue = append(q.queue, bt)
		b.mu.Unlock()
	}
	b.work.Unlock()
	b.process()
}

// CloseNow closes every chat's open batch at once.
func (b *Bridge) CloseNow() {
	b.mu.Lock()
	ids := b.chatIDs()
	for _, id := range ids {
		if t := b.chats[id].timer; t != nil {
			t.Stop()
		}
	}
	b.mu.Unlock()
	for _, id := range ids {
		b.closeOpen(id)
	}
}

// download fetches every file of the batch into its folder. A file over the
// Bot API's limit isn't tried; one that still fails after the retries is
// listed as failed. Nothing is left out.
func (b *Bridge) download(bt *Batch) {
	ctx := b.context()
	taken := names{"batch.json": true, "batch.json.tmp": true, "messages.md": true}
	bt.Files = nil
	for i := range bt.Messages {
		for _, a := range assets(&bt.Messages[i]) {
			f := FileResult{Msg: i, Kind: a.kind, Size: a.size, Name: a.name}
			if a.size > MaxDownload {
				f.Status = "too big"
				bt.Files = append(bt.Files, f)
				continue
			}
			name := taken.take(fmt.Sprintf("%02d-%s", i+1, a.name))
			dst := filepath.Join(bt.dir, name)
			got, err := b.API.Download(ctx, a.id, dst)
			switch {
			case errors.Is(err, ErrTooBig):
				f.Status = "too big"
			case err != nil:
				f.Status, f.Error = "failed", err.Error()
				b.logf("batch %s: a %s couldn't be downloaded: %v", bt.ID, a.kind, err)
			default:
				if filepath.Ext(name) == "" { // a photo or thumbnail: the extension Telegram gave it
					if ext := safeName("x"+path.Ext(got), "x"); len(ext) > 1 {
						with := taken.take(name + ext[1:])
						if os.Rename(dst, filepath.Join(bt.dir, with)) == nil {
							name = with
						}
					}
				}
				f.Name, f.Status, f.Path = name, "ok", filepath.Join(bt.dir, name)
			}
			bt.Files = append(bt.Files, f)
		}
	}
}

// process delivers every chat's queue, each in order. It returns how many
// batches went. Once the bridge has stopped it does nothing, and Stop waits
// for a call already under way, on any goroutine.
func (b *Bridge) process() int {
	if !b.begin() { // stopped; also counts a call on the caller's goroutine, so Stop waits for it
		return 0
	}
	defer b.jobs.Done()
	b.work.Lock()
	defer b.work.Unlock()
	b.mu.Lock()
	ids := b.chatIDs()
	b.mu.Unlock()
	sent := 0
	for _, id := range ids {
		sent += b.processChat(id)
	}
	return sent
}

// processChat delivers one chat's queue in order (b.work held). It stops at
// a batch it can't deliver, so a newer batch never overtakes an older one:
// with no agent, an ended one, or the bot removed from the chat, the batch
// is held until that changes; any other failure is tried again later.
func (b *Bridge) processChat(chat int64) int {
	ctx, done := outlasting(b.context()) // for the answers: a stop doesn't cut off the last one
	defer done()
	sent := 0
	for {
		b.mu.Lock()
		q := b.q(chat)
		if len(q.queue) == 0 || b.stopped { // stopped: the rest stays ready on disk
			b.mu.Unlock()
			return sent
		}
		bt, cfg := q.queue[0], b.cfg.clone()
		b.mu.Unlock()

		link := cfg.chat(chat)
		agent := ""
		if link != nil {
			agent = link.Agent
		}
		wasHeld := bt.State == stateHeld
		var info AgentInfo
		ok := false
		if agent != "" && link != nil && !link.Left {
			info, ok = b.Agent(agent)
		}
		w := batchWhat(bt)
		name := b.nameOf(agent, "")
		if link != nil {
			name = b.nameOf(agent, link.AgentTitle)
		}
		if bt.State == stateSending { // the service stopped while sending it
			if bt.Agent != agent {
				name = b.nameOf(bt.Agent, "")
			}
			if !b.unsure(ctx, q, bt, name, w) {
				return sent // tried again in a minute, or on the next start
			}
			continue
		}
		if !ok || info.Ended {
			why, msg := heldWhy(link, agent, name, ok, w)
			if !wasHeld || bt.Agent != agent || bt.Error != why { // once per batch and reason
				b.mu.Lock() // the status reads a queued batch's state under b.mu
				bt.State, bt.Agent, bt.Error = stateHeld, agent, why
				b.mu.Unlock()
				b.logf("batch %s held: %s", bt.ID, why)
				if msg != "" {
					b.say(ctx, bt, msg)
				}
				if err := bt.save(); err != nil {
					b.logf("batch %s: %v", bt.ID, err)
				}
			}
			return sent
		}
		p := b.build(bt, cfg, link)
		// On disk as sending before the deck gets it: if the service stops
		// before it is marked delivered, it isn't sent a second time.
		var res Result
		was := bt.Agent
		b.mu.Lock()
		bt.State, bt.Agent = stateSending, agent
		b.mu.Unlock()
		err := bt.save()
		if err == nil {
			res, err = b.Deliver(agent, p.text)
		} else {
			err = fmt.Errorf("saving it before sending: %w", err)
		}
		if err != nil {
			first := bt.Error == "" || wasHeld
			b.mu.Lock()
			bt.State, bt.Agent, bt.Error = stateReady, was, err.Error()
			b.mu.Unlock()
			b.logf("batch %s for %s: %v (again in %s)", bt.ID, agent, err, retryDeliver)
			if first {
				b.say(ctx, bt, txtFailed(name, w, err))
			}
			if err := bt.save(); err != nil {
				b.logf("batch %s: %v", bt.ID, err)
			}
			b.mu.Lock()
			if q.retry != nil {
				q.retry.Stop()
			}
			q.retry = b.after(retryDeliver, func() { b.process() })
			b.mu.Unlock()
			return sent
		}
		text := txtGot(name, w)
		late := wasHeld || bt.Error != ""
		if late {
			text = txtDelivered(name, w)
		}
		if res.Queued {
			text = txtQueued(name, w, res.Position)
		}
		// Saved as delivered before the chat is told: a stop in between
		// leaves it delivered with no answer, never "got" and then "may not
		// have arrived".
		now := b.now()
		b.mu.Lock()
		bt.State, bt.Agent, bt.Error, bt.Delivered = stateDelivered, agent, "", now
		bt.Queued, bt.Position, bt.WasHeld = res.Queued, res.Position, wasHeld
		b.mu.Unlock()
		if err := bt.save(); err != nil {
			b.logf("batch %s: %v", bt.ID, err)
		}
		b.say(ctx, bt, text+txtProblems(bt))
		b.mu.Lock()
		q.queue = q.queue[1:]
		b.mu.Unlock()
		sent++
		how := "sent"
		if res.Queued {
			how = "queued, " + ordinal(res.Position) + " in line"
		}
		if wasHeld {
			how += ", held until now"
		}
		b.logf("batch %s: %s to %s, %s", bt.ID, plural(len(bt.Messages), "message"), agent, how)
		queueID := ""
		if res.Queued {
			queueID = res.ID
		}
		b.follow(bt.Chat, bt.Reply, agent, queueID, name, w, res.Position, late, txtProblems(bt))
	}
}

// unsure settles a batch found half sent: the service stopped after it
// was saved as sending, maybe after the deck took it. It isn't sent again.
// The chat is told it may not have arrived, in a new message so Telegram
// notifies, and only then is it settled: when the chat can't be told, it
// stays sending and the notice is tried again in a minute (b.work held).
func (b *Bridge) unsure(ctx context.Context, q *chatQ, bt *Batch, name string, w what) bool {
	id, err := b.API.SendMessage(ctx, bt.Chat, txtUnsure(name, w))
	if err != nil {
		b.logf("batch %s: telling the chat it may not have arrived: %v (again in %s)", bt.ID, err, retryDeliver)
		b.mu.Lock()
		bt.Error = "couldn't tell the chat it may not have arrived: " + err.Error() // the status counts it as failed
		if q.retry != nil {
			q.retry.Stop()
		}
		q.retry = b.after(retryDeliver, func() { b.process() })
		b.mu.Unlock()
		return false
	}
	b.logf("batch %s: the service stopped while sending it to %s; not sent again", bt.ID, bt.Agent)
	bt.Reply = id
	now := b.now()
	b.mu.Lock()
	bt.State, bt.Unsure, bt.Error, bt.Delivered = stateDelivered, true, "the service stopped while sending it", now
	b.mu.Unlock()
	if err := bt.save(); err != nil {
		b.logf("batch %s: %v", bt.ID, err)
	}
	b.mu.Lock()
	q.queue = q.queue[1:]
	b.mu.Unlock()
	return true
}

// follow keeps a delivered batch's answer current, in the background: a
// queued batch's place in line, then "got" once its turn starts (it left
// the queue). While the agent then works, the chat shows typing…. Only
// while the bridge runs.
func (b *Bridge) follow(chat, msg int64, agent, queueID, name string, w what, pos int, late bool, tail string) {
	b.mu.Lock()
	ctx := b.ctx
	b.mu.Unlock()
	if ctx == nil || (queueID != "" && b.InQueue == nil) {
		return
	}
	edit := func(text string) {
		if msg == 0 {
			return
		}
		if err := b.API.EditMessageText(ctx, chat, msg, text+tail); err != nil {
			b.logf("chat %d: editing the answer: %v", chat, err)
		}
	}
	b.spawn(func() {
		t := time.NewTicker(followEvery)
		defer t.Stop()
		tick := func() bool {
			select {
			case <-ctx.Done():
				return false
			case <-b.quit:
				return false
			case <-t.C:
				return true
			}
		}
		for until := b.now().Add(followQueued); queueID != ""; {
			p, in := b.InQueue(agent, queueID)
			switch {
			case !in:
				queueID = ""
				if late {
					edit(txtDelivered(name, w))
				} else {
					edit(txtGot(name, w))
				}
				continue
			case p != pos:
				pos = p
				edit(txtQueued(name, w, pos))
			}
			if !tick() || b.now().After(until) {
				return
			}
		}
		start, working := b.now(), false
		for b.now().Before(start.Add(followTyping)) {
			info, ok := b.Agent(agent)
			if !ok || info.Ended {
				return
			}
			if info.Status == "running" {
				working = true
				if err := b.API.Typing(ctx, chat); err != nil {
					b.logf("chat %d: typing: %v", chat, err)
				}
			} else if working || b.now().After(start.Add(followGrace)) {
				return
			}
			if !tick() {
				return
			}
		}
	})
}

// heldWhy says why a chat's batch can't go: the reason kept on the batch,
// and the answer for the chat ("" when the bot can't answer there).
func heldWhy(link *ChatLink, agent, name string, found bool, w what) (string, string) {
	switch {
	case link == nil:
		return "this chat isn't linked", txtHeldNotLinked(w)
	case link.Left:
		return "the bot was removed from " + chatName(link), ""
	case agent == "":
		return "no linked agent", txtHeldNoAgent(w)
	case !found:
		return agent + " is gone", txtHeldGone(name, w)
	}
	return agent + " ended", txtHeldEnded(name, w)
}

// built is a batch as a prompt.
type built struct {
	text  string
	short string // "3 messages, 2 images, 1 file"
	list  []string
}

func (b *Bridge) summary(bt *Batch) built { return summarize(bt) }

func summarize(bt *Batch) built {
	var images, files int
	var problems []string
	for _, f := range bt.Files {
		switch {
		case f.Status == "too big":
			problems = append(problems, "too big for the Bot API ("+megabytes(f.Size)+"): "+f.Name+", open it in Telegram")
		case f.Status == "failed":
			problems = append(problems, "failed to download: "+f.Name+", open it in Telegram")
		case f.Kind == "image":
			images++
		default:
			files++
		}
	}
	s := plural(len(bt.Messages), "message")
	if images > 0 {
		s += ", " + plural(images, "image")
	}
	if files > 0 {
		s += ", " + plural(files, "file")
	}
	return built{short: s, list: problems}
}

// build writes the batch's prompt: a first line, then each message in order
// with its text or caption and its files by absolute path. The whole text
// is also saved as messages.md in the batch folder; a prompt over the
// deck's limit keeps the start and points to it.
func (b *Bridge) build(bt *Batch, cfg Config, link *ChatLink) built {
	out := b.summary(bt)
	count := plural(len(bt.Messages), "message")
	first := "[Telegram] " + count
	if cfg.UserName != "" {
		first += " from " + clean(cfg.UserName)
	}
	if link != nil && link.Kind != KindDM {
		first += " in the group " + chatName(link)
	}
	first += strings.TrimPrefix(out.short, count)

	var parts []string
	for i := range bt.Messages {
		m := &bt.Messages[i]
		head := stamp(m.Date)
		if from, when, ok := forwarded(m); ok {
			head = "forwarded from " + from
			if when != 0 {
				head += ", " + stamp(when)
			}
		}
		lines := []string{fmt.Sprintf("%d. %s:", i+1, head)}
		if t := clean(m.Text + m.Caption); t != "" {
			lines = append(lines, t)
		}
		for _, f := range bt.Files {
			if f.Msg != i {
				continue
			}
			switch f.Status {
			case "ok":
				lines = append(lines, "   "+f.Kind+": "+f.Path)
			case "too big":
				lines = append(lines, "   "+f.Kind+" too big for the Bot API ("+megabytes(f.Size)+"): "+f.Name+", open it in Telegram")
			default:
				lines = append(lines, "   "+f.Kind+" failed to download ("+f.Error+"): "+f.Name+", open it in Telegram")
			}
		}
		parts = append(parts, strings.Join(lines, "\n"))
	}
	body := strings.Join(parts, "\n\n")
	text := first + "\n\n" + body
	full := filepath.Join(bt.dir, "messages.md")
	if err := os.WriteFile(full, []byte(text+"\n"), 0o600); err != nil {
		b.logf("batch %s: %v", bt.ID, err)
	}
	limit := b.Limit
	if limit <= 0 {
		limit = 4000
	}
	if len(text) > limit {
		note := "\n\nThe messages are long: this is the start. All of them, with every file, are in " + full + "\n\n"
		text = first + note + clip(body, limit-len(first)-len(note))
	}
	out.text = text
	return out
}

// forwarded says who wrote a forwarded message and when.
func forwarded(m *Message) (string, int64, bool) {
	if o := m.Origin; o != nil {
		var from string
		switch {
		case o.SenderUser != nil:
			from = o.SenderUser.Name()
		case o.SenderUserName != "":
			from = o.SenderUserName
		case o.Chat != nil:
			from = o.Chat.Title
		case o.SenderChat != nil:
			from = o.SenderChat.Title
		}
		if o.AuthorSignature != "" {
			from = strings.TrimSpace(from + " (" + o.AuthorSignature + ")")
		}
		if from == "" {
			from = "someone"
		}
		return clean(from), o.Date, true
	}
	if m.ForwardDate != 0 {
		from := m.ForwardSenderName
		if m.ForwardFrom != nil {
			from = m.ForwardFrom.Name()
		} else if m.ForwardFromChat != nil {
			from = m.ForwardFromChat.Title
		}
		if from == "" {
			from = "someone"
		}
		return clean(from), m.ForwardDate, true
	}
	return "", 0, false
}

func stamp(unix int64) string {
	if unix == 0 {
		return "undated"
	}
	return time.Unix(unix, 0).Local().Format("2 Jan 2006 15:04")
}

// clean makes text safe to type into a terminal: newlines and tabs stay,
// other control characters become spaces.
func clean(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

// clip cuts s to at most n bytes on a rune boundary, with "…".
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n < 4 {
		return ""
	}
	s = s[:n-3]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return strings.TrimRight(s, " \n") + "…"
}

// NewPairCode is a one-time code for /start: 8 letters and digits that are
// hard to mix up.
func NewPairCode() string {
	const abc = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = abc[int(b[i])%len(abc)]
	}
	return string(b)
}
