// agentctl runs and controls the agents deck service.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	rule "github.com/brushknight/agents-deck/backend/internal/domain/attach"
	"github.com/brushknight/agents-deck/backend/internal/domain/hats"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/results"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/configfile"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/daemon"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/local"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/proc"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/sim"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
)

// version is stamped by release builds: -ldflags "-X main.version=<tag>".
var version = "dev"

const usage = `agentctl: runs and controls agents deck

Agents

  agentctl new [dir] [-t title] [-c claude|codex|gemini|shell] [-a account] [-d]
                                 start an agent (dir defaults to .) and attach (-d: don't)
  agentctl new [dir] -p <project> [--on <machine>]
  agentctl new <dir> --on <machine>
                                 start it in a project's folder (dir picks one of them), or on
                                 another machine of the workspace (dir: a full path there). With
                                 no --on, a project's agent starts where the workspace's rules say
                                 (agentctl machines start-on), and it says why
  agentctl restart <agent>... [--force] [--dry-run] | --all-idle [--dry-run]
                                 restart agents on their own conversation (claude --resume), so their
                                 connectors and tools load again; idle ones only unless --force. It
                                 never starts a new conversation
                                 (another machine's agent, <id>@<tag>, restarts on its machine)
  agentctl handover <agent> [--folder <path>] [--account <name>] [--force] [--yes]
                                 move another machine's Claude agent here: its conversation comes
                                 over the link, the folder here fast-forwards to its branch and
                                 commit with git, and it resumes here. Its work must be pushed
                                 (--force leaves unpushed work behind); the folder is its project's
                                 here unless given. Without --yes it only prints the plan (the folder
                                 here, the conversation's size, its work) and anything that stops the
                                 move, and changes nothing: run it again with --yes to move it.
                                 Flags go before or after the agent.
                                 Not to be confused with handoff (another Claude account)
  agentctl resume <agent or session>... [-d] [--force]
                                 bring an agent back and open it: lost with the tmux server
                                 (restored), ended (resumed), a Claude session not on the deck
                                 (started), or still running (just opened). -d: don't open it;
                                 with several names, none is opened
  agentctl restore <agent>...    the same as resume
  agentctl restore [--all|-y]    bring back everything lost with the tmux server (crash, reboot);
                                 lists it first, asks before more than 5
  agentctl handoff <agent> <account>
                                 continue a Claude session in another account (out of usage).
                                 Not to be confused with handover (an agent from another machine)

Everything else

  agentctl hats                  the hats agents wear (one per working folder)
  agentctl accounts              the Claude accounts agents run in (account add|default|rm)
  agentctl set hat <agent|folder> <shape> [colour] | auto
  agentctl live                  Claude sessions started by hand in other terminals
  agentctl add <session>         put one of them on the deck (watched)
  agentctl reopen                iTerm tabs for every agent no terminal shows (after a crash)
  agentctl attach [--view] <agent>
                                 show an agent in this terminal (detach: ctrl-q); one that isn't
                                 running is brought back first (it asks). One on another machine
                                 comes over the node link; --view: watch only, nothing typed reaches it
  agentctl ls [--sort active] [--on <machine>]
                                 list agents (ACTIVE: its latest message sent or received);
                                 --sort active: most recently active first; --on: one machine's
  agentctl rm <agent>            stop and forget an agent
  agentctl result <agent> [--diff | --get <path> [-o <file>]]
                                 what an agent left, on any machine: its branch, changed files,
                                 last answer and links; --diff its changes; --get copies a file
                                 from its folder here
  agentctl move <agent> <n>      put an agent at position n (1 = first tile; free spots ok)
  agentctl sessions [words] [-n N]
                                 look up Claude sessions (any, not just agentctl's) by id/title/folder/prompt

  <agent> is an id, an id's start, a name (any case), or a part of a name that only one
  agent has; resume also takes Claude sessions by id or name. When several match, agentctl
  lists them and asks for the id. Tab completes names and ids (see completion zsh).

  agentctl sim start --root DIR --slots N [--speed X] [--patience S]
                                 simulated Claudes working in real projects under DIR (for demos)
  agentctl sim stop              remove all simulated agents
  agentctl web                   open the dashboard in the browser
  agentctl web --end-sessions    log every browser out of the dashboard
  agentctl pair <name> [--scope view|act|admin] [--bundle FILE]
                                 pair a device: a one-time code it trades for its own certificate,
                                 or (--bundle) a key and certificate to copy to it over SSH
  agentctl mcp token create <name> [--scope view|act|admin] | token list | token revoke <name>
                                 MCP tokens: let an agent (Claude Code) run the deck's agents
  agentctl mcp [--token T]       the MCP server over stdio, for an MCP client (token from
                                 AGENTSDECK_MCP_TOKEN); see docs/mcp.md
  agentctl devices [revoke|approve|remove <name> | scope <name> <scope>]
                                 paired devices and serial boards; cut one off, approve a board
  agentctl link [ports | add <port> [--baud N] | rm <port>]
                                 Deck Link boards: status (USB or Wi-Fi), find ports, register one
  agentctl link wifi <board> --ssid NAME [--password PW] | --forget
                                 give a board on USB its Wi-Fi network (asks for the password; never
                                 stored on this computer); from then on it connects over Wi-Fi when not on USB
  agentctl link pair <board>     a new Wi-Fi certificate for a board (it pairs again over USB)
  agentctl link update <board> --image FILE --board B --version V
                                 put an app image from this computer on a board on Wi-Fi (it goes back
                                 to its old firmware if the new one doesn't reach the deck)
  agentctl link sim [--id ID] [--fields tile,card,prompt,numbers] [--json]
                                 be a board without hardware (type commands: answer, focus, …)
  agentctl link check <port> [--baud N] [--seconds N]
                                 test a board's firmware against a demo deck (stop the daemon's use: link rm)
  agentctl flash <port> <image.bin> [--offset 0x0] [--probe]
                                 write a firmware image to an ESP32-S3 board over USB
  agentctl flash --board <board> [--version v] [--local] <port>
                                 the service downloads, checks and writes the board's firmware
                                 (--local: the build made on this computer)
  agentctl ports [register|identify|forget <port>]
                                 USB ports and what is on them (listed without opening them)
  agentctl devices rename <name> <new name> | update <name> [--local]
                                 a board's name in Settings; update its firmware (the newest, a
                                 release's or one built on this computer)
  agentctl devices reset [--yes]  start the deck's certificates over (a lost CA key): network
                                 devices pair again, boards get new ones on USB
  agentctl devices uplink <name> auto|wifi|ble
                                 how a board reaches this computer when it can do several
  agentctl bluetooth [scan | ls | add <name>]
                                 boards over Bluetooth: find one nearby, add it with the code on its screen
  agentctl system                what the service is doing (boards, new ports, updates)
  agentctl cpu [--top]           how much CPU the service and its helpers use, the whole machine
                                 and the CPU guard's limit; --top: who uses it (each agent with its
                                 biggest programs, the deck, other programs)
  agentctl cpu limit <60-95> [--for 3h] | schedule
                                 the CPU guard's limit for now: until the schedule's next change
                                 (or for the time given); schedule: back to the schedule
  agentctl cpu schedule          the week's schedule for the CPU guard's limit
  agentctl settings [<key> <value>]
                                 start-at-login, notifications, sound, restore, updates, network
  agentctl diagnostics           a report to send when something's wrong (no names or folders)
  agentctl update [--check]      look for a new release, and install it
  agentctl firmware ls           the boards and firmware in the latest release, and builds made here
  agentctl firmware add <folder or files>
                                 keep firmware built on this computer (the release script's
                                 agents-deck-<board>-<version>.bin, .app.bin, .manifest.json): a board
                                 that runs an older version installs it with one click
  agentctl firmware rm <board> [<version>]
                                 remove builds made on this computer
  agentctl serve [--demo [--fixture FILE]] [--log FILE]
                                 run the service (normally started at login, see install)
  agentctl install               start the service at login (launchd, systemd, Windows startup) and now
  agentctl uninstall             stop the service and no longer start it at login
  agentctl status [--json]       is the service running, does it start at login, where are its files
  agentctl doctor                is this computer ready to run agents: shell, tmux, tools, service,
                                 linger (Linux), network; says how to fix what's missing
  agentctl machines [invite | join <address> <code> | remove <name> | resolve <name> --ca <fp> |
                    leave | waiting | cancel <key> | start-on | view-password]
                                 the machines of a multi-node workspace: list them, make a one-time
                                 join code, join another machine's workspace, take one out, keep one
                                 CA for a disputed name, leave, see or cancel calls waiting for a
                                 machine out of reach, say where new agents of a project start,
                                 set the password the other machines need to view this one
  agentctl telegram [--bridge <id>] [setup | chats | link <agent> [--chat <c>] | unlink [--chat <c>] |
                    answers telegram|mirror --chat <c> | approve [--chat <c>] [--yes] | deny [--chat <c>] |
                    ack [<alert>] | drop [--chat <c>] | forget --chat <c> | pair | user <id> | off]
                                 Telegram bridges: what you send or forward to a bot, in your private
                                 chat or a linked group, goes to that chat's agent as one prompt;
                                 setup stores the bot token and pairs you; a new chat waits until
                                 you approve it here
  agentctl set term iterm|tmux|window
  agentctl set mouse tmux|native
                                 how focus shows an agent (default iterm); applies immediately
  agentctl get [key]             show settings
  agentctl completion zsh        tab completion (add to ~/.zshrc: source <(agentctl completion zsh))
  agentctl hook                  (internal) Claude Code hook entry point
`

