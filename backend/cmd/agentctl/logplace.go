package main

import (
	"os"
	"runtime"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/service"
)

// Where the service's log goes, as agentctl status and the Troubleshoot page
// say it. The log package writes to stderr: launchd sends that to the deck's
// log file, systemd to its journal, and agentctl serve in a terminal prints
// it there, where no file keeps it.

// journalLog is the systemd journal, and how to read the service's part.
const journalLog = "the systemd journal: journalctl --user -u " + service.Unit

// printedLog is a service whose log goes to the terminal it runs in.
const printedLog = "printed where agentctl serve runs (no file keeps it)"

// logPlace is where this service's log goes: the --log file (flagFile), else
// what stderr is.
func logPlace(flagFile string) string {
	if flagFile != "" {
		return flagFile
	}
	errInfo, _ := os.Stderr.Stat()
	logInfo, _ := os.Stat(paths.Log())
	return logPlaceOf(errInfo, logInfo, os.Getenv("JOURNAL_STREAM"), paths.Log())
}

// logPlaceOf: the log file when stderr is it; the journal when stderr is the
// stream systemd names in JOURNAL_STREAM ("device:inode"; a terminal started
// from a systemd session may inherit the variable, so it has to match);
// else printed.
func logPlaceOf(stderr, logFile os.FileInfo, journal, logPath string) string {
	switch {
	case stderr == nil:
		return printedLog
	case logFile != nil && os.SameFile(stderr, logFile):
		return logPath
	case journal != "" && journal == devInode(stderr):
		return journalLog
	}
	return printedLog
}

// installedLog is where the service's log goes when it runs at login: the
// journal under systemd, else the deck's log file.
func installedLog() string {
	if runtime.GOOS == "linux" {
		return journalLog
	}
	return paths.Log()
}
