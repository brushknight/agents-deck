package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/local"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/accounts"
)

// zshCompletion is printed by `agentctl completion zsh`; load it with
// `source <(agentctl completion zsh)` after compinit.
const zshCompletion = `#compdef agentctl
# zsh completion for agentctl: agents and sessions come from "agentctl __complete".

# Agents and sessions by name: any part of a name, in any case, finds them.
# "agentctl __complete <list>" prints one name per line (the id when two share
# a name), in agentctl's order (most recently active first).
_agentctl_values() {
  local -a vals expl
  vals=("${(@f)$(AGENTCTL_COMPLETE_FORMAT=names agentctl __complete "$1" 2>/dev/null)}")
  vals=("${(@)vals:#}")
  (( ${#vals} )) || return 1
  local m='m:{[:lower:][:upper:]}={[:upper:][:lower:]} l:|=* r:|=*'
  _description -V "$1" expl "$2"
  # -d: the list shows the names as they are, not quoted for the line.
  compadd "${expl[@]}" -M "$m" -l -d vals -a vals
}
# _arguments for a command's own options and arguments: the words after the
# command, as if it were the command line.
_agentctl_args() {
  shift words
  (( CURRENT-- ))
  _arguments "$@"
}
_agentctl_agents()    { _agentctl_values agents 'agents' }
_agentctl_bring()     { _agentctl_values bring 'agents and sessions to bring back' }
_agentctl_accounts()  { _agentctl_values accounts 'Claude accounts' }
_agentctl_devices()   { _agentctl_values devices 'devices' }

_agentctl() {
  local -a commands
  commands=(
    'new:start an agent in a folder and open it'
    'resume:bring an agent or Claude session back and open it'
    'restore:the same as resume; alone, brings back everything lost with tmux'
    'attach:open an agent in this terminal (ctrl-q detaches)'
    'ls:list agents'
    'rm:stop and forget an agent'
    'move:move an agent to another position'
    'sessions:look up Claude sessions by words'
    'reopen:iTerm tabs for every agent no terminal shows'
    'live:Claude sessions started by hand in other terminals'
    'add:put a hand-started Claude session on the deck'
    'hats:the hats agents wear (one per working folder)'
    'accounts:the Claude accounts agents run in'
    'handoff:continue a Claude session in another account'
    'sim:simulated agents for demos'
    'web:open the dashboard in the browser'
    'pair:pair a device'
    'devices:paired devices and boards'
    'machines:the machines of a multi-node workspace'
    'telegram:messages from a Telegram bot to your agents'
    'restart:restart agents on their own conversation (tools reload)'
    'doctor:is this computer ready to run agents'
    'link:Deck Link boards (USB or Wi-Fi)'
    'ports:USB ports and what is on them'
    'bluetooth:boards over Bluetooth'
    'flash:write firmware to a board over USB'
    'firmware:the firmware in the latest release and builds made here'
    'update:look for a new release, and install it'
    'system:what the service is doing'
    'settings:show or change the service settings'
    'diagnostics:a report to send when something is wrong'
    'cpu:how much CPU the service and the whole machine use'
    'status:is the service running and where its files are'
    'serve:run the service'
    'install:start the service at login, and now'
    'uninstall:stop the service and no longer start it at login'
    'set:change a setting (term, mouse, restore, hat)'
    'get:show settings'
    'completion:print the shell completion script'
    'version:print the version'
    'help:show usage'
  )
  if (( CURRENT == 2 )); then
    _describe -t commands 'agentctl command' commands
    return
  fi
  local cmd=${words[2]}
  case $cmd in
    new)
      _agentctl_args -s \
        '-t[title]:title:' \
        '-c[tool]:tool:(claude codex gemini shell)' \
        '-a[Claude account]:account:_agentctl_accounts' \
        '-d[start detached]' \
        '1:folder:_files -/' ;;
    resume|continue|restore)
      _agentctl_args -s \
        '-d[bring it back without opening it]' \
        '--force[resume a session even if it looks open elsewhere]' \
        '--all[restore every lost agent without asking]' \
        '-y[do not ask]' \
        '*:agent or session:_agentctl_bring' ;;
    attach|a|rm|restart)
      (( CURRENT == 3 )) && _agentctl_agents ;;
    move|mv)
      (( CURRENT == 3 )) && _agentctl_agents ;;
    handoff)
      if (( CURRENT == 3 )); then _agentctl_agents
      elif (( CURRENT == 4 )); then _agentctl_accounts
      fi ;;
    ls|list)
      _agentctl_args '--sort[order]:order:((position\:"as on the deck" active\:"most recently active first"))' ;;
    accounts|account)
      if (( CURRENT == 3 )); then _values 'action' add default rm
      elif (( CURRENT == 4 )) && [[ ${words[3]} == (default|rm) ]]; then _agentctl_accounts
      elif (( CURRENT == 5 )) && [[ ${words[3]} == add ]]; then _files -/
      elif (( CURRENT == 6 )) && [[ ${words[3]} == add ]]; then _values 'colour' teal blue yellow green purple pink sky ink
      fi ;;
    sessions|s)
      _agentctl_args -s '-n[how many to show (0 = all)]:count:(10 20 50 0)' '*:search words:' ;;
    sim)
      if (( CURRENT == 3 )); then
        local -a sub; sub=('start:start simulated agents' 'stop:remove all simulated agents')
        _describe -t sim 'sim command' sub
      elif [[ ${words[3]} == start ]]; then
        _agentctl_args -s \
          '--root[parent folder with projects]:folder:_files -/' \
          '--slots[how many agents]:slots:(4 8 12 16)' \
          '--speed[activity speed]:speed:(0.5 1 1.5 2 3)' \
          '--patience[seconds before prompts self-answer, -1 never]:seconds:(30 45 90 -1)'
      fi ;;
    pair)
      _agentctl_args '--scope[what it may do]:scope:(view act admin)' '--bundle[write a key and certificate]:file:_files' '--rotate[issue a new token]' ;;
    devices)
      if (( CURRENT == 3 )); then
        local -a sub; sub=('revoke:cut a device off' 'approve:approve a board' 'remove:forget a device' 'scope:change what a device may do'
          'rename:rename a board' 'update:update a board'"'"'s firmware' 'uplink:how a board reaches this computer'
          'reset:start the certificates over' 'auto-approve:approve new boards on USB by themselves')
        _describe -t devices 'devices command' sub
      elif (( CURRENT == 4 )) && [[ ${words[3]} == (revoke|approve|remove|scope|rename|update|uplink) ]]; then _agentctl_devices
      elif (( CURRENT == 5 )) && [[ ${words[3]} == scope ]]; then _values 'scope' view act admin
      elif (( CURRENT == 5 )) && [[ ${words[3]} == uplink ]]; then _values 'uplink' auto wifi ble
      elif [[ ${words[3]} == reset ]]; then _agentctl_args '--yes[do not ask]'
      fi ;;
    machines)
      if (( CURRENT == 3 )); then
        local -a sub; sub=('invite:a one-time code for a new machine' 'join:join a machine'"'"'s workspace'
          'remove:take a machine out' 'leave:take this machine out'
          'waiting:calls waiting for a machine' 'cancel:take a waiting call back'
          'view-password:let other machines view this one' 'views:which machines view this one')
        _describe -t machines 'machines command' sub
      elif (( CURRENT == 4 )) && [[ ${words[3]} == remove ]]; then _agentctl_values machines 'machines'
      elif (( CURRENT == 4 )) && [[ ${words[3]} == view-password ]]; then _values 'view password' status set clear reset
      fi ;;
    telegram)
      if (( CURRENT == 3 )); then
        local -a sub; sub=('status:the bot and its chats' 'chats:each chat and its agent' 'setup:store a bot token and pair'
          'link:the agent a chat sends to (--chat)' 'unlink:hold a chat'"'"'s messages until a link'
          'answers:what a chat gets back (telegram or mirror)' 'approve:let a waiting chat in' 'deny:remove a waiting chat' 'ack:close an alert' 'drop:drop held messages (--chat: one chat'"'"'s)' 'forget:take a group the bot left off the list'
          'pair:pair your Telegram account again'
          'user:pair by Telegram user id' 'off:forget a bridge'"'"'s bot token')
        _describe -t telegram 'telegram command' sub
      elif (( CURRENT == 4 )) && [[ ${words[3]} == link ]]; then _agentctl_agents
      elif (( CURRENT == 4 )) && [[ ${words[3]} == answers ]]; then _values 'answers' telegram mirror
      fi ;;
    link)
      if (( CURRENT == 3 )); then
        local -a sub; sub=('status:boards and ports' 'ports:find ports' 'add:register a port' 'rm:forget a port'
          'wifi:give a board its Wi-Fi network' 'pair:a new Wi-Fi certificate for a board' 'update:put an app image on a board'
          'sim:be a board without hardware' 'check:test a board'"'"'s firmware against a demo deck')
        _describe -t link 'link command' sub
      elif (( CURRENT == 4 )) && [[ ${words[3]} == (add|rm|check) ]]; then _files -W /dev -g 'cu.*'
      fi ;;
    ports)
      if (( CURRENT == 3 )); then _values 'action' register identify forget
      elif (( CURRENT == 4 )); then _files -W /dev -g 'cu.*'
      fi ;;
    bluetooth|ble)
      if (( CURRENT == 3 )); then
        local -a sub; sub=('scan:find a board nearby' 'ls:boards over Bluetooth' 'add:add a board with the code on its screen')
        _describe -t bluetooth 'bluetooth command' sub
      fi ;;
    flash)
      _agentctl_args '--board[the board type]:board:' '--version[firmware version]:version:' '--offset[where to write]:offset:(0x0 0x10000)' '--probe[only check the board]' '--local[the build made on this computer]' '*:port or image:_files' ;;
    firmware)   if (( CURRENT == 3 )); then _values 'action' ls add rm; elif [[ $words[3] == add ]]; then _files; fi ;;
    update)     _agentctl_args '--check[only look]' '--yes[do not ask]' ;;
    settings)
      if (( CURRENT == 3 )); then _values 'setting' start-at-login notifications sound restore updates network
      elif (( CURRENT == 4 )); then
        case ${words[3]} in
          start-at-login|sound|network) _values 'value' on off ;;
          notifications) _values 'value' off attention finished ;;
          restore) _values 'value' ask auto ;;
          updates) _values 'value' notify auto off ;;
        esac
      fi ;;
    status)     _agentctl_args '--json[print it as JSON]' ;;
    cpu)
      if (( CURRENT == 3 )); then _values 'cpu' 'limit[the CPU guard'"'"'s limit for now]' 'schedule[the week'"'"'s schedule]' '--top[also list who uses the CPU]' '--json[print it as JSON]'
      elif [[ ${words[3]} == limit ]]; then
        if (( CURRENT == 4 )); then _values 'limit' 60 65 70 75 80 85 90 95 'schedule[back to the schedule]'; else _values 'option' '--for[how long, such as 3h]'; fi
      fi ;;
    serve)      _agentctl_args '--demo[simulated fleet from the fixture]' '--fixture[with --demo, the fleet from a dataset file]:file:_files' '--log[append the log to a file]:file:_files' ;;
    completion) (( CURRENT == 3 )) && _values 'shell' zsh ;;
    set)
      if (( CURRENT == 3 )); then _values 'setting' 'term[how focus shows an agent]' 'mouse[who owns the mouse in agent terminals]' 'restore[what happens to agents lost with tmux]' 'hat[the hat of an agent'"'"'s working folder]'
      elif [[ ${words[3]} == hat ]]; then
        if (( CURRENT == 4 )); then _alternative 'agents:agent:_agentctl_agents' 'folders:folder:_files -/'
        elif (( CURRENT == 5 )); then _values 'hat' auto none hard-hat cap beanie helmet wizard beret chef crown headphones propeller top-hat cowboy bandana
        elif (( CURRENT == 6 )); then _values 'colour' teal blue yellow green purple pink sky ink
        fi
      elif [[ ${words[3]} == term ]]; then
        local -a modes; modes=('iterm:select the agent'"'"'s iTerm tab and pane' 'tmux:switch your last-used tab to the agent' 'window:just raise the agent'"'"'s window')
        _describe -t modes 'focus mode' modes
      elif [[ ${words[3]} == restore ]]; then
        local -a modes; modes=('ask:keep them for agentctl restore' 'auto:bring them back right away')
        _describe -t modes 'restore mode' modes
      elif [[ ${words[3]} == mouse ]]; then
        local -a modes; modes=('tmux:wheel scrolls tmux history, drag copies, click opens links' 'native:your terminal handles the mouse and its own scrollback')
        _describe -t modes 'mouse mode' modes
      fi ;;
    get) (( CURRENT == 3 )) && _values 'setting' term mouse restore ;;
  esac
}

# Loaded from fpath, this file runs on the first Tab: complete that Tab too.
# Sourced, register the completion.
if [[ ${funcstack[1]} == _agentctl ]]; then
  _agentctl "$@"
elif (( $+functions[compdef] )); then
  compdef _agentctl agentctl
fi
`

