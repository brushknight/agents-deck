//go:build !windows

package safegit

import "syscall"

// OpenFlags: no link followed at the end, and no wait on a pipe.
const OpenFlags = syscall.O_NOFOLLOW | syscall.O_NONBLOCK
