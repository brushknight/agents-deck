package server

import (
	"net"
	"syscall"
)

// peerPID is the pid of the process on the other end of a unix socket
// connection (LOCAL_PEERPID), 0 when it can't be read.
func peerPID(c net.Conn) int {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0
	}
	const solLocal, localPeerPID = 0, 2 // <sys/un.h>
	pid := 0
	_ = raw.Control(func(fd uintptr) {
		if p, err := syscall.GetsockoptInt(int(fd), solLocal, localPeerPID); err == nil {
			pid = p
		}
	})
	return pid
}

func supportsPeerPID() bool { return true }
