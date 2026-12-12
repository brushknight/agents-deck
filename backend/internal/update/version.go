package update

import updaterule "github.com/brushknight/agents-deck/backend/internal/domain/update"

// Version is a semantic version (https://semver.org). The rules are
// domain/update's; these names stay for the code that reads them here.
type Version = updaterule.Version

// ParseVersion reads a version; a leading "v" is accepted.
func ParseVersion(s string) (Version, error) { return updaterule.ParseVersion(s) }

// Newer reports whether candidate is a newer version than current. Anything
// that doesn't parse is never newer.
func Newer(candidate, current string) bool { return updaterule.Newer(candidate, current) }

// IsDevBuild: a version that isn't a release's ("dev", `git describe` output).
func IsDevBuild(version string) bool { return updaterule.IsDevBuild(version) }
