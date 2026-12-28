package paths

import "os"

// socketDir on Windows: %TEMP%, under the user's own profile.
func socketDir() string { return os.TempDir() }

// OwnDir on Windows checks nothing: the folders are under the user's
// profile, which Windows keeps private (see the package comment).
func OwnDir(dir string, deny os.FileMode) error { return nil }

// socketLookupDirs on Windows: only %TEMP%, which socketDir picks.
func socketLookupDirs() []string { return nil }

// isOwnSocket on Windows: p exists.
func isOwnSocket(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
