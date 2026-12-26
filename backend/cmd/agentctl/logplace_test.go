//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// B13: agentctl status named <data>/agentd.log while the service ran in a
// terminal (agentctl serve), where the log is printed and that file never
// exists. The service now says where its log really goes.
func TestLogPlace(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "agentd.log")
	other := filepath.Join(dir, "other.out")
	for _, p := range []string{logPath, other} {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	logInfo, _ := os.Stat(logPath)
	otherInfo, _ := os.Stat(other)
	for _, c := range []struct {
		name    string
		stderr  os.FileInfo
		logFile os.FileInfo
		journal string
		want    string
	}{
		{"launchd: stderr is the log file", logInfo, logInfo, "", logPath},
		{"systemd: stderr is the journal stream", otherInfo, logInfo, devInode(otherInfo), journalLog},
		{"a terminal that inherited JOURNAL_STREAM", otherInfo, logInfo, "1:2", printedLog},
		{"a terminal, no log file yet", otherInfo, nil, "", printedLog},
		{"no stderr", nil, logInfo, "", printedLog},
	} {
		if got := logPlaceOf(c.stderr, c.logFile, c.journal, logPath); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if got := logPlace("/var/log/deck-test.log"); got != "/var/log/deck-test.log" {
		t.Errorf("--log: %q", got)
	}
}

// A service started the way this test runs (stderr is the test's output, not
// the data folder's log file) says its log is printed, not saved in a file.
func TestServeInATerminalSaysItsLogIsPrinted(t *testing.T) {
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	t.Setenv("JOURNAL_STREAM", "")
	if got := logPlace(""); got != printedLog {
		t.Errorf("serve in a terminal: %q, want %q", got, printedLog)
	}
}
