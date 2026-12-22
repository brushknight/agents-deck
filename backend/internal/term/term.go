// Package term talks to the terminal emulator through the terminal itself.
//
// Focus uses iTerm2's proprietary "StealFocus" escape (OSC 1337): written to
// a tab's tty, iTerm brings that window forward — including a hidden hotkey
// window — with the tab selected. No AppleScript, no macOS permissions.
// On Linux the desktop raises the window instead (raise_linux.go).
package term

import "regexp"

// ttyRe is a terminal's device: /dev/ttys012 on macOS, /dev/pts/3 on Linux.
var ttyRe = regexp.MustCompile(`^/dev/(ttys[0-9]{3,4}|pts/[0-9]{1,7})$`)

const (
	stealFocus  = "\x1b]1337;StealFocus\x07"
	reportFocus = "\x1b[?1004h" // DEC focus reporting: terminal sends ESC[I / ESC[O
)

// StealFocus asks the terminal showing tty to come to the front. Terminals on
// Linux don't know the escape, so there the desktop raises the window.
func StealFocus(tty string) error {
	if err := write(tty, stealFocus); err != nil {
		return err
	}

	return raise(tty)
}

// ReportFocus turns on focus reporting for tty, so tmux learns about tab
// switches immediately (clients attached before focus-events was enabled
// never asked for it).
func ReportFocus(tty string) error { return write(tty, reportFocus) }
