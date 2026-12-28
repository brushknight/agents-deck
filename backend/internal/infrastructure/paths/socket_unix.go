//go:build !windows

package paths

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// socketDir is the folder for a socket whose path in Data() is too long:
// the first that only this user can use, of $TMPDIR (per user on macOS),
// $XDG_RUNTIME_DIR (per user on Linux) and a folder of its own in the temp
// folder, made 0700. "" when none is: the socket is never put in a folder
// others can write to (a shared /tmp).
func socketDir() string {
	tmp := filepath.Clean(os.TempDir())
	for _, d := range []string{tmp, os.Getenv("XDG_RUNTIME_DIR")} {
		if d != "" && OwnDir(d, 0o077) == nil {
			return d
		}
	}
	d := filepath.Join(tmp, fmt.Sprintf("agents-deck-%d", os.Getuid()))
	_ = os.Mkdir(d, 0o700)
	if OwnDir(d, 0o077) == nil {
		return d
	}
	return ""
}

// OwnDir says why dir isn't a folder of this user's with none of the
// permission bits in deny set (nil: it is). A symlink isn't.
func OwnDir(dir string, deny os.FileMode) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a folder", dir)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return fmt.Errorf("%s belongs to another user (uid %d)", dir, st.Uid)
	}
	if fi.Mode().Perm()&deny != 0 {
		return fmt.Errorf("%s is open to other users (mode %04o)", dir, fi.Mode().Perm())
	}
	return nil
}
