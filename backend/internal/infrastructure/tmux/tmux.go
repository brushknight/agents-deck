// Package tmux drives the private tmux server that hosts every agent
// (`tmux -L agentsterm`), so agents never mix with the user's own tmux.
package tmux

import (
	"errors"
	"fmt"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/testguard"
	"log"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Socket is the name of the deck's own tmux server (tmux -L): config.json
// "tmuxSocket", "agentsterm" by default. A second deck on the same computer
// (a test instance) needs a name of its own, or it would adopt the first
// one's agents.
var Socket = DefaultSocket

// BinEnv names a tmux binary for a process under the test guard only (see
// Bin): the end-to-end tests point it at their stub.
const BinEnv = "AGENTSTERM_TMUX_BIN"

// DefaultSocket is the tmux server's name when config.json doesn't set one.
const DefaultSocket = "agentsterm"

// guard stops a test from reaching the deck's own tmux server: under a
// test, Socket must name a server of the test's own.
func guard() {
	if Socket == DefaultSocket {
		testguard.Refuse("the deck's own tmux server (-L " + DefaultSocket + ")")
	}
}

// SetSocket uses name for the tmux server: letters, digits, '.', '_' and
// '-', at most 64 (tmux makes a file of that name). "" keeps the default.
func SetSocket(name string) error {
	if name == "" {
		Socket = DefaultSocket
		return nil
	}
	if len(name) > 64 || strings.Trim(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-") != "" || strings.HasPrefix(name, ".") {
		return fmt.Errorf("tmuxSocket %q: use letters, digits, '.', '_' and '-' (at most 64)", name)
	}
	Socket = name
	return nil
}

// Exact is the target of the session called name and nothing else. A bare
// name is also a prefix: once "a" is gone, "-t a" reaches "a-1".
func Exact(name string) string { return "=" + name }

// ExactPane is the target of the current pane (and window) of the session
// called name and nothing else. Commands that take a pane or a window, and
// set-option, need the colon: without it "=a" is read as a pane, refused,
// or, for list-panes, matched by prefix again.
func ExactPane(name string) string { return "=" + name + ":" }

// NewSession starts a detached session running argv in dir with extra env.
func NewSession(name, dir string, env []string, argv []string) error {
	args := []string{"new-session", "-d", "-s", name, "-c", dir, "-x", "200", "-y", "50"}
	for _, e := range env {
		args = append(args, "-e", e)
	}
	args = append(args, argv...)
	if _, err := run(args...); err != nil {
		return describe(err)
	}
	// Quiet, agent-friendly defaults on our private server only.
	for _, o := range [][]string{
		{"set-option", "-t", ExactPane(name), "status", "off"},
		{"set-option", "-t", ExactPane(name), "history-limit", "50000"},
	} {
		_, _ = run(o...)
	}
	ServerDefaults()
	return nil
}

// pbcopy puts tmux selections on the macOS clipboard.
const pbcopy = "/usr/bin/pbcopy"

// NativeMouse reports whether the terminal, not tmux, should own the mouse
// (agentctl set mouse); the daemon wires it to config.json.
var NativeMouse = func() bool { return false }

// TitleFormat is the terminal tab title of an agent pane. (No ":" or "/"
// in the patterns: tmux would split the format there.)
const TitleFormat = "#{?#{m/r:[A-Za-z0-9],#{pane_title}},#{s/^[^A-Za-z0-9]+ //:pane_title},#{b:pane_current_path}}"

// ServerDefaults sets the server-wide options and key bindings of our private
// server (a no-op while it isn't running; NewSession applies them again).
//
// Mouse, native (default): tmux mouse mode is off, so iTerm itself selects,
// copies, ⌘-clicks links and scrolls. Hyperlinks (OSC 8, which Claude Code
// prints) are passed through, and tmux skips the alternate screen so what
// scrolls off lands in iTerm's own scrollback. Terminal features and
// overrides are read when a client attaches: reattach to pick them up.
//
// Mouse, tmux (default): tmux mouse mode is on (the wheel scrolls tmux
// history). A drag selection stays highlighted and goes to the clipboard; a
// click clears it, and typing leaves copy mode with the key passed on to the
// agent. iTerm never sees the clicks, so tmux opens links itself: a plain
// click on a hyperlink or a URL runs `agentctl open-link` (web pages open,
// files are only shown in Finder).
func ServerDefaults() {
	native := NativeMouse()
	mouse, screen := "on", []string{"set-option", "-su", "terminal-overrides[90]"}
	// Hyperlinks (OSC 8) reach iTerm only when iTerm owns the mouse (⌘-click).
	// tmux re-sends them on every redraw, and iTerm keeps a mark for each
	// one. On tmux's alternate screen nothing scrolls away, so the marks
	// never go and iTerm walks all of them on every frame: after a day or
	// two it stops responding. Leaving "hyperlinks" out of terminal-features
	// is not enough: tmux turns it on by itself when iTerm answers its
	// version query, so the link capability (Hls) is removed instead; tmux
	// applies overrides after what it detects. With tmux's mouse, clicks
	// open links from tmux's own record of them.
	links := [][]string{
		{"set-option", "-su", "terminal-features[90]"},
		{"set-option", "-s", "terminal-overrides[91]", "*:Hls@"},
	}
	if native {
		mouse, screen = "off", []string{"set-option", "-s", "terminal-overrides[90]", "*:smcup@:rmcup@"}
		links = [][]string{
			{"set-option", "-s", "terminal-features[90]", "*:hyperlinks"},
			{"set-option", "-su", "terminal-overrides[91]"},
		}
	}
	self, _ := os.Executable()
	cmds := [][]string{
		{"set-option", "-g", "mouse", mouse},
		// Words end at spaces, quotes and brackets: a URL or a path is one
		// word (double-click selects it whole, a click on it opens it).
		{"set-option", "-g", "word-separators", ` "'()<>[]{}|` + "`"},
		{"bind-key", "-n", "MouseUp1Pane", `if-shell -F "#{mouse_any_flag}" { send-keys -M } { run-shell -b "'` + self + `' open-link --link=#{q:mouse_hyperlink} --word=#{q:mouse_word}" }`},
		screen,
		// The terminal tab shows the agent's name as Claude Code sets it,
		// not just "tmux", without its leading status glyph ("✳ CMM server"
		// is "CMM server": a narrow tab showed only the ✳), and the folder
		// while the pane has no name yet.
		{"set-option", "-g", "set-titles", "on"},
		{"set-option", "-g", "set-titles-string", TitleFormat},
		{"set-option", "-g", "escape-time", "10"},
		{"set-option", "-g", "focus-events", "on"}, // lets us see which tab has focus
		{"bind-key", "-n", "C-q", "detach-client"},
		{"bind-key", "-n", "DoubleClick1Pane", `select-pane -t = ; if-shell -F "#{||:#{pane_in_mode},#{mouse_any_flag}}" { send-keys -M } { copy-mode -H ; send-keys -X select-word ; send-keys -X copy-pipe-no-clear ` + pbcopy + ` }`},
		{"bind-key", "-n", "TripleClick1Pane", `select-pane -t = ; if-shell -F "#{||:#{pane_in_mode},#{mouse_any_flag}}" { send-keys -M } { copy-mode -H ; send-keys -X select-line ; send-keys -X copy-pipe-no-clear ` + pbcopy + ` }`},
	}
	cmds = append(cmds, links...)
	for _, table := range []string{"copy-mode", "copy-mode-vi"} {
		cmds = append(cmds,
			[]string{"bind-key", "-T", table, "MouseDragEnd1Pane", "send-keys -X copy-pipe-no-clear " + pbcopy},
			[]string{"bind-key", "-T", table, "DoubleClick1Pane", "select-pane ; send-keys -X select-word ; send-keys -X copy-pipe-no-clear " + pbcopy},
			[]string{"bind-key", "-T", table, "TripleClick1Pane", "select-pane ; send-keys -X select-line ; send-keys -X copy-pipe-no-clear " + pbcopy},
		)
		for _, k := range passThroughKeys() {
			cmds = append(cmds, []string{"bind-key", "-T", table, k.name, "send-keys -X cancel ; send-keys " + k.send})
		}
	}
	// Sessions made by older versions set mouse per session: follow the global.
	for name := range Sessions() {
		cmds = append(cmds, []string{"set-option", "-u", "-t", ExactPane(name), "mouse"})
	}
	if err := Batch(cmds); err != nil {
		log.Printf("tmux defaults: %v", err)
	}
}

// Batch runs tmux commands in a few calls, joined with ";" (one call has a
// size limit). It returns the last error.
func Batch(cmds [][]string) error {
	var last error
	for len(cmds) > 0 {
		n := min(len(cmds), 40)
		var args []string
		for i, c := range cmds[:n] {
			if i > 0 {
				args = append(args, ";")
			}
			args = append(args, c...)
		}
		if _, err := run(args...); err != nil {
			last = describe(err)
		}
		cmds = cmds[n:]
	}
	return last
}

type passKey struct{ name, send string }

// passThroughKeys are the typing keys that, in copy mode, leave it and reach
// the agent: printable ASCII (sent as hex, so nothing needs quoting) plus
// Space, Enter, Tab and Backspace. Arrows, Page Up/Down and the wheel keep
// scrolling the history; Escape and C-c still just leave copy mode.
func passThroughKeys() []passKey {
	keys := []passKey{{"Space", "Space"}, {"Enter", "Enter"}, {"Tab", "Tab"}, {"BSpace", "BSpace"}}
	for c := byte('!'); c <= '~'; c++ {
		name := string(c)
		if c == ';' {
			name = `\;` // a bare ";" separates commands
		}
		keys = append(keys, passKey{name, fmt.Sprintf("-H %02x", c)})
	}
	return keys
}

func describe(err error) error {
	var ee *exec.ExitError
	if errors.As(err, &ee) && len(ee.Stderr) > 0 {
		return errors.New(strings.TrimSpace(string(ee.Stderr)))
	}
	return err
}

// Sessions returns the names of live sessions (empty when the server is down).
func Sessions() map[string]bool {
	live := map[string]bool{}
	for name := range SessionActivity() {
		live[name] = true
	}
	return live
}

// List names the live sessions and says whether a server runs. err: the
// listing failed (a timeout, an error other than "no server running"), so
// nothing is known about the sessions.
func List() (map[string]bool, bool, error) {
	out, err := run("list-sessions", "-F", sessionFormat)
	switch {
	case err == nil:
	case noServer(err):
		return map[string]bool{}, false, nil
	default:
		return nil, false, err
	}
	act := map[string]time.Time{}
	for _, l := range strings.Split(out, "\n") {
		addSession(act, l)
	}
	live := make(map[string]bool, len(act))
	for name := range act {
		live[name] = true
	}
	return live, true, nil
}

// SessionActivity maps each live session to the last time its window
// printed anything (tmux's window_activity; zero if tmux didn't say).
func SessionActivity() map[string]time.Time {
	out, err := run("list-sessions", "-F", sessionFormat)
	live := map[string]time.Time{}
	if err != nil {
		return live
	}
	for _, l := range strings.Split(out, "\n") {
		addSession(live, l)
	}
	return live
}

const sessionFormat = "#{session_name} #{window_activity}"

// addSession adds one line of sessionFormat to live.
func addSession(live map[string]time.Time, l string) {
	i := strings.LastIndexByte(l, ' ')
	if i <= 0 {
		return
	}
	name, at := l[:i], l[i+1:]
	var t time.Time
	if n, err := strconv.ParseInt(at, 10, 64); err == nil && n > 0 {
		t = time.Unix(n, 0).UTC()
	}
	live[name] = t
}

// PaneTTYs are the terminals of every pane on our server (agentctl's agents).
func PaneTTYs() map[string]bool {
	out, _ := run("list-panes", "-a", "-F", "#{pane_tty}")
	ttys := map[string]bool{}
	for _, l := range strings.Fields(out) {
		ttys[l] = true
	}
	return ttys
}

// State is what the service checks every second, read in one tmux call
// rather than three.
type State struct {
	Running  bool                 // the server answered
	Failed   bool                 // the call failed or timed out: nothing is known (not "no server")
	Activity map[string]time.Time // as SessionActivity
	Clients  []Client             // as ClientList
	PaneTTYs map[string]bool      // as PaneTTYs
}

// Look reads the sessions, the attached clients and the panes' terminals
// with one tmux call. Each line is tagged with the list it belongs to.
func Look() State {
	out, err := run("list-sessions", "-F", "s "+sessionFormat, ";",
		"list-clients", "-F", "c "+clientFormat, ";",
		"list-panes", "-a", "-F", "p #{pane_tty}")
	st := parseState(out, err == nil)
	st.Failed = err != nil && !noServer(err)
	return st
}

func parseState(out string, running bool) State {
	st := State{Running: running, Activity: map[string]time.Time{}, PaneTTYs: map[string]bool{}}
	if !running {
		return st
	}
	for _, l := range strings.Split(out, "\n") {
		if len(l) < 2 || l[1] != ' ' {
			continue
		}
		switch body := l[2:]; l[0] {
		case 's':
			addSession(st.Activity, body)
		case 'c':
			if c, ok := parseClient(body); ok {
				st.Clients = append(st.Clients, c)
			}
		case 'p':
			if body != "" {
				st.PaneTTYs[body] = true
			}
		}
	}
	sortClients(st.Clients)
	return st
}

// SessionTTYs maps each session on our server to its pane's terminal.
func SessionTTYs() map[string]string {
	out, _ := run("list-panes", "-a", "-F", "#{session_name} #{pane_tty}")
	ttys := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		if name, tty, ok := strings.Cut(l, " "); ok && tty != "" {
			ttys[name] = tty
		}
	}
	return ttys
}

