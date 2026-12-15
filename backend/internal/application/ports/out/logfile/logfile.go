// Package logfile is the port for the service's log, as the diagnostics
// read it. The adapter is infrastructure/logfile.
package logfile

// Log is the service's log.
type Log interface {
	// Tail is at most max bytes from the end of the log. An error means
	// there is no log to read (none set, or it can't be opened); a read
	// that fails part way gives what it read.
	Tail(max int) ([]byte, error)
}
