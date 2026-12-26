package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/botapi"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/bridges"
	chatrule "github.com/brushknight/agents-deck/backend/internal/domain/chat"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// TokenName is a bridge's bot token's name in the keystore.
func TokenName(id string) string { return "telegram-bot-token-" + id }

// Keystore keeps the bot tokens (pki.DefaultKeystore: the macOS Keychain, or
// 0600 files elsewhere).
type Keystore interface {
	Load(name string) ([]byte, error)
	Save(name string, secret []byte) error
	Delete(name string) error
}

var validID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// ValidID: a bridge id is lowercase letters, digits and dashes, at most 32.
func ValidID(id string) error {
	if !validID.MatchString(id) {
		return fmt.Errorf("bridge id %q: use lowercase letters, digits and dashes (at most 32)", id)
	}
	return nil
}

// Service runs every Telegram bridge inside agentctl serve, one poller each,
// and answers agentctl telegram on the unix socket (/local/telegram). The
// bridges are in telegram.json; each one's token is in the keystore. A token
// only ever arrives with setup; it is never logged or sent back.
type Service struct {
	Keys    Keystore
	Path    string // telegram.json
	Dir     string // <data>/telegram: each bridge's inbox is <Dir>/<id>/inbox
	Base    string // DefaultBase, or a test server
	HTTP    *http.Client
	Bot     func(token string) botapi.BotAPI // the Bot API for a token; nil: API, with Base and HTTP
	Deliver func(agent, text string) (chatrule.Delivery, error)
	Agent   func(id string) (chatrule.AgentInfo, bool)
	InQueue func(agent, id string) (int, bool)
	Limit   int
	Logf    func(format string, args ...any)
	// Changed: a chat asked for approval, one was approved or denied, or an
	// alert opened or closed (the dashboard's "telegram" event). Optional.
	Changed func()

	mu     sync.Mutex // runs and parent
	parent context.Context
	runs   map[string]*run

	fmu  sync.Mutex // telegram.json and cfgs; never held while calling into a bridge
	cfgs []Config
}

// The Telegram bridges as Settings manages them.
var _ bridges.Bridges = (*Service)(nil)

// bot is the Bot API for token.
func (s *Service) bot(token string) botapi.BotAPI {
	if s.Bot != nil {
		return s.Bot(token)
	}
	return &API{Base: s.Base, Token: token, HTTP: s.HTTP}
}

// run is one bridge's poller.
type run struct {
	bridge *Bridge
	cancel context.CancelFunc
	done   chan struct{} // closed when its poller has returned
	bot    string        // @username, once the token is checked
	name   string        // the bot's display name
	botID  int64
	err    string
	since  time.Time // when err started
	retry  time.Time // the next try after it
}

// fileVersion is telegram.json's layout: 2 has chats, 3 has their approval;
// a file without "v" is v1 (one chat per bridge). Older files are moved up
// when read.
const fileVersion = 3

type file struct {
	V       int      `json:"v"`
	Bridges []Config `json:"bridges"`
}

func (s *Service) changed() {
	if s.Changed != nil {
		s.Changed()
	}
}

func (s *Service) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, briefArgs(args)...) // files by base name
	}
}

func (s *Service) inbox(id string) string { return filepath.Join(s.Dir, id, "inbox") }

// load reads telegram.json; a missing file is no bridges.
func (s *Service) load() error {
	s.fmu.Lock()
	defer s.fmu.Unlock()
	// An older build wrote telegram.json through telegram.json.tmp; one left
	// by a crash mid-write is never read: it goes.
	_ = os.Remove(s.Path + ".tmp")
	b, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		s.cfgs = nil
		return nil
	}
	if err != nil {
		return err
	}
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(s.Path), err)
	}
	s.cfgs = f.Bridges
	if f.V < 3 {
		if _, err := os.Stat(s.Path + ".v2.bak"); f.V == 2 && err == nil {
			// The move to v3 happened before, so an older build rewrote the
			// file and dropped the approval marks: chats without one wait
			// for approval again (fail closed), never approved here.
			s.logf("telegram: an older agents deck rewrote telegram.json: chats wait for approval again")
		} else {
			// Every chat from before approval existed was made by the
			// paired account: approved once, on the first move to v3. In
			// v3 a chat with no mark waits.
			approveAll(s.cfgs, time.Now())
		}
	}
	switch {
	case f.V < 2:
		return s.migrateLocked(b)
	case f.V < fileVersion:
		if err := s.backupLocked(b, f.V); err != nil {
			return err
		}
		if err := s.writeLocked(); err != nil {
			return err
		}
		s.logf("telegram: telegram.json moved to v%d (chat approval): its chats count as approved", fileVersion)
	}
	return nil
}

