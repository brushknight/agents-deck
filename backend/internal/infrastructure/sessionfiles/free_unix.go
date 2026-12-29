//go:build darwin || linux

package sessionfiles

import "syscall"

// freeAt is the disk space free for this user at the folder dir.
func freeAt(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil // Bsize is uint32 on darwin, int64 on linux
}
