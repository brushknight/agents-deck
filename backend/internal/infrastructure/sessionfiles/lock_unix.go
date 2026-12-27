//go:build !windows

package sessionfiles

import (
	"errors"
	"os"
	"syscall"
)

// lockFile opens path (made if missing) and holds an exclusive lock on it,
// without waiting: errBusy when another process, or another open of it in
// this one, holds it. Closing the file lets the lock go; so does the
// process ending.
func lockFile(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errBusy
		}
		return nil, err
	}
	return f, nil
}