// saveConfig puts c in the list (by id) and writes the file, 0600.
func (s *Service) saveConfig(c Config) error {
	c.ensureDM(time.Now())
	s.fmu.Lock()
	defer s.fmu.Unlock()
	found := false
	for i := range s.cfgs {
		if s.cfgs[i].ID == c.ID {
			s.cfgs[i], found = c, true
		}
	}
	if !found {
		s.cfgs = append(s.cfgs, c)
	}
	sort.Slice(s.cfgs, func(i, j int) bool { return s.cfgs[i].ID < s.cfgs[j].ID })
	return s.writeLocked()
}

// deleteConfig takes a bridge out of the list and writes the file.
func (s *Service) deleteConfig(id string) error {
	s.fmu.Lock()
	defer s.fmu.Unlock()
	kept := s.cfgs[:0]
	for _, c := range s.cfgs {
		if c.ID != id {
			kept = append(kept, c)
		}
	}
	s.cfgs = kept
	return s.writeLocked()
}

// writeLocked writes telegram.json, 0600; s.fmu is held.
func (s *Service) writeLocked() error {
	data, err := json.MarshalIndent(file{V: fileVersion, Bridges: s.cfgs}, "", "  ")
	if err != nil {
		return err
	}
	return filestore.Write(s.Path, append(data, '\n'))
}

func (s *Service) config(id string) (Config, bool) {
	s.fmu.Lock()
	defer s.fmu.Unlock()
	for _, c := range s.cfgs {
		if c.ID == id {
			return c, true
		}
	}
	return Config{}, false
}

func (s *Service) ids() []string {
	s.fmu.Lock()
	defer s.fmu.Unlock()
	var out []string
	for _, c := range s.cfgs {
		out = append(out, c.ID)
	}
	return out
}

// Start runs every bridge that has a token, until ctx ends.
func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	s.parent = ctx
	s.mu.Unlock()
	err := s.load()
	for _, id := range s.ids() {
		s.restart(id)
	}
	return err
}

func (s *Service) runOf(id string) *run {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runs[id]
}

// stop ends one bridge's poller, if it runs, and its timers, and waits
// until both have returned (so it can't save its config over a change made
// next, or deliver a batch a restarted bridge delivers too).
func (s *Service) stop(id string) {
	s.mu.Lock()
	r := s.runs[id]
	delete(s.runs, id)
	s.mu.Unlock()
	if r != nil {
		r.cancel()
		stopped := make(chan struct{})
		go func() {
			r.bridge.Stop()
			<-r.done
			close(stopped)
		}()
		select {
		case <-stopped:
		case <-time.After(10 * time.Second):
		}
	}
}

// Stop ends every bridge, as stop does, and starts none after it. When the
// deck stops.
func (s *Service) Stop() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.parent = nil
	ids := make([]string, 0, len(s.runs))
	for id := range s.runs {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.stop(id)
		}()
	}
	wg.Wait()
}