func main() {
	if len(os.Args) < 2 {
		fmt.Print(usage)
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	if !noHelpCheck[cmd] && wantsHelp(args) { // before anything reads config or acts
		fmt.Print(helpForArgs(cmd, args))
		return
	}
	versionQuiet = quietVersion[cmd]
	if cmd != "hook" && cmd != "statusline" { // they never touch tmux, and run on every Claude event
		cfg := startConfig()
		if err := brokenConfigStop(cfg); err != nil && !reportsOnly[cmd] {
			if cmd != "__complete" && cmd != "open-link" { // silent ones stay silent
				fmt.Fprintln(os.Stderr, "agentctl:", err)
			}
			os.Exit(1)
		}
		name := cfg.TmuxSocket
		if v := os.Getenv("AGENTSTERM_TMUX_SOCKET"); v != "" {
			name = v // a test instance can set it without a config.json
		}
		if err := tmux.SetSocket(name); err != nil {
			fmt.Fprintln(os.Stderr, "agentctl:", err)
			os.Exit(1)
		}
	}
	if err := platformSupports(cmd); err != nil {
		fmt.Fprintln(os.Stderr, "agentctl:", err)
		os.Exit(1)
	}
	var err error
	switch cmd {
	case "hook":
		hook() // never fails, never prints
		return
	case "statusline":
		os.Exit(statusline()) // prints only what the status line it chains prints
	case "serve":
		err = serve(args)
	case "new":
		err = newAgent(args)
	case "attach", "a":
		err = attach(args)
	case "reopen":
		err = reopen()
	case "restore":
		err = bringBack("restore", args)
	case "accounts", "account":
		err = accountsCmd(args)
	case "handoff":
		err = handoff(args)
	case "hats":
		err = hatsCmd()
	case "live":
		err = liveCmd()
	case "add":
		err = addCmd(args)
	case "ls", "list":
		err = list(args)
	case "rm":
		err = remove(args)
	case "result", "results":
		err = resultCmd(args)
	case "move", "mv":
		err = move(args)
	case "resume", "continue":
		err = bringBack("resume", args)
	case "handover":
		err = handoverCmd(args)
	case "restart":
		err = restartCmd(args)
	case "sessions", "s":
		err = sessionsCmd(args)
	case "sim":
		err = simCmd(args)
	case "completion":
		err = completionCmd(args)
	case "set":
		err = setCmd(args)
	case "get":
		err = getCmd(args)
	case "__complete":
		completeCmd(args) // silent: used by shell completion
		return
	case "open-link":
		openLink(args) // silent: run by a click in an agent terminal
		return
	case "sim-agent":
		err = simAgent(args)
	case "web":
		err = openWeb(args)
	case "pair":
		err = pair(args)
	case "mcp":
		err = mcpCmd(args)
	case "devices":
		err = devicesCmd(args)
	case "bluetooth", "ble":
		err = bluetoothCmd(args) // bluetooth.go
	case "link":
		err = linkCmd(args)
	case "flash":
		err = flashCmd(args)
	case "install":
		if err = noArgs(cmd, args); err == nil {
			err = install()
		}
	case "uninstall":
		if err = noArgs(cmd, args); err == nil {
			err = uninstall()
		}
	case "status":
		err = status(args)
	case "doctor":
		err = doctor(args)
	case "machines", "machine":
		err = machinesCmd(args)
	case "telegram":
		err = telegramCmd(args)
	case "release-key":
		err = releaseKeyCmd(args)
	case "update":
		err = updateCmd(args)
	case "firmware":
		err = firmwareCmd(args)
	case "system":
		err = systemCmd(args)
	case "settings":
		err = settingsCmd(args)
	case "ports":
		err = portsCmd(args)
	case "diagnostics":
		err = diagnosticsCmd(args)
	case "cpu":
		err = cpuCmd(args)
	case "version", "--version":
		fmt.Println(version)
	case "help", "-h", "-help", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "agentctl:", err)
		os.Exit(1)
	}
}

// ---- hook -------------------------------------------------------------------

// hook forwards a Claude Code hook payload to the daemon. It must stay fast,
// print nothing (stdout from some hooks is fed back to Claude) and always exit 0.
func hook() {
	id := os.Getenv("AGENTSTERM_ID")
	if id == "" {
		return
	}
	body, _ := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
	c := unixClient(2 * time.Second)
	resp, err := c.Post("http://agentd/hook?agent="+id, "application/json", bytes.NewReader(body))
	if err == nil {
		resp.Body.Close()
	}
}

// ---- client helpers ------------------------------------------------------------

func unixClient(timeout time.Duration) *http.Client {
	// An explicit AGENTSTERM_HOME wins over the socket inherited from an agent shell.
	sock := os.Getenv("AGENTSTERM_SOCK")
	if sock == "" || os.Getenv("AGENTSTERM_HOME") != "" {
		sock = paths.FindSocket()
	}
	return &http.Client{Timeout: timeout, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		},
	}}
}

func call(method, path string, in, out any) error {
	return callTimeout(method, path, in, out, 10*time.Second)
}

