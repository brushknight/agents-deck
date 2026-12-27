//go:build !windows

package resultsfs

import "syscall"

// openFlags: no link followed at the end, and no wait on a pipe.
const openFlags = syscall.O_NOFOLLOW | syscall.O_NONBLOCK
