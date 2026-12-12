package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/paths"
	"github.com/brushknight/agents-deck/backend/internal/pki"
	"github.com/brushknight/agents-deck/backend/internal/queue"
	"github.com/brushknight/agents-deck/backend/internal/server"
	"github.com/brushknight/agents-deck/backend/internal/store"
	"github.com/brushknight/agents-deck/backend/internal/telegram"
)

// startTelegram runs the Telegram bridges in the service. Their prompts go
// in like any other: POST /v1/agents/{id}/prompt with "mode": "queue", as
// the device "telegram" (scope act), so they wait for a busy agent and show
// in the audit log.
func startTelegram(srv *server.Server, st *store.Store, keys pki.Keystore, demo bool, changed func()) *telegram.Service {
	who := devices.Device{Name: "telegram", Scope: devices.Act}
	var base string
	if demo {
		base, _ = standInAPI()
	} else {
		base = liveAPI()
	}
	s := &telegram.Service{
		Keys:    keys,
		Path:    filepath.Join(paths.Data(), "telegram.json"),
		Dir:     filepath.Join(paths.Data(), "telegram"),
		Base:    base, // tests: a stand-in for the Bot API on this computer ("": Telegram's)
		Limit:   server.MaxPromptBytes,
		Logf:    log.Printf,
		Changed: changed, // the dashboard's "telegram" event
		Deliver: func(agent, text string) (telegram.Result, error) {
			body, _ := json.Marshal(map[string]string{"text": text, "mode": "queue"})
			code, out := srv.Dispatch(who, http.MethodPost, "/v1/agents/"+url.PathEscape(agent)+"/prompt", body)
			var r struct {
				Status   string `json:"status"`
				Position int    `json:"position"`
				ID       string `json:"id"`
				Error    string `json:"error"`
			}
			_ = json.Unmarshal(out, &r)
			if code >= 300 {
				return telegram.Result{}, deliverErr(code, r.Error)
			}
			return telegram.Result{Queued: r.Status == "queued", Position: r.Position, ID: r.ID}, nil
		},
		InQueue: func(agent, id string) (int, bool) {
			if srv.Queue == nil {
				return 0, false
			}
			for i, it := range srv.Queue.List(agent) {
				if it.ID == id {
					return i + 1, true
				}
			}
			return 0, false
		},
		Agent: func(id string) (telegram.AgentInfo, bool) {
			e, ok := st.Get(id)
			if !ok {
				return telegram.AgentInfo{}, false
			}
			title := e.A.Title
			if title == "" {
				title = e.A.AITitle
			}
			if title == "" {
				title = e.A.Folder
			}
			n := 0
			if srv.Queue != nil {
				n = srv.Queue.Count(id)
			}
			return telegram.AgentInfo{Title: title, Status: string(e.A.Status), Queued: n, Ended: e.A.Status == model.Exited}, true
		},
	}
	if err := s.Start(context.Background()); err != nil {
		log.Printf("telegram: %v", err)
	}
	return s
}

// deliverErr is the deck's answer to a prompt as the bridge words it.
func deliverErr(code int, msg string) error {
	switch {
	case code == http.StatusNotFound:
		return telegram.ErrAgentGone
	case msg == server.ErrExited.Error():
		return telegram.ErrAgentStopped
	case msg == queue.ErrFull.Error():
		return telegram.ErrQueueFull
	case code == http.StatusUnprocessableEntity:
		return telegram.ErrNoTyping
	case msg == "":
		msg = http.StatusText(code)
	}
	return errors.New(msg)
}

// standInAPI reads AGENTS_DECK_TELEGRAM_API, a stand-in for the Bot API in
// tests. Only an address on this computer counts (telegram.StandIn); any
// other value is ignored, and the log says so. set: a stand-in is in use.
func standInAPI() (base string, set bool) {
	v := os.Getenv("AGENTS_DECK_TELEGRAM_API")
	base, ok := telegram.StandIn(v)
	if !ok {
		log.Printf("telegram: AGENTS_DECK_TELEGRAM_API ignored: a stand-in Bot API must be on this computer (http://127.0.0.1:<port>)")
	}
	return base, base != ""
}