// callTimeout is call for requests that may take longer than usual.
func callTimeout(method, path string, in, out any, timeout time.Duration) error {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, "http://agentd"+path, body)
	req.Header.Set("Content-Type", "application/json")
	resp, err := unixClient(timeout).Do(req)
	if err != nil {
		return callErr(err, timeout)
	}
	defer resp.Body.Close()
	noteVersion(resp.Header.Get(local.VersionHeader))
	if resp.StatusCode >= 300 {
		var e struct{ Error string }
		_ = json.NewDecoder(resp.Body).Decode(&e)
		return &statusError{code: resp.StatusCode, msg: e.Error}
	}
	if out != nil && resp.StatusCode != http.StatusNoContent {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// statusError is the service's answer to a request it refused: its message,
// and the HTTP status for callers that tell refusals apart.
type statusError struct {
	code int
	msg  string
}

func (e *statusError) Error() string { return e.msg }

// errUnreachable: the service's socket is there but the request failed on
// the way (it closed the connection, e.g. while restarting).
var errUnreachable = errors.New("couldn't reach the service")

// callErr says why a request to the service didn't get an answer: it isn't
// running (no socket, or nobody listening), it took longer than timeout (it
// may still be doing it), or something else broke on the way.
// wsaeConnRefused is WSAECONNREFUSED: on Windows, nothing listens on the
// socket (syscall.ECONNREFUSED there is a made-up number that never matches).
const wsaeConnRefused = 10061

func callErr(err error, timeout time.Duration) error {
	var ne net.Error
	var errno syscall.Errno
	switch {
	case errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT) || errors.Is(err, os.ErrNotExist),
		errors.As(err, &errno) && errno == wsaeConnRefused:
		return errNotRunning
	case errors.As(err, &ne) && ne.Timeout() || errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("the service didn't answer within %s; it may still be doing it: check with agentctl ls", timeout.Round(time.Second))
	}
	return fmt.Errorf("%w: %v", errUnreachable, err)
}

func state() (model.State, error) {
	var s model.State
	return s, call("GET", "/v1/state", nil, &s)
}

// ---- commands ------------------------------------------------------------------

func newAgent(args []string) error {
	fs := flag.NewFlagSet("new", flag.ExitOnError)
	title := fs.String("t", "", "title (default: folder name)")
	tool := fs.String("c", "claude", "tool: claude, codex, gemini, shell")
	account := fs.String("a", "", "Claude account (default: the default account)")
	detached := fs.Bool("d", false, "don't attach")
	proj := fs.String("p", "", "start it in this project (its name or id)")
	on := fs.String("on", "", "start it on this machine of the workspace (its name or tag)")
	_ = fs.Parse(reorder(args, map[string]bool{"-t": true, "-c": true, "-a": true, "-p": true, "-on": true, "--on": true}))
	if *proj != "" || *on != "" {
		toolSet := false
		fs.Visit(func(f *flag.Flag) { toolSet = toolSet || f.Name == "c" })
		if !toolSet {
			*tool = "" // the project's, or claude
		}
		return startVia(fs.Arg(0), *proj, *on, *title, *tool, *account, *detached)
	}
	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	var res struct{ ID string }
	if err := call("POST", "/local/agents", map[string]string{"dir": abs, "title": *title, "tool": *tool, "account": *account}, &res); err != nil {
		return err
	}
	if *detached {
		fmt.Println(res.ID)
		return nil
	}
	return attach([]string{res.ID})
}

// startVia is `agentctl new` with a project (-p) or a machine (--on):
// POST /v1/agents, which starts it here, or on the machine named, or on a
// machine where the project has a folder. dir is a folder on that
// machine; here, it is read from this terminal's folder. An agent on
// another machine isn't attached: this terminal can't show it.
func startVia(dir, proj, on, title, tool, account string, detached bool) error {
	folder := dir
	if dir != "" && on == "" {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return err
		}
		folder = abs
	}
	if proj == "" && !filepath.IsAbs(folder) {
		return fmt.Errorf("give the folder's full path on %s: agentctl new <folder> --on %s", on, on)
	}
	var res struct {
		ID, Machine, Folder, Why string
		Prompted                 bool
	}
	body := map[string]string{"project": proj, "folder": folder, "title": title, "tool": tool, "account": account, "machine": on}
	if err := callTimeout("POST", "/v1/agents", body, &res, resumeTimeout); err != nil {
		return err
	}
	why := ""
	if res.Why != "" { // where a project's new agent starts, when no machine was named
		why = " (" + printable(oneLine(res.Why)) + ")"
	}
	if res.Machine != "" {
		fmt.Printf("started %s on %s in %s%s\n", res.ID, res.Machine, res.Folder, why)
		if !detached {
			fmt.Printf("it runs on %s: show it here with agentctl attach %s\n", res.Machine, res.ID)
		}
		return nil
	}
	if why != "" {
		fmt.Fprintf(os.Stderr, "starting %s here in %s%s\n", res.ID, res.Folder, why)
	}
	if detached {
		fmt.Println(res.ID)
		return nil
	}
	return attach([]string{res.ID})
}

// reorder lets flags follow the positional dir (`agentctl new . -t x`).
func reorder(args []string, takesValue map[string]bool) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		if strings.HasPrefix(args[i], "-") {
			flags = append(flags, args[i])
			if takesValue[args[i]] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		} else {
			pos = append(pos, args[i])
		}
	}
	return append(flags, pos...)
}

func attach(args []string) error {
	view := false
	var refs []string
	for _, a := range args {
		switch a {
		case "--view", "-r":
			view = true
		default:
			refs = append(refs, a)
		}
	}
	if len(refs) != 1 {
		return errors.New("usage: agentctl attach [--view] <agent>   (an id, or its name or part of it; --view: watch, nothing typed reaches it)")
	}
	a, err := resolve(refs[0], "attach")
	if err != nil {
		return err
	}
	if a.Lost || a.Status == model.Exited {
		// Not running: offer to bring it back (it starts a process, so ask).
		t := agentTarget(a)
		if !stdinIsTerminal() {
			return fmt.Errorf("%s is %s: bring it back with agentctl resume %s", listName(a.Title), t.stateLong(), a.ID)
		}
		if !confirm(fmt.Sprintf("%s is %s. Bring it back and open it? [Y/n] ", listName(a.Title), t.stateLong()), true) {
			return nil
		}
		return bringBackTargets([]target{t}, bringOpts{})
	}
	if a.Machine != "" && strings.Contains(a.ID, "@") {
		return attachRemote(a, view) // over the node link
	}
	if view {
		return errors.New("--view is for an agent of another machine: here, agentctl attach shows it as it is")
	}
	return attachTmux(a)
}

// attachTmux shows a running agent in this terminal.
func attachTmux(a model.Agent) error {
	if a.External {
		app := a.App
		if app == "" {
			app = "the " + a.Tool + " app"
		}
		return fmt.Errorf("%s runs in %s: open it there (agentctl can't attach to it)", listName(a.Title), app)
	}
	argv := tmux.AttachArgv("a-" + a.ID)
	if os.Getenv("TMUX") != "" {
		// Inside tmux already: open in a new window of the outer tmux instead of nesting.
		// The outer tmux runs it through a shell: quote each word.
		q := make([]string, len(argv))
		for i, w := range argv {
			q[i] = "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
		}
		return exec.Command("tmux", "new-window", "-n", a.Title, strings.Join(q, " ")).Run()
	}
	return syscall.Exec(argv[0], argv, os.Environ())
}

func hatName(s string) string {
	return strings.ToLower(strings.NewReplacer("-", " ", "_", " ").Replace(s))
}

