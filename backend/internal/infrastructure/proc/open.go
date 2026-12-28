package proc

import (
	"errors"
	"net/url"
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
	name, args := revealCmd(filepath.Clean(path))
	return runOpener(name, args...)
}
