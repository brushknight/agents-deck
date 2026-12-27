package sessionfiles

import (
	"errors"
	"os"
	"syscall"
)

// errSharingViolation is ERROR_SHARING_VIOLATION (32).
const errSharingViolation = syscall.Errno(32)

// lockFile opens path (made if missing) with no sharing, so nobody else
// opens it while it is held: errBusy when someone has it open. Closing
// the file lets it go; so does the process ending.
func lockFile(path string) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		if errors.Is(err, errSharingViolation) {
			return nil, errBusy
		}
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}