func completionCmd(args []string) error {
	if len(args) != 1 || args[0] != "zsh" {
		return errors.New("usage: agentctl completion zsh   (add  source <(agentctl completion zsh)  to ~/.zshrc after compinit)")
	}
	fmt.Print(zshCompletion)
	return nil
}

// completeCmd prints the values the zsh completion offers, one per line, in
// agentctl's order: names (zsh quotes them when it inserts one), with no
// descriptions. It must be fast and silent: errors just mean no suggestions.
//
// A shell keeps the script it loaded when it started, so older scripts call
// this too: one reads "value:description" lines with _describe, the next reads
// tab-separated lines. A bare name is a line both insert as it is. A colon
// would cut a name for _describe, so a name with one is offered as its id,
// unless the script asks for names as they are (AGENTCTL_COMPLETE_FORMAT=names,
// the current script).
func completeCmd(args []string) {
	if len(args) != 1 {
		return
	}
	completeList(os.Stdout, args[0], os.Getenv("AGENTCTL_COMPLETE_FORMAT") == "names")
}

// completeList writes the values for one list.
func completeList(w io.Writer, list string, colons bool) {
	plain := func(name string) {
		if name = oneLine(name); name != "" && (colons || !strings.Contains(name, ":")) {
			fmt.Fprintln(w, name)
		}
	}
	switch list {
	case "accounts":
		for _, a := range accounts.Configured() {
			plain(a.Name)
		}
	case "devices":
		var res struct{ Devices []devices.Device }
		if call("GET", "/local/devices", nil, &res) == nil {
			for _, d := range res.Devices {
				plain(d.Name)
			}
		}
	case "machines":
		var res struct{ Machines []local.MachineRow }
		if call("GET", "/local/machines", nil, &res) == nil {
			for _, m := range res.Machines {
				plain(m.Name)
			}
		}
	case "agents":
		s, err := state()
		if err != nil {
			return
		}
		ts := boardTargets(s)
		byActive(ts)
		writeCompletions(w, ts, colons)
	case "bring", "resumable":
		ts, err := bringCandidates(true)
		if err != nil {
			return
		}
		writeCompletions(w, clipSessions(ts, 40), colons)
	}
}

// clipSessions keeps every agent and the first n sessions.
func clipSessions(ts []target, n int) []target {
	out := ts[:0:0]
	for _, t := range ts {
		if t.Session != nil {
			if n == 0 {
				continue
			}
			n--
		}
		out = append(out, t)
	}
	return out
}

// writeCompletions offers each target once, by its name. A name that two
// targets share is offered as the id instead, so what zsh inserts names one
// target; so is a name with a colon, unless colons may stay.
func writeCompletions(w io.Writer, ts []target, colons bool) {
	count := map[string]int{}
	for _, t := range ts {
		count[strings.ToLower(t.Name)]++
	}
	for _, t := range ts {
		v := oneLine(t.Name)
		if v == "" || count[strings.ToLower(t.Name)] > 1 || (!colons && strings.Contains(v, ":")) {
			v = t.shortID()
		}
		fmt.Fprintln(w, v)
	}
}