// liveAPI is the Bot API a real deck uses: always Telegram's. A real deck
// never takes AGENTS_DECK_TELEGRAM_API (it would hand a real bot token to
// whatever listens on that port); only a demo does. Set, it's ignored here
// with a warning.
func liveAPI() string {
	if os.Getenv("AGENTS_DECK_TELEGRAM_API") != "" {
		log.Printf("telegram: AGENTS_DECK_TELEGRAM_API ignored: only a demo (agentctl serve --demo) uses a stand-in Bot API")
	}
	return ""
}

// telegramInDemo: a demo runs the Telegram bridges only against a stand-in
// Bot API on this computer, for tests; without one it runs none.
func telegramInDemo() bool {
	_, set := standInAPI()
	return set
}

// telegramCmd: agentctl telegram [--bridge <id>] [setup | chats | link <agent> [--chat <c>] | unlink [--chat <c>] |
// answers telegram|mirror [--chat <c>] | approve [--chat <c>] [--yes] | deny [--chat <c>] | ack [<alert>] | drop [--chat <c>] |
// forget --chat <c> | pair |
// user <id> | off | status].
// Everything goes through the service (/local/telegram), which keeps each
// bridge's token in the keystore; the token is read here without echo and
// never printed.
func telegramCmd(args []string) error {
	fs := flag.NewFlagSet("telegram", flag.ExitOnError)
	bridge := fs.String("bridge", "", "the bridge `id` (needed when there are several)")
	chat := fs.String("chat", "", "a chat's `title or Telegram id` (agentctl telegram chats lists them)")
	yes := fs.Bool("yes", false, "approve without asking")
	_ = fs.Parse(reorder(args, map[string]bool{"--bridge": true, "-bridge": true, "--chat": true, "-chat": true}))
	args = fs.Args()
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
	}
	req := telegram.Request{Bridge: *bridge, Chat: *chat}
	switch sub {
	case "chats":
		bs, err := telegramStatus(*bridge)
		if err != nil || bs == nil {
			return err
		}
		for i, b := range bs {
			if len(bs) > 1 {
				if i > 0 {
					fmt.Println()
				}
				fmt.Println("Bridge " + b.ID + ":")
			}
			printChats(os.Stdout, b)
		}
		return nil
	case "answers":
		mode := argAt(args, 1)
		if mode != "telegram" && mode != "mirror" {
			return errors.New("usage: agentctl telegram answers telegram|mirror --chat <title or id>\n  telegram: the chat gets answers to what it sent; mirror: deck turns go there too")
		}
		req.Op, req.Answers = "answers", mode
	case "status", "ls":
		bs, err := telegramStatus(*bridge)
		if err != nil || bs == nil {
			return err
		}
		for i, b := range bs {
			if i > 0 {
				fmt.Println()
			}
			printBridge(b, len(bs) > 1 || b.ID != "default")
		}
		return nil
	case "setup":
		tok, err := readToken()
		if err != nil {
			return err
		}
		req.Op, req.Token = "setup", tok
	case "pair":
		req.Op = "pair"
	case "link":
		if len(args) != 2 {
			return errors.New("usage: agentctl telegram [--bridge <id>] link <agent id> [--chat <title or id>]   (agentctl ls shows the ids)")
		}
		req.Op, req.Agent = "link", args[1]
	case "user":
		id, err := strconv.ParseInt(strings.TrimSpace(argAt(args, 1)), 10, 64)
		if err != nil || id <= 0 {
			return errors.New("usage: agentctl telegram [--bridge <id>] user <Telegram user id>   (a number)")
		}
		req.Op, req.UserID = "user", id
	case "unlink":
		req.Op = "unlink"
	case "ack":
		req.Op, req.Sender = "ack", argAt(args, 1)
	case "forget":
		if *chat == "" {
			return errors.New("usage: agentctl telegram forget --chat <title or id>   (a group the bot was removed from)")
		}
		req.Op = "forget"
	case "approve", "deny":
		req.Op = sub
		if sub == "approve" && !*yes {
			ok, err := confirmApprove(*bridge, *chat, os.Stdin, os.Stdout, stdinTerminal())
			if err != nil || !ok {
				return err
			}
		}
	case "drop":
		req.Op = "drop"
	case "off":
		req.Op = "off"
	default:
		return fmt.Errorf("unknown telegram command %q: setup, chats, link, unlink, answers, approve, deny, ack, drop, forget, pair, user, off, status", sub)
	}
	var st telegram.BridgeStatus
	if err := callTimeout("POST", "/local/telegram", req, &st, 40*time.Second); err != nil {
		return err
	}
	if st.Chat != nil { // link, unlink, answers, approve, deny, drop or forget for one chat
		fmt.Println(chatDone(req, st))
		return nil
	}
	if req.Op == "ack" {
		fmt.Println("Acknowledged. An ignored sender stays ignored until its time runs out.")
	}
	if req.Op == "drop" {
		fmt.Printf("Dropped %d held message(s): deleted from this computer; they stay in your Telegram chat.\n", st.Dropped)
	}
	if req.Op == "link" && st.Delivered > 0 {
		fmt.Printf("Delivered %d held batch(es) to %s.\n", st.Delivered, st.Agent)
	}
	printBridge(st, st.ID != "default")
	return nil
}