// restart stops one bridge and starts it again with its stored token, if
// it has one. Other bridges are left alone.
func (s *Service) restart(id string) {
	s.stop(id)
	cfg, ok := s.config(id)
	if !ok {
		return
	}
	tok, err := s.Keys.Load(TokenName(id))
	if err != nil || len(tok) == 0 {
		return
	}
	b := NewBridge(cfg)
	b.API = s.bot(strings.TrimSpace(string(tok)))
	b.Inbox, b.Deliver, b.Agent, b.Limit, b.Logf = s.inbox(id), s.Deliver, s.Agent, s.Limit, s.Logf
	b.Save, b.InQueue, b.Changed = s.saveConfig, s.InQueue, s.changed
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.parent == nil {
		return
	}
	if s.runs == nil {
		s.runs = map[string]*run{}
	}
	ctx, cancel := context.WithCancel(s.parent)
	r := &run{bridge: b, cancel: cancel, done: make(chan struct{})}
	s.runs[id] = r
	go func() {
		defer close(r.done)
		s.poll(ctx, id, r)
	}()
}

// poll checks the token (waiting for the network if needed) and that no
// other bridge uses the same bot, then runs the bridge.
func (s *Service) poll(ctx context.Context, id string, r *run) {
	wait := time.Second
	for ctx.Err() == nil {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		me, err := r.bridge.API.GetMe(c)
		cancel()
		if err == nil {
			if other := s.botTaken(id, me.ID); other != "" {
				s.setErr(r, fmt.Sprintf("bridge %s already uses @%s: one bot can't serve two bridges", other, me.Username))
				s.logf("telegram %s: @%s is already bridge %s's bot; not started", id, me.Username, other)
				return
			}
			r.bridge.SetBot(me)
			s.mu.Lock()
			r.bot, r.name, r.botID, r.err, r.since, r.retry = "@"+me.Username, me.FirstName, me.ID, "", time.Time{}, time.Time{}
			s.mu.Unlock()
			s.logf("telegram %s: listening as @%s", id, me.Username)
			break
		}
		s.setErr(r, err.Error())
		if errors.Is(err, botapi.ErrUnauthorized) {
			s.logf("telegram %s: %v", id, err)
			return
		}
		s.mu.Lock()
		r.retry = time.Now().Add(wait)
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, time.Minute)
	}
	if err := r.bridge.Run(ctx); err != nil {
		s.setErr(r, err.Error())
	}
}

// botTaken is the id of another running bridge with the same bot, or "".
func (s *Service) botTaken(id string, bot int64) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for other, r := range s.runs {
		if other != id && r.botID == bot && bot != 0 {
			return other
		}
	}
	return ""
}

func (s *Service) setErr(r *run, msg string) {
	s.mu.Lock()
	if r.err == "" || r.since.IsZero() {
		r.since = time.Now()
	}
	r.err, r.retry = msg, time.Time{}
	s.mu.Unlock()
}

