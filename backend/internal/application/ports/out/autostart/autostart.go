// Package autostart is the port for the Linux tray app's autostart entry,
// which Start when I log in switches with the service. The adapter is
// infrastructure/autostart.
package autostart

// Tray is the tray app's autostart entry.
type Tray interface {
	// Available: the tray app is installed here.
	Available() bool
	// Enabled: it starts at login.
	Enabled() bool
	// Set writes or removes the entry.
	Set(on bool) error
}