// setHat: agentctl set hat <agent|folder> <shape> [colour] | auto
func setHat(args []string) error {
	if len(args) < 2 || len(args) > 3 {
		return fmt.Errorf("usage: agentctl set hat <agent|folder> <shape> [colour]   or   agentctl set hat <agent|folder> auto\nshapes: %s, none\ncolours: %s",
			strings.Join(hats.Shapes, ", "), strings.Join(hats.Colors, ", "))
	}
	body := map[string]any{}
	if args[1] == "auto" {
		body["auto"] = true
	} else {
		shape, color := hatName(args[1]), ""
		if len(args) == 3 {
			color = strings.ToLower(args[2])
		}
		if err := hats.Validate(shape, color); err != nil {
			return err
		}
		body["shape"], body["color"] = shape, color
	}
	target := args[0]
	if st, err := os.Stat(target); err == nil && st.IsDir() {
		abs, _ := filepath.Abs(target)
		body["folder"] = abs
		if err := call("POST", "/v1/hats", body, nil); err != nil {
			return err
		}
		fmt.Printf("%s → %s\n", tildePath(abs), hatLabel(body))
		return nil
	}
	a, err := resolve(target, "set hat")
	if err != nil {
		return fmt.Errorf("%v (give an agent id or title, or a folder)", err)
	}
	if err := call("POST", "/v1/agents/"+a.ID+"/hat", body, nil); err != nil {
		return err
	}
	fmt.Printf("%s (%s) → %s\n", a.Title, tildePath(a.Cwd), hatLabel(body))
	return nil
}

func hatLabel(body map[string]any) string {
	if body["auto"] == true {
		return "automatic hat"
	}
	l := fmt.Sprint(body["shape"])
	if c, _ := body["color"].(string); c != "" {
		l += " · " + c
	}
	return l
}

func tildePath(p string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, home+"/") {
		return "~" + p[len(home):]
	}
	return p
}

