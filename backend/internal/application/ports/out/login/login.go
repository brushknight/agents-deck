// Package login is the port for starting the deck's service when I log in
// (launchd on a Mac, systemd on Linux, a startup entry on Windows). Turning
// it on or off restarts or stops this very service, so it runs a moment
// after the answer went out. The adapter is internal/infrastructure/service, which the
// management API wraps.
package login

// Registration is how the service starts at login now.
type Registration struct {
	Registered bool   // set up to start at login
	Kind       string // "launchd", "systemd", "startup entry"
	Note       string // what is off about it ("registered for another agentctl"); "" when nothing
}

// Login starts the service when I log in.
type Login interface {
	// Available is false where this platform has no way to start the
	// service at login.
	Available() bool
	Registration() Registration
	// Later registers the service (on), which restarts it, or takes it
	// out (off), which stops it, a moment after the answer went out.
	Later(on bool)
}
