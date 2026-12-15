// Package logfile reads the service's log for the diagnostics: the logfile
// port's adapter.
package logfile

import (
	"errors"
	"io"
	"os"
)

// File is the log at a path ("": there is none).
type File string

// errNone: no log is set.
var errNone = errors.New("no log file")

// Tail is at most max bytes from the end of the log. A file that can't be
// opened is an error; a read that fails part way gives what it read.
func (f File) Tail(max int) ([]byte, error) {
	if f == "" {
		return nil, errNone
	}
	fh, err := os.Open(string(f))
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	if fi, err := fh.Stat(); err == nil && fi.Size() > int64(max) {
		_, _ = fh.Seek(fi.Size()-int64(max), io.SeekStart)
	}
	b, _ := io.ReadAll(io.LimitReader(fh, int64(max)))
	return b, nil
}
