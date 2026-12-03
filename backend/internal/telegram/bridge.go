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
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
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
}

// Result is how the deck took a prompt.
type Result struct {
	Queued   bool // false: typed in now
	Position int  // queued: its place in the agent's queue (1 = next)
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
)

const (
	maxBatch = 30 // a batch closes at once with this many messages
	PairTTL  = 10 * time.Minute
)

// Bridge is one bot bound to one Telegram account. Each of its chats (the
// private chat, groups) goes to its own agent. Set its fields, then Run it.
type Bridge struct {
	API     *API
	Inbox   string // <data>/telegram/<id>/inbox
	Deliver func(agent, text string) (Result, error)
	Agent   func(id string) (AgentInfo, bool)
	Save    func(Config) error // persists the config (offset, pairing, link)
	Limit   int                // the longest prompt the deck takes, in bytes
	Logf    func(format string, args ...any)
	Now     func() time.Time

	mu       sync.Mutex
	cfg      Config
	chats    map[int64]*chatQ // each chat's open and waiting batches
	botID    int64
	ctx      context.Context
	lastErr  string
	errSince time.Time // when the current error started
	retryAt  time.Time // the next try after it
	ignored  int
	loaded   bool

	ignoredDay   string // the day ignoredToday counts
	ignoredToday int

	work sync.Mutex // closing and delivering batches, one at a time
}

// NewBridge is a bridge for cfg; set its fields, then Load or Run it. A
// paired cfg always has its private chat.
func NewBridge(cfg Config) *Bridge {
	cfg = cfg.clone()
	cfg.ensureDM(time.Now())
	return &Bridge{cfg: cfg}
}

func (b *Bridge) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

func (b *Bridge) logf(format string, args ...any) {
	format = "telegram " + b.cfg.ID + ": " + format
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
	all, err := loadBatches(b.Inbox)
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
			q.timer = time.AfterFunc(b.debounce(), func() { b.closeOpen(id) })
		}
	}
	return nil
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
	go b.process() // what waited when the service stopped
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
	case "group", "supergroup":
		return b.group(ctx, m, cmd, arg)
	case "private":
	default:
		return nil
	}
	cfg := b.Config()
	if cfg.UserID == 0 || m.From.ID != cfg.UserID {
		if cmd == "/start" && cfg.UserID == 0 && cfg.PairCode != "" && b.now().Before(cfg.PairUntil) &&
			strings.EqualFold(pairDigits(arg), pairDigits(cfg.PairCode)) {
			if err := b.Update(func(c *Config) {
				c.UserID, c.UserName, c.PairCode, c.PairUntil = m.From.ID, m.From.Name(), "", time.Time{}
			}); err != nil {
				return err
			}
			agent, _ := b.Config().DMAgent()
			b.logf("paired with a Telegram account")
			b.reply(ctx, m.Chat.ID, "Paired. Send or forward messages here: they go to "+agentText(agent)+".")
			return nil
		}
		b.stranger(m.Chat.ID)
		return nil
	}
	agent, _ := cfg.DMAgent()
	switch cmd {
	case "/start", "/help":
		b.reply(ctx, m.Chat.ID, "Send or forward messages, photos and files: after a few quiet seconds they go to "+
			agentText(agent)+" as one prompt. /status shows where things stand. To use me in a group, add me there and send /link.")
		return nil
	case "/status":
		b.reply(ctx, m.Chat.ID, b.statusText(m.Chat.ID))
		return nil
	}
	return b.add(m)
}

