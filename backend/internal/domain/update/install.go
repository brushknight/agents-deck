package update

import "errors"

// Install kinds: how this copy of agentctl was installed, which decides how it
// updates (design section 07).
const (
	KindApp     = "app"     // macOS: inside agents deck.app (Contents/MacOS/agentctl)
	KindWindows = "windows" // Windows: put there by the installer
	KindDeb     = "deb"     // Linux: owned by the system's package manager
	KindArchive = "archive" // a release archive (install.sh): ~/.local/bin/agentctl
	KindZip     = "zip"     // Windows: agentctl.exe unzipped by hand from the release's .zip
	KindSource  = "source"  // built from source: never updated
)

// NotifyOnly: installs that never update themselves; a new release is only
// announced, with where to download it.
func NotifyOnly(kind string) bool { return kind == KindDeb || kind == KindZip }

// States of an update.
const (
	StateNone       = "none"       // up to date (or nothing known yet)
	StateAvailable  = "available"  // a newer release exists
	StateReady      = "ready"      // downloaded and checked, waiting to be installed
	StateInstalling = "installing" // Apply started; the service and app restart
	StateDisabled   = "disabled"   // this build never updates itself (no release key, or built from source)
)

// ErrNotSelfUpdating: this install is updated some other way (the offer's
// message says how).
var ErrNotSelfUpdating = errors.New("this copy of agents deck doesn't update itself")

// ErrNoReleaseKey: this build has no release key, so nothing from the network
// can be checked, and nothing is installed.
var ErrNoReleaseKey = errors.New("this build has no release key, so it can't check that a download is genuine; " +
	"nothing is installed from the network (download the new version by hand)")

// Release is what a check found and what this copy is.
type Release struct {
	Kind    string // how this copy was installed (Kind*)
	Current string // this build's version
	Latest  string // the latest release's version
	Signed  bool   // the release's checksum file verified against the release key
	Page    string // where to download the release by hand
	// BesideApp, for a separate agentctl on a Mac that also has the app: the
	// copy's path and the app's. Only the app updates then.
	Exe, MacApp string
}

// Offer is what the deck offers for a release.
type Offer struct {
	State   string // State*
	Message string // from the user's side, what to do when the update can't happen here
	// SelfUpdate: this copy downloads and installs the release itself; the
	// adapter still checks that the release has this platform's files
	// (State is StateAvailable then).
	SelfUpdate bool
}

// OfferFor decides what the deck offers for r, in this order: a build from
// source never updates; an unsigned release is never installed; nothing newer
// is nothing; a .deb or a hand-unzipped copy only says where to download; a
// separate agentctl beside the Mac app leaves it to the app; anything else
// updates itself.
func OfferFor(r Release) Offer {
	newer := Newer(r.Latest, r.Current)
	switch {
	case r.Kind == KindSource:
		return Offer{State: StateDisabled, Message: "This is a development build, built from source. It never updates itself: pull the code and build it again."}
	case !r.Signed:
		o := Offer{State: StateDisabled, Message: "This build has no release key, so it can't check that a download is genuine and never installs one."}
		if newer {
			o.Message += " Version " + r.Latest + " is out: download it from " + r.Page + "."
		}
		return o
	case !newer:
		return Offer{State: StateNone}
	case r.Kind == KindDeb:
		return Offer{State: StateAvailable, Message: "Installed with the system's package manager, so it doesn't update itself. " +
			"Download the new .deb from " + r.Page + " and install it (sudo apt install ./<file>.deb)."}
	case r.Kind == KindZip:
		return Offer{State: StateAvailable, Message: "This agentctl.exe was unzipped by hand, so it doesn't update itself. " +
			"Download the new installer or .zip from " + r.Page + "."}
	case r.MacApp != "":
		return Offer{State: StateAvailable, Message: BesideAppMessage(r.Exe, r.MacApp)}
	}
	return Offer{State: StateAvailable, SelfUpdate: true}
}

// BesideAppMessage: a separate agentctl (exe) on a Mac that also has the app
// (macApp). Only the app updates: replacing this copy alone would leave the
// command and the app on different versions, and the service would move to
// this copy.
func BesideAppMessage(exe, macApp string) string {
	return "This agentctl is a separate copy (" + exe + "); the agents deck app at " + macApp +
		" has its own and updates itself. Update the app in its Settings › Updates (or run agentctl update while the service runs). " +
		"To keep the command on the app's version, delete this copy and turn on Settings › General › The agentctl command."
}