// ServerRunning reports whether our tmux server is up. (It exits by itself
// once its last session ends.)
func ServerRunning() bool {
	_, err := run("list-sessions", "-F", "#{session_name}")
	return err == nil
}

// Client is one terminal attached to a session.
type Client struct {
	Session  string
	TTY      string // e.g. /dev/ttys012
	Activity int64  // unix time of the last input/output
	Focused  bool   // the terminal reported focus (needs focus-events on)
}

// ClientList returns every attached client, most recently active first.
func ClientList() []Client {
	// Space-separated: without a UTF-8 locale (launchd) tmux turns tabs into "_".
	// None of these fields can contain a space.
	out, err := run("list-clients", "-F", clientFormat)
	if err != nil {
		return nil
	}
	var cs []Client
	for _, l := range strings.Split(out, "\n") {
		if c, ok := parseClient(l); ok {
			cs = append(cs, c)
		}
	}
	sortClients(cs)
	return cs
}

const clientFormat = "#{session_name} #{client_tty} #{client_activity} #{client_flags}"

func parseClient(l string) (Client, bool) {
	f := strings.Fields(l)
	if len(f) != 4 {
		return Client{}, false
	}
	act, _ := strconv.ParseInt(f[2], 10, 64)
	return Client{Session: f[0], TTY: f[1], Activity: act, Focused: strings.Contains(","+f[3]+",", ",focused,")}, true
}

