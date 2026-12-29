//go:build !darwin && !linux && !windows

package sessionfiles

import "errors"

// freeAt can't say here: the free-disk check is skipped.
func freeAt(string) (int64, error) { return 0, errors.New("free disk unknown on this system") }