// BridgeStatus is one bridge in GET /local/telegram.
type BridgeStatus struct {
	ID       string `json:"id"`
	On       bool   `json:"on"` // a token is stored and its poller runs
	Bot      string `json:"bot,omitempty"`
	BotName  string `json:"botName,omitempty"` // the bot's display name
	UserID   int64  `json:"userId,omitempty"`
	UserName string `json:"userName,omitempty"`
	// Agent and AgentTitle: the private chat's agent (before pairing: the one
	// it will go to) and its title, last known. Chats has every chat's.
	Agent      string `json:"agent,omitempty"`
	AgentTitle string `json:"agentTitle,omitempty"`
	// Chats: the private chat and the linked groups, each with its agent,
	// what the bot can read there, and its own counts.
	Chats []ChatStatus `json:"chats,omitempty"`
	// Alerts: every open alert (6 failed tries in an hour from one account
	// or group, or more than 20 from anyone), oldest first.
	Alerts []chatrule.Sender `json:"alerts,omitempty"`
	// Blocked: senders ignored now with no open alert (acknowledged, or
	// denied), soonest to lift first. Only on this handler, never on /v1.
	Blocked []chatrule.Sender `json:"blocked,omitempty"`
	Pending int               `json:"pending,omitempty"`
	Held    int               `json:"held,omitempty"`
	Waiting int               `json:"waiting,omitempty"`
	Error   string            `json:"error,omitempty"`
	Inbox   string            `json:"inbox"`
	Ignored int               `json:"ignored,omitempty"` // messages from other accounts, dropped (since the service started)
	// IgnoredToday: the same, today only.
	IgnoredToday int `json:"ignoredToday,omitempty"`
	// PairUntil: while a pairing code waits for /start, when it runs out (the code itself is only in setup's or pair's answer).
	PairUntil time.Time `json:"pairUntil,omitzero"`
	// ErrorSince and RetryAt: with error, when it started and when the next try is (zero: none planned).
	ErrorSince time.Time `json:"errorSince,omitzero"`
	RetryAt    time.Time `json:"retryAt,omitzero"`
	// HeldSince and HeldMessages: the held batches' oldest time and message count.
	HeldSince    time.Time  `json:"heldSince,omitzero"`
	HeldMessages int        `json:"heldMessages,omitempty"`
	Recent       []Delivery `json:"recent,omitempty"`    // GET only: the newest deliveries, newest first
	Dropped      int        `json:"dropped,omitempty"`   // only in the answer to drop: messages dropped
	PairCode     string     `json:"pairCode,omitempty"`  // only in the answer to setup or pair
	Delivered    int        `json:"delivered,omitempty"` // only in the answer to link: held batches that went
	// Chat: only in the answer to link, unlink or answers with a chat, and
	// to approve or deny: that chat (as it was, for deny).
	Chat *ChatStatus `json:"chat,omitempty"`
	// DeliveredMessages: only in the answer to link with a chat: held messages that went.
	DeliveredMessages int `json:"deliveredMessages,omitempty"`
	// Unlinked: only in the answer to unlink with a chat: the agent it had.
	Unlinked string `json:"unlinked,omitempty"`
}

func (s *Service) status(id string) BridgeStatus {
	cfg, _ := s.config(id)
	agent, title := cfg.DMAgent()
	out := BridgeStatus{ID: id, UserID: cfg.UserID, UserName: cfg.UserName, Agent: agent, AgentTitle: title, Inbox: s.inbox(id)}
	if cfg.UserID == 0 && cfg.PairCode != "" {
		out.PairUntil = cfg.PairUntil
	}
	out.Alerts, out.Blocked = cfg.Alerts(), cfg.Blocked(time.Now())
	s.mu.Lock()
	r := s.runs[id]
	if r != nil {
		out.On, out.Bot, out.BotName, out.Error = true, r.bot, r.name, r.err
		if r.err != "" {
			out.ErrorSince, out.RetryAt = r.since, r.retry
		}
	}
	s.mu.Unlock()
	if r != nil {
		st := r.bridge.Status()
		out.UserID, out.UserName, out.Alerts, out.Blocked = st.UserID, st.UserName, st.Config.Alerts(), st.Config.Blocked(time.Now())
		out.Agent, out.AgentTitle = st.Config.DMAgent()
		out.Chats = st.ChatStatus
		out.Pending, out.Held, out.Waiting = st.Pending, st.Held, st.Waiting
		out.Ignored, out.HeldSince, out.HeldMessages = st.Ignored, st.HeldSince, st.HeldMessages
		out.IgnoredToday = st.IgnoredToday
		if st.Error != "" {
			out.Error, out.ErrorSince, out.RetryAt = st.Error, st.ErrorSince, st.RetryAt
		}
	} else if all, err := loadBatches(s.inbox(id), nil); err == nil {
		byChat := map[int64]*chatQ{}
		for _, bt := range all {
			if byChat[bt.Chat] == nil {
				byChat[bt.Chat] = &chatQ{}
			}
			byChat[bt.Chat].queue = append(byChat[bt.Chat].queue, bt)
		}
		out.Chats = chatStatuses(cfg, func(c int64) *chatQ { return byChat[c] })
		var sum ChatStatus
		sum.countBatches(all)
		out.Held, out.Waiting, out.HeldMessages, out.HeldSince = sum.Held, sum.Waiting, sum.HeldMessages, sum.HeldSince
	}
	for i := range out.Chats {
		c := &out.Chats[i]
		c.Last = lastDelivery(s.inbox(id), c.ChatID)
		if c.Agent != "" && s.Agent != nil {
			info, ok := s.Agent(c.Agent)
			c.AgentEnded = !ok || info.Ended
		}
	}
	s.refreshTitles(id, &out)
	return out
}

