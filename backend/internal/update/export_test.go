package update

import (
	"os"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// FailRename makes renames of paths that match fail with err until the
// returned function is called (tests only).
func FailRename(match func(from, to string) bool, err error) func() {
	rename = func(from, to string) error {
		if match(from, to) {
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
		}
		return filestore.Rename(from, to)
	}
	return func() { rename = filestore.Rename }
}
