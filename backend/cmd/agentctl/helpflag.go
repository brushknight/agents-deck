package main

import (
	"strings"
)

// noHelpCheck are the commands -h and --help never stop: the deck's own
// entry points (Claude Code's hook and status line, the shell's tab
// completion, which may be completing the word --help).
var noHelpCheck = map[string]bool{"hook": true, "statusline": true, "__complete": true}

// aliases are the other names of commands, for their help.
var aliases = map[string]string{
	"a": "attach", "account": "accounts", "list": "ls", "results": "result", "mv": "move",
	"continue": "resume", "s": "sessions", "ble": "bluetooth", "machine": "machines",
}

// wantsHelp: -h or --help comes before any "--" in args. Every command
// then prints its help and does nothing else: no call to the service, no
// file written, no code made.
func wantsHelp(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "-h" || a == "--help" {
			return true
		}
	}
	return false
}

// helpFor is the help for cmd: its entries in usage, each with the lines
// that go on under it; the whole usage for a command it doesn't list.
func helpFor(cmd string) string {
	if a, ok := aliases[cmd]; ok {
		cmd = a
	}
	var b strings.Builder
	in := false
	for _, line := range strings.Split(usage, "\n") {
		switch {
		case strings.HasPrefix(line, "  agentctl "+cmd+" ") || line == "  agentctl "+cmd:
			in = true
		case strings.HasPrefix(line, "                 ") && in: // goes on under the entry
		default:
			in = false
		}
		if in {
			b.WriteString(line + "\n")
		}
	}
	if b.Len() == 0 {
		return usage
	}
	return b.String()
}