// hatsCmd lists the hats, the colours, and who wears what.
func hatsCmd() error {
	var res struct {
		Shapes, Colors []string
		Overrides      map[string]hats.Override
	}
	if err := call("GET", "/v1/hats", nil, &res); err != nil {
		return err
	}
	s, err := state()
	if err != nil {
		return err
	}
	fmt.Printf("shapes:  %s, none\ncolours: %s\n\n", strings.Join(res.Shapes, ", "), strings.Join(res.Colors, ", "))
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tTITLE\tHAT\tFOLDER")
	for _, a := range s.Agents {
		h := "none"
		if a.Hat != nil {
			h = a.Hat.Shape + " · " + a.Hat.Color
			if a.Hat.Auto {
				h += " (auto)"
			}
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", a.ID, a.Title, h, tildePath(a.Cwd))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if len(res.Overrides) > 0 {
		fmt.Println("\nchosen by hand:")
		folders := make([]string, 0, len(res.Overrides))
		for f := range res.Overrides {
			folders = append(folders, f)
		}
		sort.Strings(folders)
		for _, f := range folders {
			o := res.Overrides[f]
			fmt.Printf("  %s → %s\n", tildePath(f), strings.TrimSuffix(o.Shape+" · "+o.Color, " · "))
		}
	}
	fmt.Println("\nchange one: agentctl set hat <agent|folder> <shape> [colour]  ·  back to automatic: agentctl set hat <agent|folder> auto")
	return nil
}

// liveCmd lists Claude sessions started by hand in other terminals.
func liveCmd() error {
	var res struct {
		Sessions []struct {
			SessionID, Title, Folder string
			OnBoard, Background      bool
		}
	}
	if err := call("GET", "/v1/live", nil, &res); err != nil {
		return err
	}
	if len(res.Sessions) == 0 {
		fmt.Println("no other Claude sessions running in your terminals")
		return nil
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "SESSION\tTITLE\tFOLDER\tKIND\tDECK")
	for _, s := range res.Sessions {
		deck := "-"
		if s.OnBoard {
			deck = "on the deck"
		}
		kind := "terminal"
		if s.Background {
			kind = "background"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", s.SessionID[:8], s.Title, s.Folder, kind, deck)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Println("\nput one on the deck: agentctl add <session>")
	return nil
}

func addCmd(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: agentctl add <session id or prefix>   (see agentctl live)")
	}
	if err := call("POST", "/v1/live/"+url.PathEscape(args[0])+"/add", nil, nil); err != nil {
		return err
	}
	fmt.Println("on the deck · watched: status, context and cost; answer it in its own terminal")
	return nil
}

// reopen opens an iTerm tab for every live agent that no terminal shows, e.g.
// after iTerm quit or crashed (the agents kept running in tmux).
func reopen() error {
	s, err := state()
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace
	var script strings.Builder
	script.WriteString("tell application \"iTerm2\"\n  activate\n  if (count of windows) = 0 then create window with default profile\n  tell current window\n")
	n := 0
	for _, a := range s.Agents {
		if a.Attached || a.External || a.Status == model.Exited || !model.ValidID(a.ID) {
			continue // an id that isn't a deck id never goes into a command
		}
		title := printable(oneLine(a.Title))
		cmd := fmt.Sprintf("'%s' attach %s", strings.ReplaceAll(self, "'", ""), a.ID)
		fmt.Fprintf(&script, "    set t to (create tab with default profile command \"%s\")\n", esc(cmd))
		fmt.Fprintf(&script, "    set name of current session of t to \"%s\"\n", esc(title))
		fmt.Printf("%s  %s\n", a.ID, title)
		n++
	}
	if n == 0 {
		fmt.Println("every agent already has a terminal")
		return nil
	}
	script.WriteString("  end tell\nend tell\n")
	if out, err := exec.Command("osascript", "-e", script.String()).CombinedOutput(); err != nil {
		return fmt.Errorf("iTerm: %v: %s", err, strings.TrimSpace(string(out)))
	}
	fmt.Printf("opened %d tab(s) in iTerm\n", n)
	return nil
}

func list(args []string) error {
	fs := flag.NewFlagSet("ls", flag.ContinueOnError)
	sortBy := fs.String("sort", "position", "order: position (as on the deck) or active (most recently active first)")
	on := fs.String("on", "", "only the agents of this machine (multi-node)")
	if err := fs.Parse(reorder(args, map[string]bool{"--sort": true, "-sort": true, "--on": true, "-on": true})); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("agentctl ls takes no names: %q (try agentctl ls --sort active)", fs.Arg(0))
	}
	s, err := state()
	if err != nil {
		return err
	}
	if *on != "" {
		kept := s.Agents[:0]
		for _, a := range s.Agents {
			if a.Machine == *on {
				kept = append(kept, a)
			}
		}
		if len(kept) == 0 {
			return fmt.Errorf("no agents on %q: agentctl machines lists the machines", *on)
		}
		s.Agents = kept
	}
	switch *sortBy {
	case "position", "slot":
	case "active":
		sort.SliceStable(s.Agents, func(i, j int) bool { return s.Agents[i].LastActive.After(s.Agents[j].LastActive) })
	default:
		return fmt.Errorf("--sort %s: use position or active", *sortBy)
	}
	if len(s.Agents) == 0 {
		fmt.Println("no agents — start one with `agentctl new`")
		return nil
	}
	// One row per agent, like `docker ps`: the id, the name and the status
	// first, always in the same columns; what a waiting agent asks goes last
	// so it never pushes the other columns around.
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 3, ' ', 0)
	acctCol, waitCol, machineCol := false, false, false
	for _, a := range s.Agents {
		acctCol = acctCol || a.Account != nil
		waitCol = waitCol || a.Waiting != nil
		machineCol = machineCol || a.Machine != "" // set once another machine has joined
	}
	head := []string{"ID", "NAME", "STATUS", "ACTIVE", "CONTEXT", "COST", "FOLDER"}
	if machineCol {
		head = append(head, "MACHINE")
	}
	if acctCol {
		head = append(head, "ACCOUNT")
	}
	if waitCol {
		head = append(head, "WAITING ON")
	}
	fmt.Fprintln(tw, strings.Join(head, "\t"))
	lost := 0
	for _, a := range s.Agents {
		ctx := "-"
		if a.Context.Window > 0 {
			ctx = fmt.Sprintf("%d%%", a.Context.Used*100/a.Context.Window)
		}
		st := string(a.Status)
		if a.MachineTag != "" && !a.Reachable { // another machine's agent, its machine out of reach
			st = node.AwayWord
		} else if a.Lost {
			st = "lost"
			lost++
		} else if !a.StatusSince.IsZero() && a.Status != model.Exited {
			st += " " + humanAgo(time.Since(a.StatusSince))
		}
		cost := fmt.Sprintf("$%.2f", a.CostUSD)
		if a.External {
			cost = "—" // Codex reports no prices
		}
		row := []string{a.ID, clip(listName(a.Title), 40), st, activeAgo(a.LastActive), ctx, cost, clip(a.Folder, 24)}
		if machineCol {
			row = append(row, a.Machine)
		}
		if acctCol {
			acct := ""
			if a.Account != nil {
				acct = a.Account.Name
			}
			row = append(row, acct)
		}
		if waitCol {
			w := ""
			if a.Waiting != nil {
				w = clip(oneLine(a.Waiting.Title), 60)
			}
			row = append(row, w)
		}
		for i := range row {
			row[i] = printable(row[i]) // ids, folders, machines and accounts can come from another machine
		}
		fmt.Fprintln(tw, strings.Join(row, "\t"))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if lost > 0 {
		fmt.Printf("\n%d agent(s) were lost with the tmux server · `agentctl restore` brings them back\n", lost)
	}
	return nil
}

// liveWindow: a transcript written this recently probably belongs to a Claude
// that is still open somewhere; resuming it would run two Claudes on one session.
const liveWindow = 2 * time.Minute

func sessionsCmd(args []string) error {
	fs := flag.NewFlagSet("sessions", flag.ExitOnError)
	n := fs.Int("n", 20, "how many to show (0 = all)")
	_ = fs.Parse(reorder(args, map[string]bool{"-n": true}))
	all, account, err := allSessions()
	if err != nil {
		return err
	}
	query := strings.Join(fs.Args(), " ")
	board := boardSessions()
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	acctCol := len(account) > 0
	if acctCol {
		fmt.Fprint(tw, "ACCOUNT\t")
	}
	fmt.Fprintln(tw, "ID\tWHEN\tTITLE\tFOLDER\tBRANCH\tLAST PROMPT")
	shown := 0
	for _, s := range all {
		if query != "" && !s.Match(query) {
			continue
		}
		if *n > 0 && shown == *n {
			break
		}
		when := ago(s.Modified)
		if a, ok := board[s.ID]; ok && a.Status != model.Exited {
			when = "● agent " + a.ID
		} else if time.Since(s.Modified) < liveWindow {
			when = "● open?"
		}
		if acctCol {
			fmt.Fprintf(tw, "%s\t", account[s.ID])
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", s.ID[:8], when, clip(s.Title(), 32),
			clip(shortHome(s.Cwd), 28), clip(s.Branch, 16), clip(s.LastPrompt, 48))
		shown++
	}
	if shown == 0 {
		if query != "" {
			fmt.Printf("no sessions match %q\n", query)
		} else {
			fmt.Println("no Claude sessions found in", accountDirs())
		}
		return nil
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "\ncontinue one with: agentctl resume <id or name>")
	return nil
}

// boardSessions maps Claude session ids to agents on the board (best effort).
func boardSessions() map[string]model.Agent {
	m := map[string]model.Agent{}
	var res []struct {
		SessionID string      `json:"sessionId"`
		Agent     model.Agent `json:"agent"`
	}
	if call("GET", "/local/agents", nil, &res) == nil {
		for _, r := range res {
			if r.SessionID != "" {
				m[r.SessionID] = r.Agent
			}
		}
	}
	return m
}

func shortHome(p string) string {
	home, _ := os.UserHomeDir()
	if home != "" && strings.HasPrefix(p, home) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "<1m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// listName is a title for one table cell: the name as it was set (with
// /rename it can hold any punctuation, quotes too), only kept on one line.
func listName(s string) string {
	s = rule.Clean(oneLine(s), 0) // a title can come from another machine: no escape sequences

	if s == "" {
		return "-"
	}
	return s
}

// printable is s without control characters or direction overrides (results.Shown): words that
// can come from another machine (a project's name) carry no escape
// sequence to this terminal.
func printable(s string) string { return results.Shown(s, 0, false) }

// printableWriter writes through w without control characters other than
// newline and tab (see printable): for output that carries what other
// machines say.
type printableWriter struct{ w io.Writer }

func (p printableWriter) Write(b []byte) (int, error) {
	if _, err := io.WriteString(p.w, results.Shown(string(b), 0, true)); err != nil {
		return 0, err
	}
	return len(b), nil
}

// oneLine joins a text's lines and runs of spaces.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func move(args []string) error {
	if len(args) != 2 {
		return errors.New("usage: agentctl move <id|title> <position>   (1 = first tile; free spots are fine)")
	}
	a, err := resolve(args[0], "move")
	if err != nil {
		return err
	}
	var pos int
	if _, err := fmt.Sscan(args[1], &pos); err != nil || pos < 1 || pos > store.MaxSlot+1 {
		return fmt.Errorf("position must be a number from 1 to %d", store.MaxSlot+1)
	}
	// Any position works, free or not; an agent already there swaps places.
	if err := call("POST", "/v1/agents/"+a.ID+"/move", map[string]int{"slot": pos - 1}, nil); err != nil {
		return err
	}
	fmt.Printf("%s → position %d\n", a.Title, pos)
	return nil
}

func remove(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: agentctl rm <id|title>")
	}
	a, err := resolve(args[0], "rm")
	if err != nil {
		return err
	}
	return call("POST", "/v1/agents/"+a.ID+"/dismiss", nil, nil)
}

func openWeb(args []string) error {
	fs := flag.NewFlagSet("web", flag.ExitOnError)
	end := fs.Bool("end-sessions", false, "log every browser out of the dashboard instead of opening it")
	_ = fs.Parse(args)
	if *end {
		var res struct{ Ended int }
		if err := call("POST", "/local/web-sessions/end", nil, &res); err != nil {
			return err
		}
		fmt.Printf("ended %d dashboard session(s): each browser logs in again with agentctl web\n", res.Ended)
		return nil
	}
	cfg := loadConfig()
	var res struct{ Code string }
	if err := call("POST", "/local/login-code", nil, &res); err != nil {
		return err
	}
	url := "http://" + cfg.LocalAddr + "/login?code=" + res.Code
	if err := openBrowser(url); err != nil {
		// No browser opener (e.g. headless Linux): print the link instead.
		fmt.Println("open this in your browser:", url)
	}
	return nil
}

