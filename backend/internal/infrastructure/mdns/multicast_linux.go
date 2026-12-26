//go:build linux

package mdns

import (
	"fmt"
	"net"
	"syscall"
)

// Linux socket options not in package syscall on every architecture
// (linux/in.h, linux/in6.h).
const (
	ipMulticastAll   = 49
	ipv6MulticastAll = 29
)

// multicastOwnInterfaceOnly turns IP_MULTICAST_ALL (IPV6_MULTICAST_ALL) off:
// by default Linux hands a socket bound to 5353 the packets of every group
// any socket on the host joined, on any interface, so one deck socket would
// get another interface's packets, with this interface's prefixes. A kernel
// without IPV6_MULTICAST_ALL (older than 4.20) keeps the default for IPv6;
// Run's on-link check still drops what isn't from this link.
func multicastOwnInterfaceOnly(c *net.UDPConn, v6 bool) error {
	raw, err := c.SyscallConn()
	if err != nil {
		return err
	}
	var serr error
	if err := raw.Control(func(fd uintptr) {
		if v6 {
			_ = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IPV6, ipv6MulticastAll, 0)
			return
		}
		serr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, ipMulticastAll, 0)
	}); err != nil {
		return err
	}
	if serr != nil {
		return fmt.Errorf("IP_MULTICAST_ALL: %w", serr)
	}
	return nil
}