// refreshTitles keeps each linked agent's title up to date while it is on
// the deck and runs, so the app can name it once it has ended or gone.
func (s *Service) refreshTitles(id string, out *BridgeStatus) {
	if s.Agent == nil {
		return
	}
	known := map[string]string{}
	if out.Agent != "" {
		known[out.Agent] = out.AgentTitle
	}
	for _, c := range out.Chats {
		if c.Agent != "" {
			known[c.Agent] = c.AgentTitle
		}
	}
	for agent, title := range known {
		info, ok := s.Agent(agent)
		if !ok || info.Ended || info.Title == "" || info.Title == title {
			continue
		}
		if err := s.update(id, func(c *Config) { c.retitle(agent, info.Title) }); err != nil {
			s.logf("telegram %s: keeping the agent's title: %v", id, err)
			continue
		}
		if out.Agent == agent {
			out.AgentTitle = info.Title
		}
		for i := range out.Chats {
			if out.Chats[i].Agent == agent {
				out.Chats[i].AgentTitle = info.Title
			}
		}
	}
}

// Request is POST /local/telegram.
type Request struct {
	Op     string `json:"op"`               // setup, pair, link, unlink, answers, check, approve, deny, ack, drop, forget, user, retry, off, remove
	Bridge string `json:"bridge,omitempty"` // "" = the only bridge ("default" for the first setup)
	Token  string `json:"token,omitempty"`  // setup
	Agent  string `json:"agent,omitempty"`  // link
	UserID int64  `json:"userId,omitempty"` // user
	// Chat: link, unlink, answers, approve or deny for one chat, by its
	// title or Telegram id ("": the private chat; for answers, the only
	// chat; for approve and deny, the only one waiting).
	Chat    string `json:"chat,omitempty"`
	Answers string `json:"answers,omitempty"` // answers: telegram or mirror
	Sender  string `json:"sender,omitempty"`  // ack: one alert's key ("": every open alert)
}

// pick resolves a request's bridge id.
func (s *Service) pick(id, op string) (string, error) {
	ids := s.ids()
	if id != "" {
		if err := ValidID(id); err != nil {
			return "", err
		}
		for _, x := range ids {
			if x == id {
				return id, nil
			}
		}
		if op == "setup" {
			return id, nil
		}
		return "", fmt.Errorf("there's no bridge %q (agentctl telegram lists them)", id)
	}
	switch len(ids) {
	case 0:
		if op == "setup" {
			return "default", nil
		}
		return "", errors.New("no Telegram bridge yet: agentctl telegram setup")
	case 1:
		return ids[0], nil
	}
	return "", fmt.Errorf("there are %d bridges (%s): say which with --bridge <id>", len(ids), strings.Join(ids, ", "))
}

