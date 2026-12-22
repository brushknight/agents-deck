package term

import (
	"os"
	"path/filepath"
	"testing"
)

const testTTY = 136<<8 | 3 // /dev/pts/3

func TestWindowOf(t *testing.T) {
	running := map[int]process{
		100: {parent: 1},                 // a terminal emulator
		101: {parent: 100, tty: testTTY}, // its shell
		102: {parent: 101, tty: testTTY}, // claude
		200: {parent: 1},                 // another emulator
		201: {parent: 200, tty: testTTY + 1},
		300: {parent: 301, tty: testTTY + 2}, // a loop, and no window
		301: {parent: 300},
	}
	windows := []hyprlandWindow{
		{Address: "0xaa", PID: 100, Recent: 5},
		{Address: "0xbb", PID: 100, Recent: 2},
		{Address: "0xcc", PID: 200, Recent: 0},
	}

	for tty, want := range map[uint64]string{testTTY: "0xbb", testTTY + 1: "0xcc", testTTY + 2: "", testTTY + 3: ""} {
		if got := windowOf(tty, running, windows); got != want {
			t.Errorf("terminal %d: window %q, want %q", tty, got, want)
		}
	}
}

func TestProcesses(t *testing.T) {
	root := t.TempDir()
	stats := map[string]string{
		"42": "42 (a (strange) name) S 7 42 42 34819 42 0 0\n",
		"43": "43 (short) S\n",
	}

	for pid, line := range stats {
		if err := os.Mkdir(filepath.Join(root, pid), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(root, pid, "stat"), []byte(line), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	running := processes(root)

	if len(running) != 1 || running[42] != (process{parent: 7, tty: testTTY}) {
		t.Errorf("processes: %+v", running)
	}
}

func TestTerminalNames(t *testing.T) {
	for name, want := range map[string]bool{"/dev/pts/0": true, "/dev/ttys012": true, "/dev/pts/": false, "/dev/pts/ptmx": false, "/dev/pts/0/../../sda": false, "/dev/tty1": false} {
		if got := ttyRe.MatchString(name); got != want {
			t.Errorf("%q: %v, want %v", name, got, want)
		}
	}
}
