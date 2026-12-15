//go:build !darwin

package proc

import "errors"

// CanSlow says whether background mode exists here: macOS only.
const CanSlow = false

// Priority is the slow-down action the CPU guard's Slower takes
// (cpuguard.Priority): nothing outside macOS.
type Priority struct{}

// Background does nothing here.
func (Priority) Background(int, bool) error { return errors.ErrUnsupported }