// openBrowser opens url in the default browser (see proc.Open). The
// one-time login code expires quickly, so callers should mint it
// immediately before calling this.
func openBrowser(url string) error { return proc.Open(url) }

func pair(args []string) error {
	fs := flag.NewFlagSet("pair", flag.ExitOnError)
	scope := fs.String("scope", "act", "what the device may do: view, act or admin")
	bundle := fs.String("bundle", "", "write a key and certificate for the device to `FILE` (- for stdout) instead of a pairing code")
	var name string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		name, args = args[0], args[1:]
	}
	_ = fs.Parse(args)
	if name == "" && fs.NArg() > 0 {
		name = fs.Arg(0)
	}
	if name == "" {
		return errors.New("usage: agentctl pair <name> [--scope view|act|admin] [--bundle FILE]   e.g. agentctl pair desk-panel --bundle panel.json")
	}
	body := map[string]string{"name": name, "scope": *scope}
	if *bundle != "" {
		var b local.Bundle
		if err := call("POST", "/local/devices/provision", body, &b); err != nil {
			return err
		}
		out, _ := json.MarshalIndent(b, "", "  ")
		if *bundle == "-" {
			fmt.Println(string(out))
			return nil
		}
		if err := os.WriteFile(*bundle, append(out, '\n'), 0o600); err != nil {
			return err
		}
		fmt.Printf("paired %s (%s). Copy %s to the device, then delete it here: it holds the device's private key.\n", name, *scope, *bundle)
		return nil
	}
	var res struct{ Code, URL, CA, Expires string }
	if err := call("POST", "/local/devices/code", body, &res); err != nil {
		return err
	}
	out, _ := json.MarshalIndent(map[string]string{"url": res.URL, "ca": res.CA, "code": res.Code}, "", "  ")
	fmt.Printf("pairing code for %s (%s), valid 2 minutes, single use:\n%s\n", name, *scope, out)
	fmt.Println("the device makes its own key and sends a certificate request with this code to POST /v1/pair")
	return nil
}

func devicesCmd(args []string) error {
	if len(args) > 0 && (args[0] == "rename" || args[0] == "update") {
		return devicesAdminCmd(args) // admin_cli.go
	}
	if len(args) > 0 && args[0] == "reset" {
		return devicesReset(args[1:]) // devices_reset.go
	}
	if len(args) > 0 && args[0] == "uplink" {
		return devicesUplink(args) // bluetooth.go
	}
	if len(args) > 0 {
		action := args[0]
		switch {
		case action == "scope" && len(args) == 3:
			return call("POST", "/local/devices/"+args[1]+"/scope", map[string]string{"scope": args[2]}, nil)
		case action == "auto-approve":
			return devicesAutoApprove(args[1:])
		case (action == "revoke" || action == "approve" || action == "remove") && len(args) == 2:
			if err := call("POST", "/local/devices/"+args[1]+"/"+action, nil, nil); err != nil {
				return err
			}
			fmt.Printf("%s: %s\n", args[1], map[string]string{"revoke": "revoked", "approve": "approved", "remove": "removed"}[action])
			return nil
		}
		return errors.New("usage: agentctl devices [revoke|approve|remove <name> | scope <name> view|act|admin | auto-approve usb on|off [--scope view|act] | reset [--yes]]")
	}
	var res struct {
		Devices     []devices.Device
		CA, URL     string
		AutoApprove devices.AutoApprove
	}
	if err := call("GET", "/local/devices", nil, &res); err != nil {
		return err
	}
	fmt.Printf("listener %s · CA %s\n", res.URL, res.CA)
	fmt.Println(autoApproveLine(res.AutoApprove))
	fmt.Println()
	if len(res.Devices) == 0 {
		fmt.Println("no devices yet: agentctl pair <name>")
		return nil
	}
	// How each board is connected right now (USB, Wi-Fi), from the daemon's Deck Link sessions.
	var ls linkState
	_ = call("GET", "/local/link", nil, &ls)
	via := map[string][]string{}
	defWifi := map[string]string{}
	for _, b := range ls.Boards {
		if b.DefaultWifi != "" {
			defWifi[b.Board] = b.DefaultWifi
		}
		v := map[string]string{boardlink.OverSerial: "usb", boardlink.OverWifi: "wifi", boardlink.OverBLE: "bluetooth"}[b.Transport]
		if b.Transport == boardlink.OverWifi && b.Net != nil && b.Net.IP != "" {
			v += " " + b.Net.IP
			if b.Net.RSSI != 0 {
				v += fmt.Sprintf(" %d dBm", b.Net.RSSI)
			}
		}
		if b.Net != nil && b.Net.BLE != "" && b.Net.BLE != "not supported" {
			v += " (bluetooth " + b.Net.BLE
			if b.Net.Uplink != "" {
				v += ", uplink " + b.Net.Uplink
			}
			v += ")"
		}
		via[b.Board] = append(via[b.Board], v)
	}
	return printDevices(os.Stdout, res.Devices, via, defWifi)
}

