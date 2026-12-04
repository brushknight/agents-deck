//go:build !darwin && !linux

package server

import "net"

// peerPID: not read on this system (0: unknown).
func peerPID(net.Conn) int { return 0 }

func supportsPeerPID() bool { return false }