// telegramStatus reads every bridge (or one), with recent deliveries; nil
// (and a line saying so) when there's none yet.
func telegramStatus(bridge string) ([]telegram.BridgeStatus, error) {
	q := "?recent=1"
	if bridge != "" {
		q += "&bridge=" + url.QueryEscape(bridge)
	}
	var res struct{ Bridges []telegram.BridgeStatus }
	if err := call("GET", "/local/telegram"+q, nil, &res); err != nil {
		return nil, err
	}
	if len(res.Bridges) == 0 {
		if bridge != "" {
			return nil, fmt.Errorf("there's no bridge %q", bridge)
		}
		fmt.Println("No Telegram bridge yet. Start with: agentctl telegram setup")
		return nil, nil
	}
	return res.Bridges, nil
}

// printChats is agentctl telegram chats: one row per chat.
func printChats(w io.Writer, b telegram.BridgeStatus) {
	if len(b.Chats) == 0 {
		fmt.Fprintln(w, "No chats yet: pair the bot (agentctl telegram pair), or add it to a group as an admin and send /link there.")
		return
	}
	widths := []int{15, 9, 15, 17, 27, 0}
	row := func(c ...string) {
		var line strings.Builder
		for i, cell := range c {
			line.WriteString(cell)
			if pad := widths[i] - utf8.RuneCountInString(cell); i < len(c)-1 {
				line.WriteString(strings.Repeat(" ", max(pad, 1)))
			}
		}
		fmt.Fprintln(w, line.String())
	}
	row("CHAT", "KIND", "AGENT", "ANSWERS", "LAST", "HELD")
	for _, c := range b.Chats {
		agent, answers, held := "–", "telegram only", strconv.Itoa(c.HeldMessages)
		switch {
		case c.Agent != "" && c.AgentEnded:
			agent = "(ended)"
		case c.Agent != "":
			agent = c.Agent
		}
		if c.Answers == telegram.AnswersMirror {
			answers = "mirror all"
		}
		last := ""
		if c.Last != nil {
			last = c.Last.At.Local().Format("15:04") + " · " + shortCount(c.Last.Summary)
			if c.Last.Unsure { // the service stopped while sending it
				last = "may not have arrived " + c.Last.At.Local().Format("15:04")
			}
		}
		switch {
		case c.Approval != telegram.Approved:
			agent, answers, last, held = "–", "–", "waiting for approval", "–"
		case c.Left:
			last, answers, held = "the bot was removed", "–", strconv.Itoa(c.HeldMessages)
		case c.Kind != telegram.KindDM && c.ReadState != telegram.ReadAll:
			agent, answers, last, held = "–", "–", "not an admin yet", "–"
		case c.Failed > 0:
			last = "couldn't deliver " + c.FailedSince.Local().Format("15:04")
			held = strconv.Itoa(c.Failed)
		}
		row(c.Title, telegram.KindLabel(c.Kind), agent, answers, last, held)
	}
}

