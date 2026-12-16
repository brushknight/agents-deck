// Package installer is the port for updating agents deck itself: check for a
// release, download it, install it. The adapter is internal/infrastructure/update
// (update.Updater); demo mode uses update.Demo. The rules it follows are in
// domain/update.
package installer

import "context"

// Installer checks for, downloads and installs new versions of agents deck.
type Installer interface {
	// State is the last known state, without asking the network.
	State() State
	// Check reads the latest release and compares versions.
	Check(ctx context.Context) (State, error)
	// Download fetches this platform's package of the latest release and checks it.
	Download(ctx context.Context) (State, error)
	// Apply installs the downloaded release and restarts the service (and the app).
	Apply(ctx context.Context) error
}

// State is what the installer knows. Message says, from the user's side, what
// to do when the update can't happen here (no release key, a .deb, a build
// from source).
type State struct {
	State   string `json:"state"`
	Current string `json:"current"`
	Version string `json:"version,omitempty"` // the latest release
	Notes   string `json:"notes,omitempty"`   // what's new, when the release says
	Error   string `json:"error,omitempty"`
	Message string `json:"message,omitempty"`
	Install string `json:"install"`        // how this copy was installed (update.Kind*)
	Page    string `json:"page,omitempty"` // where to download it by hand
}
