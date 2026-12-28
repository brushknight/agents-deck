//go:build !windows

package paths

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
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

// socketLookupDirs is every folder socketDir may pick under another
// environment, the ones only this user can use: $TMPDIR, $XDG_RUNTIME_DIR,
// /run/user/<uid> (what a login session sets it to), and the 0700
// agents-deck-<uid> folder in the temp folder and in /tmp.
func socketLookupDirs() []string {
	uid := os.Getuid()
	tmp := filepath.Clean(os.TempDir())
	var out []string
	for _, d := range []string{
		tmp,
		os.Getenv("XDG_RUNTIME_DIR"),
		fmt.Sprintf("/run/user/%d", uid),
		filepath.Join(tmp, fmt.Sprintf("agents-deck-%d", uid)),
		fmt.Sprintf("/tmp/agents-deck-%d", uid),
	} {
		if d != "" && OwnDir(d, 0o077) == nil && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out
}

// isOwnSocket: p is a socket of this user's (not a symlink).
func isOwnSocket(p string) bool {
	fi, err := os.Lstat(p)
	if err != nil || fi.Mode()&os.ModeSocket == 0 {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return !ok || int(st.Uid) == os.Getuid()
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
