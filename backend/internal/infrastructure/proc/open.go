package proc

import (
	"errors"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// runOpener runs the system's opener and waits for it. Tests replace it, so
// nothing is ever really opened from a test.
var runOpener = func(name string, args ...string) error { return exec.Command(name, args...).Run() }

// Open opens a link (https:, an app's own scheme) or one of the deck's own
// folders with the program the user chose for it. Never give it a file or a
// link from an agent's output: a file can be a program, and the opener runs
// programs. OpenWeb and Reveal are for those.
func Open(target string) error {
	if target == "" || strings.HasPrefix(target, "-") {
		return errors.New("nothing to open")
	}
	name, args := openCmd(target)
	return runOpener(name, args...)
}

// OpenWeb opens a web page (http: or https: with a host) in the browser, and
// nothing else: a file: link or a path is refused, so a click can't start a
// program.
func OpenWeb(link string) error {
	u, err := url.Parse(link)
	if err != nil || u.Host == "" || (!strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https")) {
		return errors.New("only http and https links open in the browser")
	}
	return Open(u.String())
}

// Reveal shows a file in the file manager (Finder: selected in its folder)
// without opening it, so a program or an app bundle is shown, never started.
// path must be absolute.
func Reveal(path string) error {
	if !filepath.IsAbs(path) {
		return errors.New("only an absolute path can be shown")
	}
	name, args, err := revealCmd(filepath.Clean(path), os.Lstat)
	if err != nil {
		return err
	}
	return runOpener(name, args...)
}

// lstatFunc is os.Lstat; tests pass their own.
type lstatFunc func(string) (fs.FileInfo, error)

// realFolder is nil when dir is a folder on disk: not a file, not a symlink
// (to a file or a folder), not a missing path.
func realFolder(dir string, lstat lstatFunc) error {
	fi, err := lstat(dir)
	if err != nil {
		return err
	}
	if fi.Mode().Type() != fs.ModeDir {
		return errors.New("not a folder: " + dir)
	}
	return nil
}

// folderOf is the folder a file is shown in: on Linux the file manager
// opens that folder, and only when it is a real folder, so a link one level
// below a program (file:///repo/tool.jar/x) never hands the program over.
func folderOf(path string, lstat lstatFunc) (string, error) {
	dir := filepath.Dir(path)
	if err := realFolder(dir, lstat); err != nil {
		return "", err
	}
	return dir, nil
}

// windowsSelect checks a path for `explorer /select,<path>` (written with
// backslashes; checked by hand so it can be tested on any computer): a
// drive-letter path on this computer, never a share (\\host\share, which
// would make Windows sign in to that host and give it a password hash), no
// quote, comma or "=" (Explorer splits its own command line at those), no
// control character, and its folder must be a real, local folder.
func windowsSelect(path string, lstat lstatFunc) (string, error) {
	if len(path) < 4 || path[1] != ':' || path[2] != '\\' ||
		!(path[0] >= 'A' && path[0] <= 'Z' || path[0] >= 'a' && path[0] <= 'z') {
		return "", errors.New("only a path on a drive of this computer can be shown")
	}
	if strings.ContainsAny(path, "\",=/") || strings.Contains(path[2:], ":") || strings.ContainsFunc(path, func(r rune) bool { return r < 0x20 }) {
		return "", errors.New("this path can't be shown")
	}
	dir := path[:strings.LastIndexByte(path, '\\')]
	if len(dir) == 2 {
		dir += `\` // the drive's root
	}
	if err := realFolder(dir, lstat); err != nil {
		return "", err
	}
	return "/select," + path, nil
}
