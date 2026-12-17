//go:build !windows

package main

import (
	"fmt"
	"os"
	"syscall"
)

// devInode is a file's "device:inode", as systemd writes JOURNAL_STREAM.
func devInode(fi os.FileInfo) string {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%d:%d", uint64(st.Dev), uint64(st.Ino))
}