// printDevices writes the devices table, and a warning under it for each
// device saved under a name the deck keeps for itself. via and defWifi:
// how each board is connected now, and its default network.
func printDevices(w io.Writer, list []devices.Device, via map[string][]string, defWifi map[string]string) error {
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tKIND\tSCOPE\tSTATE\tVIA\tLAST SEEN\tDETAIL")
	for _, d := range list {
		state := "active"
		switch {
		case d.Revoked:
			state = "revoked"
		case d.Kind == devices.Serial && !d.Approved:
			state = "waiting for approval"
		}
		seen := "never"
		if !d.LastSeen.IsZero() {
			seen = humanAgo(time.Since(d.LastSeen)) + " ago"
		}
		detail := ""
		if d.Kind == devices.Serial {
			detail = strings.TrimSpace(d.Type + " " + d.Firmware + " · " + d.BoardID)
			if d.CertSerial != "" {
				detail += " · Wi-Fi certificate"
			}
			if d.WifiOwn {
				detail += " · its own Wi-Fi network"
			}
			if dw := defWifi[d.Name]; dw != "" {
				detail += " · " + dw
			}
		}
		on := strings.Join(via[d.Name], ", ")
		if on == "" {
			on = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", d.Name, d.Kind, d.Scope, state, on, seen, detail)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	for _, line := range reservedWarnings(list) {
		fmt.Fprintln(w, line)
	}
	return nil
}

// reservedWarnings: a line for each device saved under a name the deck
// now keeps for itself.
func reservedWarnings(list []devices.Device) []string {
	var out []string
	for _, d := range list {
		if devices.Reserved(d.Name) {
			out = append(out, "warning: "+devices.ReservedWarning(d.Name))
		}
	}
	return out
}

func autoApproveLine(a devices.AutoApprove) string {
	if !a.USB {
		return "boards plugged in over USB: wait for agentctl devices approve (auto-approve usb off)"
	}
	return "boards plugged in over USB: approved automatically, scope " + string(a.Scope) + " (agentctl devices auto-approve usb off)"
}

// devicesAutoApprove: agentctl devices auto-approve usb on|off [--scope view|act].
func devicesAutoApprove(args []string) error {
	usage := errors.New("usage: agentctl devices auto-approve usb on|off [--scope view|act]")
	if len(args) < 2 || args[0] != "usb" || (args[1] != "on" && args[1] != "off") {
		return usage
	}
	fs := flag.NewFlagSet("devices auto-approve", flag.ExitOnError)
	scope := fs.String("scope", "", "the scope boards approved this way get: view or act (admin is given by hand)")
	_ = fs.Parse(args[2:])
	body := map[string]any{"usb": args[1] == "on"}
	if *scope != "" {
		body["scope"] = *scope
	}
	var res devices.AutoApprove
	if err := call("POST", "/local/devices/auto-approve", body, &res); err != nil {
		return err
	}
	fmt.Println(autoApproveLine(res))
	return nil
}

func humanAgo(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

func localHostName() string {
	if out, err := exec.Command("scutil", "--get", "LocalHostName").Output(); err == nil {
		if h := strings.TrimSpace(string(out)); h != "" {
			return h + ".local"
		}
	}
	h, _ := os.Hostname()
	return h
}

// ---- config & serve ---------------------------------------------------------------

type fileConfig struct {
	daemon.Config
	LocalAddr  string `json:"localAddr"`
	DeviceAddr string `json:"deviceAddr"` // "" disables the network listener (paired devices)
	Link       struct {
		Ports []boardlink.PortConfig `json:"ports"` // serial ports with Deck Link boards (agentctl link add)
	} `json:"link"`
	CPUGuard json.RawMessage `json:"cpuGuard"` // cpuguard.Setting, read with cpuguard.FromConfig
	// MachineName is this machine's name in a multi-node workspace (lowercase
	// letters, digits and dashes); the host name when empty.
	MachineName string `json:"machineName,omitempty"`
	// OnAway: when a machine is out of reach, "ask" (default: one machine.ask
	// event after node.AskAfter) or "nothing".
	OnAway string `json:"onAway,omitempty"`
	// LANAnnounce: false stops this deck announcing itself on the LAN
	// (mDNS); it still looks for its workspace's machines there. Not set:
	// on, when the device listener is on the network.
	LANAnnounce *bool `json:"lanAnnounce,omitempty"`

	// Broken: config.json is there but can't be read or doesn't parse. The
	// rest is then closedConfig, never what was half read from the file.
	Broken error `json:"-"`
}

// lanIPs are this computer's IPv4 addresses another machine can use: not
// loopback, and not link-local (169.254.x.x, which a computer gives itself
// when no network hands it an address). They go into invite's join lines,
// the hellos and the certificate's names.
func lanIPs() []string {
	addrs, _ := net.InterfaceAddrs()
	return usableIPs(addrs)
}

// usableIPs is lanIPs over the given interface addresses.
func usableIPs(addrs []net.Addr) []string {
	var ips []string
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLoopback() && !ipn.IP.IsLinkLocalUnicast() && ipn.IP.To4() != nil {
			ips = append(ips, ipn.IP.String())
		}
	}
	return ips
}

// startConfig reads config.json as this process starts. A broken file is
// broken for the life of the process: config.json's owner keeps the flag,
// so nothing reads half of it (the daemon's settings, accounts, hats, pets,
// the admin page) and nothing writes over it.
func startConfig() fileConfig {
	cfg := loadConfig()
	file := configfile.At(paths.Config())
	file.MarkBroken(cfg.Broken)
	file.SetCheck(func(b []byte) error { var c fileConfig; return json.Unmarshal(b, &c) }) // a file that breaks later
	daemon.ConfigBroken = func() bool { return configfile.At(paths.Config()).Broken() != nil }
	return cfg
}

// reportsOnly are the commands a test deck with a broken config.json still
// runs: they only say how things are (status and doctor print the problem
// line), or never touch tmux. serve refuses by itself, and logs why.
var reportsOnly = map[string]bool{"status": true, "doctor": true, "serve": true,
	"version": true, "--version": true, "help": true, "-h": true, "-help": true, "--help": true}

// loadConfig reads config.json. A missing file is the first run: the
// defaults. A file that is there but can't be read, doesn't parse or isn't
// a JSON object (empty and null too), and a link to a file that isn't
// there, never open more than the owner set: the deck starts closed
// (closedConfig), and the file stays as it is for the owner to fix. Once
// this process found it broken, it stays closed until it restarts, even if
// the file is fixed meanwhile.
func loadConfig() fileConfig {
	if why := configfile.At(paths.Config()).Broken(); why != nil {
		return closedConfig(why)
	}
	cfg := fileConfig{LocalAddr: "127.0.0.1:7340", DeviceAddr: ":7341"}
	b, err := os.ReadFile(paths.Config())
	if errors.Is(err, fs.ErrNotExist) {
		if _, lerr := os.Lstat(paths.Config()); lerr != nil {
			return cfg // no file at all: the first run
		}
		err = fmt.Errorf("it links to a file that isn't there")
	}
	if err == nil {
		if t := bytes.TrimSpace(b); len(t) == 0 || t[0] != '{' {
			err = errors.New("it isn't a JSON object")
		} else {
			err = json.Unmarshal(b, &cfg)
		}
	}
	if err != nil {
		return closedConfig(err)
	}
	return cfg
}

// closedConfig is what the deck runs on while config.json is broken: the
// dashboard on 127.0.0.1 and the unix socket only. No device listener (so
// no boards or phones over the network, and no other machines), and no
// watchers of other apps (Codex, Orca, herdr, cmux).
func closedConfig(err error) fileConfig {
	off := false
	cfg := fileConfig{LocalAddr: "127.0.0.1:7340", Broken: err}
	if a := testLocalAddr(); a != "" && paths.Separate() {
		cfg.LocalAddr = a // a test deck's own port, never the real deck's
	}
	cfg.Codex, cfg.Orca, cfg.Herdr, cfg.Cmux = &off, &off, &off, &off
	return cfg
}

// problem is the line that says what's wrong with config.json and what to
// do ("" when nothing is).
func (c fileConfig) problem() string {
	if c.Broken == nil {
		return ""
	}
	return fmt.Sprintf("config.json is broken (%v). Until it's fixed the deck starts closed: "+
		"no network listener for devices, no Codex, Orca, herdr or cmux watchers, every other setting at its default "+
		"and no changes to settings; agents on a tmux server the file names show as gone. "+
		"Telegram and boards linked over Bluetooth have their own files and keep running. "+
		"Fix %s, then restart the service.", c.Broken, paths.Config())
}

// brokenConfigStop refuses a test deck (its own data folder) whose
// config.json is broken: the file may have named a tmux server and a
// dashboard port of its own, and the defaults are the real deck's. It goes
// on only when AGENTSTERM_TMUX_SOCKET and AGENTSTERM_LOCAL_ADDR (on
// 127.0.0.1) name both. The deck in the default data folder goes on,
// closed: the defaults are its own anyway.
func brokenConfigStop(cfg fileConfig) error {
	if cfg.Broken == nil || !paths.Separate() {
		return nil
	}
	if os.Getenv("AGENTSTERM_TMUX_SOCKET") != "" && testLocalAddr() != "" {
		return nil
	}
	return fmt.Errorf("%s This deck has its own data folder, so it won't start on the default tmux server "+
		"and dashboard port, which are another deck's (set AGENTSTERM_TMUX_SOCKET and "+
		"AGENTSTERM_LOCAL_ADDR=127.0.0.1:<port> to start it anyway)", cfg.problem())
}

// testLocalAddr is AGENTSTERM_LOCAL_ADDR when it is an address on
// 127.0.0.1 (the dashboard never listens anywhere else) and on a port of
// its own: a number from 1024 to 65535, and not the real deck's 7340. Else "".
func testLocalAddr() string {
	v := os.Getenv("AGENTSTERM_LOCAL_ADDR")
	host, port, err := net.SplitHostPort(v)
	if err != nil || host != "127.0.0.1" {
		return ""
	}
	n, err := strconv.Atoi(port)
	if err != nil || strconv.Itoa(n) != port || n < 1024 || n > 65535 || n == 7340 {
		return ""
	}
	return v
}

// ---- settings ----------------------------------------------------------------------

func setCmd(args []string) error {
	if len(args) > 0 && args[0] == "hat" {
		return setHat(args[1:])
	}
	if len(args) != 2 {
		return errors.New("usage: agentctl set <key> <value>   e.g. agentctl set term tmux")
	}
	if err := printEdit(editConfig(local.ConfigEdit{Op: "set", Key: args[0], Value: args[1]})); err != nil {
		return err
	}
	if args[0] == "mouse" { // applies to running agents now; reattach for links and scrollback
		tmux.NativeMouse = func() bool { return daemon.CurrentMouse() == daemon.MouseNative }
		tmux.ServerDefaults()
		fmt.Println("applied to running agents (reattach a terminal to pick up links and scrollback)")
	}
	return nil
}

func getCmd(args []string) error {
	vals := map[string]string{"term": daemon.CurrentTerm(), "mouse": daemon.CurrentMouse(), "restore": daemon.CurrentRestore(), "header": daemon.CurrentHeader(), "sessions": daemon.CurrentSessions()}
	keys := []string{"term", "mouse", "restore", "header", "sessions"}
	if len(args) == 1 {
		v, ok := vals[args[0]]
		if !ok {
			return fmt.Errorf("unknown setting %q", args[0])
		}
		fmt.Println(v)
		return nil
	}
	for _, k := range keys {
		fmt.Printf("%-8s %-7s %s\n", k, vals[k], daemon.Settings[k].Help)
	}
	return nil
}

// openLink acts on the link a click in an agent terminal landed on: the
// hyperlink under the mouse, else a URL-looking word. An http or https link
// opens in the browser. A file: link is only shown in the file manager
// (Finder: selected in its folder), never opened: the text and the link
// come from the agent's output, and a file can be a program (a .command, an
// .app) that the system's opener would run. Anything else does nothing.
func openLink(args []string) {
	var link, word string
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, "--link="); ok {
			link = v
		} else if v, ok := strings.CutPrefix(a, "--word="); ok {
			word = v
		}
	}
	_ = clickLink(linkTarget(link, word), proc.OpenWeb, proc.Reveal)
}