// shortCount: "4 messages, 3 images" as the chats table shows it.
func shortCount(s string) string {
	s = strings.ReplaceAll(s, " messages", " msgs")
	return strings.ReplaceAll(s, " message", " msg")
}

// chatDone is the one line after link, unlink, answers, approve or deny
// for one chat.
func chatDone(req telegram.Request, st telegram.BridgeStatus) string {
	c := st.Chat
	answers := "telegram only"
	if c.Answers == telegram.AnswersMirror {
		answers = "mirror everything"
	}
	switch req.Op {
	case "drop":
		return fmt.Sprintf("Dropped %s from %s: deleted from this computer; they stay in Telegram.", plural(st.Dropped, "held message"), c.Title)
	case "forget":
		if st.Dropped > 0 {
			return fmt.Sprintf("%s is off the list, and its %s dropped. What it delivered stays in the inbox.", c.Title, plural(st.Dropped, "held message"))
		}
		return c.Title + " is off the list. What it delivered stays in the inbox."
	case "approve":
		if c.Kind == telegram.KindDM {
			return c.Title + " approved: paired. Messages there go to " + cmp.Or(c.Agent, "no agent yet (agentctl telegram link <agent id>)") + "."
		}
		return c.Title + " approved. Messages there go to " + cmp.Or(c.Agent, "no agent yet (agentctl telegram link <agent id> --chat "+strconv.FormatInt(c.ChatID, 10)+")") + "."
	case "deny":
		if c.Kind == telegram.KindDM {
			return c.Title + " denied and removed. It needs a new code to ask again (agentctl telegram pair)."
		}
		return c.Title + " denied and removed."
	case "answers":
		if c.Answers == telegram.AnswersMirror {
			return c.Title + ": mirror everything  · deck turns go there too, as You: and Agent:"
		}
		return c.Title + ": telegram replies only  · the chat gets answers to what it sent"
	case "unlink":
		from := ""
		if st.Unlinked != "" {
			from = " from " + st.Unlinked
		}
		return c.Title + " unlinked" + from + ". New messages are held until you link it again."
	}
	line := c.Title + " → " + c.Agent
	if st.DeliveredMessages > 0 {
		return line + "  · " + plural(st.DeliveredMessages, "held message") + " delivered"
	}
	return line + "  (answers: " + answers + ")"
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	if w, ok := strings.CutSuffix(word, "try"); ok {
		return strconv.Itoa(n) + " " + w + "tries"
	}
	return strconv.Itoa(n) + " " + word + "s"
}

func argAt(args []string, i int) string {
	if i < len(args) {
		return args[i]
	}
	return ""
}

