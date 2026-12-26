//go:build !linux

package mdns

import "net"

// multicastOwnInterfaceOnly: macOS, the BSDs and Windows deliver a group's
// packets only to sockets that joined it on the receiving interface.
func multicastOwnInterfaceOnly(*net.UDPConn, bool) error { return nil }