// ServeHTTP answers agentctl telegram on the unix socket (/local/telegram):
// GET is List, POST is Change.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, s.List(r.URL.Query().Get("bridge"), r.URL.Query().Get("recent") != ""))
		return
	}
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "GET or POST")
		return
	}
	out, err := s.Change(r.Context(), r.Body)
	var no *apperrors.Refusal
	if errors.As(err, &no) {
		writeErr(w, no.Status, no.Reason)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// List is every bridge, or only the one named, as one document
// ({"bridges": [...]}; bridges.Bridges). recent adds each one's newest
// deliveries.
func (s *Service) List(bridge string, recent bool) any {
	var out []BridgeStatus
	for _, id := range s.ids() {
		if bridge == "" || bridge == id {
			st := s.status(id)
			if recent {
				st.Recent = recentDeliveries(s.inbox(id), 10)
			}
			out = append(out, st)
		}
	}
	return map[string]any{"bridges": out}
}

// Change runs the change body asks for (a Request) and answers the bridge
// after it (bridges.Bridges). A change that can't run is an
// apperrors.Refusal. A token arrives only here and never leaves: not in
// the answer, a refusal or the log.
func (s *Service) Change(ctx context.Context, body io.Reader) (any, error) {
	var req Request
	if err := json.NewDecoder(io.LimitReader(body, 8<<10)).Decode(&req); err != nil {
		return nil, apperrors.Refuse(http.StatusBadRequest, `body must be {"op": "setup"|"pair"|"link"|"unlink"|"answers"|"check"|"approve"|"deny"|"ack"|"drop"|"forget"|"user"|"retry"|"off"|"remove", "bridge": …}`)
	}
	id, err := s.pick(req.Bridge, req.Op)
	if err != nil {
		return nil, apperrors.Refuse(http.StatusBadRequest, err.Error())
	}
	code, msg, extra := s.do(ctx, id, req)
	if code != http.StatusOK {
		return nil, apperrors.Refuse(code, msg)
	}
	if req.Op == "remove" {
		return BridgeStatus{ID: id, Dropped: extra.dropped}, nil
	}
	out := s.status(id)
	out.PairCode, out.Delivered, out.Dropped = extra.code, extra.delivered, extra.dropped
	out.DeliveredMessages, out.Unlinked = extra.messages, extra.unlinked
	if extra.chat != 0 {
		for i := range out.Chats {
			if out.Chats[i].ChatID == extra.chat {
				out.Chat = &out.Chats[i]
			}
		}
	}
	if extra.denied != nil {
		out.Chat = extra.denied
	}
	if extra.forgot != nil {
		out.Chat = extra.forgot
	}
	return out, nil
}

type extra struct {
	code      string
	delivered int
	dropped   int
	messages  int   // held messages delivered by a chat's link
	chat      int64 // the chat a link, unlink or answers acted on
	unlinked  string
	denied    *ChatStatus // deny: the chat as it was
	forgot    *ChatStatus // forget: the chat as it was
}

// update changes a bridge's config, through its running bridge if any.
func (s *Service) update(id string, f func(*Config)) error {
	if r := s.runOf(id); r != nil {
		return r.bridge.Update(f)
	}
	c, ok := s.config(id)
	if !ok {
		c = Config{ID: id}
	}
	f(&c)
	return s.saveConfig(c)
}

func (s *Service) do(ctx context.Context, id string, req Request) (int, string, extra) {
	var x extra
	switch req.Op {
	case "setup":
		tok := strings.TrimSpace(req.Token)
		if tok == "" {
			return http.StatusBadRequest, "no token", x
		}
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		me, err := s.bot(tok).GetMe(c)
		cancel()
		if err != nil {
			return http.StatusBadRequest, err.Error(), x
		}
		for _, other := range s.ids() {
			if other == id {
				continue
			}
			if t, err := s.Keys.Load(TokenName(other)); err == nil && strings.TrimSpace(string(t)) == tok {
				return http.StatusConflict, "bridge " + other + " already uses this bot: one bot can't serve two bridges (make another with @BotFather)", x
			}
		}
		if other := s.botTaken(id, me.ID); other != "" {
			return http.StatusConflict, "bridge " + other + " already uses @" + me.Username + ": one bot can't serve two bridges", x
		}
		if err := s.Keys.Save(TokenName(id), []byte(tok)); err != nil {
			return http.StatusInternalServerError, "saving the token: " + err.Error(), x
		}
		s.logf("telegram %s: bot token saved (@%s)", id, me.Username)
		fallthrough
	case "pair":
		if t, err := s.Keys.Load(TokenName(id)); err != nil || len(t) == 0 {
			return http.StatusConflict, "bridge " + id + " has no bot token yet: agentctl telegram setup", x
		}
		x.code = NewPairCode()
		s.stop(id)
		if err := s.update(id, func(c *Config) {
			c.unpair()
			c.PairCode, c.PairUntil = x.code, time.Now().Add(PairTTL)
		}); err != nil {
			return http.StatusInternalServerError, err.Error(), x
		}
		s.restart(id)
		s.waitBot(ctx, id)
	case "approve", "deny":
		code, msg, x := s.approval(ctx, id, req, &x)
		if code == http.StatusOK {
			s.changed()
		}
		return code, msg, x
	case "ack":
		n := 0
		if err := s.update(id, func(c *Config) { n = c.ack(req.Sender, time.Now()) }); err != nil {
			return http.StatusInternalServerError, err.Error(), x
		}
		if n == 0 {
			return http.StatusConflict, "no open alert to acknowledge", x
		}
		s.logf("telegram %s: %d alert(s) acknowledged", id, n)
		s.changed()
	case "link", "unlink", "answers", "check":
		if req.Chat != "" || req.Op == "answers" || req.Op == "check" {
			return s.chatOp(ctx, id, req, &x)
		}
		if req.Op == "unlink" {
			return s.unlinkDM(id, x)
		}
		if req.Agent == "" {
			return http.StatusBadRequest, "which agent? agentctl telegram link <agent id>", x
		}
		title := ""
		if s.Agent != nil {
			info, ok := s.Agent(req.Agent)
			if !ok {
				return http.StatusNotFound, "there's no agent " + req.Agent + " on the deck", x
			}
			if info.Ended {
				return http.StatusConflict, req.Agent + " has ended: link an agent that runs", x
			}
			title = info.Title
		}
		if r := s.runOf(id); r != nil {
			if err := r.bridge.Update(func(c *Config) { a, _ := c.DMAgent(); c.setDM(a, title) }); err != nil {
				return http.StatusInternalServerError, err.Error(), x
			}
			n, err := r.bridge.Link(req.Agent)
			if err != nil {
				return http.StatusInternalServerError, err.Error(), x
			}
			x.delivered = n
		} else if err := s.update(id, func(c *Config) { c.setDM(req.Agent, title) }); err != nil {
			return http.StatusInternalServerError, err.Error(), x
		}
		s.logf("telegram %s: linked to %s", id, req.Agent)
	case "drop":
		if req.Chat != "" {
			return s.chatOp(ctx, id, req, &x)
		}
		n, err := s.dropHeld(id)
		if err != nil {
			return http.StatusInternalServerError, err.Error(), x
		}
		x.dropped = n
	case "forget":
		return s.chatOp(ctx, id, req, &x)
	case "user":
		if req.UserID <= 0 {
			return http.StatusBadRequest, "a Telegram user id is a positive number", x
		}
		if err := s.update(id, func(c *Config) {
			c.unpair()
			c.UserID, c.PairCode, c.PairUntil = req.UserID, "", time.Time{}
		}); err != nil {
			return http.StatusInternalServerError, err.Error(), x
		}
	case "retry":
		// Try Telegram again now, instead of at the next pause.
		if t, err := s.Keys.Load(TokenName(id)); err != nil || len(t) == 0 {
			return http.StatusConflict, "bridge " + id + " has no bot token: agentctl telegram setup", x
		}
		s.restart(id)
		s.waitBot(ctx, id)
	case "remove":
		// Drops the held messages, forgets the token and the pairing; the
		// inbox (what was delivered) stays on disk. The bridge stops first,
		// so no new batch is held while the held ones are dropped.
		s.stop(id)
		n, err := s.dropHeld(id)
		if err != nil {
			return http.StatusInternalServerError, err.Error(), x
		}
		x.dropped = n
		if err := s.Keys.Delete(TokenName(id)); err != nil {
			return http.StatusInternalServerError, err.Error(), x
		}
		if err := s.deleteConfig(id); err != nil {
			return http.StatusInternalServerError, err.Error(), x
		}
		s.logf("telegram %s: removed (token and pairing forgotten)", id)
	case "off":
		s.stop(id)
		if err := s.Keys.Delete(TokenName(id)); err != nil {
			return http.StatusInternalServerError, err.Error(), x
		}
		s.logf("telegram %s: bot token removed, bridge off (its inbox and settings stay)", id)
	default:
		return http.StatusBadRequest, `"op" is setup, pair, link, unlink, answers, check, approve, deny, ack, drop, forget, user, retry, off or remove`, x
	}
	switch req.Op {
	case "setup", "pair", "user", "remove", "off", "drop":
		// A waiting direct chat or a whole bridge may have gone: the
		// notices change, so screens and boards hear of it now.
		s.changed()
	}
	return http.StatusOK, "", x
}

// unlinkDM unlinks the private chat: its messages from now on are held
// (and the bot says so) until a link.
func (s *Service) unlinkDM(id string, x extra) (int, string, extra) {
	if r := s.runOf(id); r != nil {
		if err := r.bridge.Update(func(c *Config) { c.setDM("", "") }); err != nil {
			return http.StatusInternalServerError, err.Error(), x
		}
		if _, err := r.bridge.Link(""); err != nil {
			return http.StatusInternalServerError, err.Error(), x
		}
	} else if err := s.update(id, func(c *Config) { c.setDM("", "") }); err != nil {
		return http.StatusInternalServerError, err.Error(), x
	}
	s.logf("telegram %s: unlinked", id)
	return http.StatusOK, "", x
}

// bridgeFor is a bridge's running bridge, or one loaded from disk to change
// what's there (its timers stopped).
func (s *Service) bridgeFor(id string) (*Bridge, error) {
	if r := s.runOf(id); r != nil {
		return r.bridge, nil
	}
	c, _ := s.config(id)
	b := NewBridge(c)
	b.Inbox, b.Logf, b.Save = s.inbox(id), s.Logf, s.saveConfig
	if err := b.Load(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	for _, q := range b.chats {
		if q.timer != nil {
			q.timer.Stop()
		}
	}
	b.mu.Unlock()
	return b, nil
}

// dropHeld drops a bridge's held batches, running or not; it returns how
// many messages went.
func (s *Service) dropHeld(id string) (int, error) {
	r := s.runOf(id)
	var b *Bridge
	if r != nil {
		b = r.bridge
	} else { // not running: drop what's on disk
		c, _ := s.config(id)
		b = NewBridge(c)
		b.Inbox, b.Logf = s.inbox(id), s.Logf
		if err := b.Load(); err != nil {
			return 0, err
		}
		b.mu.Lock()
		for _, q := range b.chats {
			if q.timer != nil {
				q.timer.Stop()
			}
		}
		b.mu.Unlock()
	}
	_, msgs, err := b.DropHeld()
	if err != nil {
		return 0, err
	}
	return msgs, nil
}

// waitBot gives a restarted bridge a moment to learn its bot's name.
func (s *Service) waitBot(ctx context.Context, id string) {
	for range 40 {
		s.mu.Lock()
		r := s.runs[id]
		done := r == nil || r.bot != "" || r.err != ""
		s.mu.Unlock()
		if done {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// Notices is what needs you in the Telegram bridges, as counts only: chats
// waiting for approval, and open alerts, across every bridge (oldest
// first). It is the deck's model.NoticeSource: no names, no ids.
func (s *Service) Notices() []model.Notice {
	var wait, alerts model.Notice
	wait.Kind, alerts.Kind = model.NoticeTelegramApproval, model.NoticeTelegramAlert
	add := func(n *model.Notice, at time.Time) {
		n.Count++
		if n.Since.IsZero() || at.Before(n.Since) {
			n.Since = at
		}
	}
	for _, id := range s.ids() {
		cfg, _ := s.config(id)
		for _, l := range cfg.Chats {
			if !l.IsApproved() {
				add(&wait, l.RequestedAt)
			}
		}
		for _, a := range cfg.Alerts() {
			add(&alerts, a.AlertAt)
		}
	}
	var out []model.Notice
	for _, n := range []model.Notice{wait, alerts} {
		if n.Count > 0 {
			out = append(out, n)
		}
	}
	return out
}