// readToken reads a bot token from the terminal without showing it, or from
// a pipe.
func readToken() (string, error) {
	fi, _ := os.Stdin.Stat()
	if fi != nil && fi.Mode()&os.ModeCharDevice != 0 {
		fmt.Fprint(os.Stderr, "Paste the bot token from @BotFather (it isn't shown): ")
		if restore, err := echoOff(os.Stdin); err == nil {
			defer func() { restore(); fmt.Fprintln(os.Stderr) }()
		}
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	tok := strings.TrimSpace(line)
	if tok == "" {
		if err != nil {
			return "", fmt.Errorf("no token read: %w", err)
		}
		return "", errors.New("no token given")
	}
	return tok, nil
}

// summaryLines is agentctl telegram status for a running bridge: the bot,
// who it is paired with and whether it is connected, then its chats.
func summaryLines(b telegram.BridgeStatus) []string {
	bot := b.Bot
	if b.BotName != "" {
		bot += " (" + b.BotName + ")"
	}
	paired := "not paired yet (agentctl telegram pair)"
	if b.UserID != 0 {
		who := b.UserName
		if who == "" {
			who = "Telegram user " + strconv.FormatInt(b.UserID, 10)
		}
		paired = "paired with " + who
	}
	conn := "connected"
	switch {
	case b.Error != "":
		conn = "not connected: " + b.Error
	case b.Bot == "":
		bot, conn = "(checking the token)", "connecting"
	}
	linked, held, heldMsgs, failed, waiting := 0, 0, 0, 0, 0
	for _, c := range b.Chats {
		if c.Approval != telegram.Approved {
			waiting++
			if c.Kind == telegram.KindDM && b.UserID == 0 {
				paired = c.Title + " asked to pair: approve it (agentctl telegram approve)"
			}
			continue
		}
		if c.Agent != "" && !c.Left { // an ended agent is still linked: its chat holds
			linked++
		}
		if c.Held > 0 {
			held++
			heldMsgs += c.HeldMessages
		}
		failed += c.Failed
	}
	chats := fmt.Sprintf("%s: %d linked · %d held (%s) · %d failed · ignored today: %d from other accounts",
		plural(len(b.Chats), "chat"), linked, held, plural(heldMsgs, "message"), failed, b.IgnoredToday)
	if waiting > 0 {
		chats += fmt.Sprintf(" · %d waiting for approval", waiting)
	}
	out := []string{bot + " · " + paired + " · " + conn, chats}
	for _, a := range b.Alerts {
		out = append(out, alertLine(a))
	}
	return out
}

// alertLine is one open alert: who, how many tries, until when it's
// ignored, and how to close it.
func alertLine(a telegram.Sender) string {
	kind, id, _ := strings.Cut(a.Key, ":")
	who := map[string]string{"user": "the account ", "chat": "the group "}[kind] + cmp.Or(a.Name, id)
	if a.Key == "bot" {
		return fmt.Sprintf("Alert %s: more than 20 failed tries in an hour, from anyone. The pairing code was cancelled. (agentctl telegram ack bot)",
			a.AlertAt.Local().Format("15:04"))
	}
	line := fmt.Sprintf("Alert %s: %s from %s", a.AlertAt.Local().Format("15:04"), plural(a.Fails, "failed try"), who)
	if a.IgnoredUntil.After(time.Now()) {
		line += ", ignored until " + a.IgnoredUntil.Local().Format("Jan 2 15:04")
	}
	return line + ". The pairing code was cancelled. (agentctl telegram ack " + a.Key + ")"
}

func printBridge(b telegram.BridgeStatus, named bool) {
	if b.On && b.PairCode == "" {
		if named {
			fmt.Println("Bridge " + b.ID + ":")
		}
		for _, l := range summaryLines(b) {
			fmt.Println(l)
		}
		return
	}
	title := "Telegram"
	if named {
		title = "Telegram bridge " + b.ID
	}
	if !b.On {
		fmt.Printf("%s: off (no bot token; agentctl telegram setup", title)
		if named {
			fmt.Printf(" --bridge %s", b.ID)
		}
		fmt.Println(")")
	} else {
		bot := b.Bot
		if bot == "" {
			bot = "(checking the token)"
		}
		fmt.Printf("%s: %s\n", title, bot)
	}
	switch {
	case b.PairCode != "":
		fmt.Printf("  Pair it: in Telegram, open %s and send\n\n      /start %s\n\n  (valid %d minutes", b.Bot, b.PairCode, int(telegram.PairTTL/time.Minute))
		if strings.HasPrefix(b.Bot, "@") {
			fmt.Printf(", or open https://t.me/%s?start=%s", strings.TrimPrefix(b.Bot, "@"), b.PairCode)
		}
		fmt.Println(")")
	case b.UserID == 0:
		fmt.Println("  Paired with: nobody yet (agentctl telegram pair)")
	default:
		who := b.UserName
		if who == "" {
			who = "Telegram user " + strconv.FormatInt(b.UserID, 10)
		}
		fmt.Println("  Paired with:", who)
	}
	if b.Agent == "" {
		fmt.Println("  Linked to:   no agent yet (agentctl telegram link <agent id>)")
	} else {
		fmt.Println("  Linked to:  ", b.Agent)
	}
	if b.Held > 0 {
		fmt.Printf("  Held:        %d message(s) in %d batch(es), delivered when you link a running agent (or: agentctl telegram drop)\n", b.HeldMessages, b.Held)
	}
	if b.Waiting > 0 {
		fmt.Printf("  Waiting:     %d batch(es) to deliver\n", b.Waiting)
	}
	if b.Pending > 0 {
		fmt.Printf("  Arriving:    %d message(s), sent after a few quiet seconds\n", b.Pending)
	}
	if b.Ignored > 0 {
		fmt.Printf("  Ignored:     %d message(s) from other accounts since the service started\n", b.Ignored)
	}
	fmt.Println("  Files in:   ", b.Inbox)
	if b.Error != "" {
		fmt.Println("  Problem:    ", b.Error)
	}
}

// confirmApprove asks before a chat is let in: what it sends runs as if
// typed on this computer. Cancel is the default; only "y" or "yes" goes on.
// Without a terminal it refuses: --yes says so instead.
func confirmApprove(bridge, chat string, in io.Reader, out io.Writer, terminal bool) (bool, error) {
	bs, err := telegramStatus(bridge)
	if err != nil || bs == nil {
		return false, err
	}
	name, group, err := waitingChat(bs[0], chat)
	if err != nil {
		return false, err
	}
	if !terminal {
		return false, errors.New("approving lets " + name + " use Claude on this computer: run it in a terminal, or add --yes")
	}
	return askApprove(name, group, in, out), nil
}

// waitingChat is the name of the chat approve would act on, as the
// service picks it, and whether it's a group; the service checks again.
func waitingChat(b telegram.BridgeStatus, chat string) (string, bool, error) {
	var waiting []telegram.ChatStatus
	for _, c := range b.Chats {
		if c.Approval == telegram.Approved {
			continue
		}
		if chat == "" || strings.EqualFold(c.Title, chat) || strconv.FormatInt(c.ChatID, 10) == chat {
			waiting = append(waiting, c)
		}
	}
	switch {
	case len(waiting) == 1:
		if c := waiting[0]; c.Kind == telegram.KindDM {
			return cmp.Or(c.FromName, c.Title), false, nil
		}
		return cmp.Or(waiting[0].Title, strconv.FormatInt(waiting[0].ChatID, 10)), true, nil
	case len(waiting) > 1:
		return "", false, fmt.Errorf("%d chats are waiting: say which with --chat <title or id> (agentctl telegram chats lists them)", len(waiting))
	case chat != "":
		return "", false, fmt.Errorf("no chat %q is waiting for approval (agentctl telegram chats lists them)", chat)
	}
	return "", false, errors.New("no chat is waiting for approval")
}

// askApprove asks as the deck's confirm does, for a direct chat or a group.
func askApprove(name string, group bool, in io.Reader, out io.Writer) bool {
	warn := "This person will get full access to Claude through the linked agent. What they send runs as if you\n" +
		"typed it on this computer: it can read and change files and run commands.\n"
	if group {
		warn = "Your messages in this group will get full access to Claude through the linked agent: what you write\n" +
			"there runs as if you typed it on this computer, and it can read and change files and run commands.\n" +
			"Everyone in " + name + " sees the agent's answers there.\n"
	}
	fmt.Fprintf(out, "⚠ Approve %s? Are you sure?\n%sApprove? [y/N] ", name, warn)
	line, _ := bufio.NewReader(in).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	fmt.Fprintln(out, "Cancelled: nothing changed.")
	return false
}

func stdinTerminal() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