func sortClients(cs []Client) {
	sort.SliceStable(cs, func(i, j int) bool { return cs[i].Activity > cs[j].Activity })
}

// SwitchClient makes the terminal on tty show another session.
func SwitchClient(tty, session string) error {
	if _, err := run("switch-client", "-c", tty, "-t", Exact(session)); err != nil {
		return describe(err)
	}
	return nil
}

// SendKeys types keys into the session; literal text is sent with -l.
func SendKeys(name string, literal string, keys ...string) error {
	if literal != "" {
		if _, err := run("send-keys", "-t", ExactPane(name), "-l", literal); err != nil {
			return describe(err)
		}
	}
	if len(keys) > 0 {
		if _, err := run(append([]string{"send-keys", "-t", ExactPane(name)}, keys...)...); err != nil {
			return describe(err)
		}
	}
	return nil
}

// Paste types text into the session as one paste: bracketed when the
// program in it asked for that (Claude Code, Codex and zsh do), so the
// newlines in it are part of the text and don't submit it early. Newlines go
// as LF, not as Enter.
func Paste(name, text string) error {
	if name == "" {
		return errors.New("no session to paste into") // tmux would pick its current one
	}
	buf := "agentsdeck-" + name
	if _, err := run("set-buffer", "-b", buf, "--", text); err != nil {
		return describe(err)
	}
	if _, err := run("paste-buffer", "-p", "-r", "-d", "-b", buf, "-t", ExactPane(name)); err != nil {
		_, _ = run("delete-buffer", "-b", buf)
		return describe(err)
	}
	return nil
}

// Capture returns the visible pane text plus `back` lines of history.
func Capture(name string, back int) string {
	out, _ := run("capture-pane", "-p", "-J", "-t", ExactPane(name), "-S", "-"+itoa(back))
	return out
}

// PanePID is the process running in the session's pane (0 when unknown).
func PanePID(name string) int {
	out, err := run("list-panes", "-t", ExactPane(name), "-F", "#{pane_pid}")
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(strings.SplitN(out, "\n", 2)[0]))
	return pid
}

func Kill(name string) error { _, err := run("kill-session", "-t", Exact(name)); return err }

// AttachArgv is the command a terminal runs to show the session. Its target
// starts with "=": quote it before a shell reads it (zsh expands =word).
func AttachArgv(name string) []string {
	guard()
	return []string{Bin, "-L", Socket, "attach-session", "-t", Exact(name)}
}

func itoa(n int) string {
	if n <= 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
