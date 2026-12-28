//go:build !darwin && !windows

package proc

// openCmd: xdg-open (needs a desktop session). It takes no "--": Open
// refuses a target that starts with "-".
func openCmd(target string) (string, []string) { return "xdg-open", []string{target} }

// revealCmd: xdg-open on the file's folder, which opens the file manager
// there. The file itself is never handed over, so a .desktop file or a
// script isn't run, and the folder must be a real folder (folderOf).
func revealCmd(path string, lstat lstatFunc) (string, []string, error) {
	dir, err := folderOf(path, lstat)
	if err != nil {
		return "", nil, err
	}
	return "xdg-open", []string{dir}, nil
}
