// Package releases is the port for reading releases of agents deck: the
// signed checksum file of a release, and any file in it, checked and cached.
// The adapter is internal/infrastructure/update (update.Releases); the firmware catalog and
// the app's own updates read through it.
package releases

import "context"

// Source reads releases. A file is handed out only when its SHA-256 matches
// the release's checksum file and that file's signature verified.
type Source interface {
	// Latest reads the latest release's checksum file. Without a release key
	// it still answers (Signed false), so the version can be shown.
	Latest(ctx context.Context) (*Release, error)
	// Release reads one release's checksum file, from the cache when it's there.
	Release(ctx context.Context, version string) (*Release, error)
	// Read is a small file of a release, checked, in memory (at most max bytes).
	Read(ctx context.Context, rel *Release, name string, max int64) ([]byte, error)
	// File downloads a file of a release into the cache, checks it, and
	// returns its path (at most max bytes).
	File(ctx context.Context, rel *Release, name string, max int64) (string, error)
	// Cached is the path of a release file already downloaded and checked, or "".
	Cached(rel *Release, name string) string
	// PageURL is where people can read about and download a release by hand.
	PageURL(version string) string
	// HasKey: this build has a release key, so it can check downloads and
	// install them.
	HasKey() bool
}

// Release is one release's checksum file. Signed means its signature
// verified against the release key; only then are its files used.
type Release struct {
	Version string
	Sums    map[string]string // file name to sha256 (hex)
	Signed  bool
	// Raw and Sig are the checksum file and its signature as read, so the
	// adapter can cache them and check them again later.
	Raw, Sig []byte
}