func agentText(agent string) string {
	if agent == "" {
		return "no agent yet (link one: agentctl telegram link <agent id>)"
	}
	return agent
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
	var s string
	if cs.Agent == "" {
		s = "Not linked to an agent: agentctl telegram link <agent id>."
		if cs.Kind != KindDM {
			s = fmt.Sprintf("Not linked to an agent: agentctl telegram link <agent id> --chat %d.", chat)
		}
	} else if info, ok := b.Agent(cs.Agent); !ok || info.Ended {
		s = "Linked to " + cs.Agent + ", which has ended: re-link to deliver (agentctl telegram link <agent id>)."
	} else {
		s = fmt.Sprintf("Linked to %s (%s): %s", cs.Agent, info.Title, info.Status)
		if info.Queued > 0 {
			s += fmt.Sprintf(", %d queued", info.Queued)
		}
		s += "."
	}
	if st.UserName != "" && cs.Kind == KindDM {
		s += " Paired with " + clean(st.UserName) + "."
	}
	if cs.ReadState == ReadCommands {
		s += " " + notAdmin
	}
	if cs.Held > 0 {
		s += " " + plural(cs.Held, "batch") + " held."
	}
	if cs.Waiting > 0 {
		s += " " + plural(cs.Waiting, "batch") + " waiting to go."
	}
	if cs.Pending > 0 {
		s += " " + plural(cs.Pending, "message") + " arriving."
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

func (b *Bridge) reply(ctx context.Context, chat int64, text string) {
	if err := b.API.SendMessage(ctx, chat, text); err != nil {
		b.logf("answering: %v", err)
	}
}

// add puts m in the open batch, saves it, and (re)sets its timer: the batch
// closes once no message came for the debounce time, at most maxWait after
// its first, or at once when it holds maxBatch messages.
func (b *Bridge) add(m *Message) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	chat := m.Chat.ID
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
	q.timer = time.AfterFunc(wait, func() { b.closeOpen(chat) })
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
// batches went.
func (b *Bridge) process() int {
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
	ctx := b.context()
	sent := 0
	for {
		b.mu.Lock()
		q := b.q(chat)
		if len(q.queue) == 0 {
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
		if !ok || info.Ended {
			why, msg := b.heldWhy(link, agent)
			if !wasHeld || bt.Agent != agent || bt.Error != why { // once per batch and reason
				bt.State, bt.Agent, bt.Error = stateHeld, agent, why
				if err := bt.save(); err != nil {
					b.logf("batch %s: %v", bt.ID, err)
				}
				b.logf("batch %s held: %s", bt.ID, why)
				if msg != "" {
					b.reply(ctx, bt.Chat, msg+" "+b.summary(bt).short)
				}
			}
			return sent
		}
		p := b.build(bt, cfg, link)
		res, err := b.Deliver(agent, p.text)
		if err != nil {
			first := bt.Error == "" || wasHeld
			bt.State, bt.Error = stateReady, err.Error()
			_ = bt.save()
			b.logf("batch %s for %s: %v (again in %s)", bt.ID, agent, err, retryDeliver)
			if first {
				b.reply(ctx, bt.Chat, "Not delivered to "+agent+" yet ("+err.Error()+"), trying again: "+p.short)
			}
			b.mu.Lock()
			if q.retry != nil {
				q.retry.Stop()
			}
			q.retry = time.AfterFunc(retryDeliver, func() { b.process() })
			b.mu.Unlock()
			return sent
		}
		bt.State, bt.Agent, bt.Error, bt.Delivered = stateDelivered, agent, "", b.now()
		bt.Queued, bt.Position, bt.WasHeld = res.Queued, res.Position, wasHeld
		if err := bt.save(); err != nil {
			b.logf("batch %s: %v", bt.ID, err)
		}
		b.mu.Lock()
		q.queue = q.queue[1:]
		b.mu.Unlock()
		sent++
		how := "Sent to " + agent
		if res.Queued {
			how = fmt.Sprintf("Queued for %s (%s in line)", agent, ordinal(res.Position))
		}
		if wasHeld {
			how += ", held until now"
		}
		b.logf("batch %s: %s, %s", bt.ID, plural(len(bt.Messages), "message"), strings.ToLower(how[:1])+how[1:])
		b.reply(ctx, bt.Chat, how+": "+p.short+p.problems)
	}
}

// heldWhy says why a chat's batch can't go: the reason kept on the batch,
// and the answer for the chat ("" when the bot can't answer there).
func (b *Bridge) heldWhy(link *ChatLink, agent string) (string, string) {
	switch {
	case link == nil:
		return "this chat isn't linked", "Held: this chat isn't linked any more."
	case link.Left:
		return "the bot was removed from " + chatName(link), ""
	case agent == "" && link.Kind == KindDM:
		return "no linked agent", "Held: no agent linked. Link one to deliver: agentctl telegram link <agent id>."
	case agent == "":
		return "no linked agent", fmt.Sprintf("Held: this chat isn't linked to an agent yet. Link one to deliver: agentctl telegram link <agent id> --chat %d.", link.ChatID)
	}
	return agent + " ended", "Held: " + agent + " ended, re-link to deliver (agentctl telegram link <agent id>)."
}

// built is a batch as a prompt.
type built struct {
	text     string
	short    string // "3 messages, 2 images, 1 file"
	problems string // "; too big for the Bot API (31 MB): clip.mov, open it in Telegram"
	list     []string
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
	out := built{short: s, list: problems}
	if len(problems) > 0 {
		out.problems = "; " + strings.Join(problems, "; ")
	}
	return out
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

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	if strings.HasSuffix(word, "ch") {
		return fmt.Sprintf("%d %ses", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func ordinal(n int) string {
	suffix := "th"
	switch {
	case n%100 >= 11 && n%100 <= 13:
	case n%10 == 1:
		suffix = "st"
	case n%10 == 2:
		suffix = "nd"
	case n%10 == 3:
		suffix = "rd"
	}
	return fmt.Sprintf("%d%s", n, suffix)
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