// clickTarget is what a click on a link does: open Web in the browser, or
// show File in the file manager. At most one is set.
type clickTarget struct{ Web, File string }

// clickLink does it: web pages through openWeb, files through reveal only.
func clickLink(t clickTarget, openWeb, reveal func(string) error) error {
	switch {
	case t.Web != "":
		return openWeb(t.Web)
	case t.File != "":
		return reveal(t.File)
	}
	return nil
}

func linkTarget(link, word string) clickTarget {
	cand := strings.TrimSpace(link)
	if cand == "" {
		// A word in prose: drop the punctuation around it.
		cand = strings.TrimRight(strings.TrimLeft(strings.TrimSpace(word), "(<[{'\"`"), ".,;:!?)>]}'\"`")
	}
	u, err := url.Parse(cand)
	if err != nil || strings.ContainsAny(cand, " \t\n") {
		return clickTarget{}
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Host == "" {
			return clickTarget{}
		}
		return clickTarget{Web: u.String()}
	case "file":
		// Only a file on this computer, by its full path.
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			return clickTarget{}
		}
		p := filepath.FromSlash(u.Path)
		if runtime.GOOS == "windows" && len(p) > 2 && p[0] == '\\' && p[2] == ':' {
			p = p[1:] // file:///C:/x
		}
		if !filepath.IsAbs(p) {
			return clickTarget{}
		}
		return clickTarget{File: filepath.Clean(p)}
	}
	return clickTarget{}
}

// ---- simulation --------------------------------------------------------------------

func simCmd(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: agentctl sim start --root DIR --slots N [--speed X] [--patience S] | agentctl sim stop")
	}
	switch args[0] {
	case "start":
		fs := flag.NewFlagSet("sim start", flag.ExitOnError)
		root := fs.String("root", "", "parent folder whose projects the simulated agents work in")
		slots := fs.Int("slots", 8, "how many simulated agents")
		speed := fs.Float64("speed", 1, "activity speed (2 = twice as fast)")
		patience := fs.Int("patience", 45, "seconds before a simulated user answers an unanswered prompt (-1 = never)")
		_ = fs.Parse(args[1:])
		if *root == "" {
			return errors.New("--root is required (e.g. --root ~/dev)")
		}
		dir, err := filepath.Abs(*root)
		if err != nil {
			return err
		}
		projects, err := sim.Projects(dir)
		if err != nil {
			return err
		}
		if len(projects) == 0 {
			return fmt.Errorf("no projects found under %s (looking for folders with .git, go.mod, package.json, …)", dir)
		}
		if *slots < 1 || *slots > 64 {
			return errors.New("--slots must be 1..64")
		}
		rand.Shuffle(len(projects), func(i, j int) { projects[i], projects[j] = projects[j], projects[i] })
		for i := 0; i < *slots; i++ {
			p := projects[i%len(projects)]
			var res struct{ ID string }
			if err := call("POST", "/local/agents", controller.CreateOpts{Dir: p, Tool: "sim", Speed: *speed, Patience: *patience}, &res); err != nil {
				return err
			}
			fmt.Printf("%s  %s\n", res.ID, filepath.Base(p))
		}
		fmt.Fprintf(os.Stderr, "%d simulated agents started from %d projects in %s — stop with `agentctl sim stop`\n", *slots, min(*slots, len(projects)), dir)
		return nil
	case "stop":
		var rows []struct {
			Sim   bool        `json:"sim"`
			Agent model.Agent `json:"agent"`
		}
		if err := call("GET", "/local/agents", nil, &rows); err != nil {
			return err
		}
		n := 0
		for _, r := range rows {
			if r.Sim {
				if err := call("POST", "/v1/agents/"+r.Agent.ID+"/dismiss", nil, nil); err == nil {
					n++
				}
			}
		}
		fmt.Printf("removed %d simulated agents\n", n)
		return nil
	}
	return fmt.Errorf("unknown sim command %q", args[0])
}

// simAgent is the fake Claude that runs inside an agent's tmux session.
func simAgent(args []string) error {
	fs := flag.NewFlagSet("sim-agent", flag.ExitOnError)
	dir := fs.String("dir", "", "project folder")
	speed := fs.Float64("speed", 1, "")
	patience := fs.Int("patience", 90, "")
	transcript := fs.String("transcript", "", "")
	_ = fs.Parse(args)
	id := os.Getenv("AGENTSTERM_ID")
	if id == "" || *dir == "" || *transcript == "" {
		return errors.New("sim-agent is started by the daemon (agentctl sim start)")
	}
	sock := os.Getenv("AGENTSTERM_SOCK")
	if sock == "" {
		sock = paths.FindSocket()
	}
	var pat time.Duration
	if *patience > 0 {
		pat = time.Duration(*patience) * time.Second
	}
	return sim.Run(sim.Config{ID: id, Socket: sock, Dir: *dir, Transcript: *transcript,
		Seed: time.Now().UnixNano() ^ int64(len(id))<<20, Speed: *speed, Patience: pat})
}
