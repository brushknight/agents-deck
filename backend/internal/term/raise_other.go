//go:build !linux

package term

// raise has nothing to do here: the escape alone brings the window up.
func raise(tty string) error { return nil }
