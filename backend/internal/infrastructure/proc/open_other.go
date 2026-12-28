//go:build !darwin && !windows

package proc

import "path/filepath"

// openCmd: xdg-open (needs a desktop session). It takes no "--": Open
// refuses a target that starts with "-".
func openCmd(target string) (string, []string) { return "xdg-open", []string{target} }

// revealCmd: xdg-open on the file's folder, which opens the file manager
// there; the file itself is never handed over, so a .desktop file or a
// script isn't run.
func revealCmd(path string) (string, []string) { return "xdg-open", []string{filepath.Dir(path)} }
