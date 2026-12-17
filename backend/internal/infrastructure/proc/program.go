package proc

import (
	"os"
	"os/exec"
)

// PS is the ps program; LSOF the lsof program (see Program).
func PS() string   { return Program("ps") }
func LSOF() string { return Program("lsof") }

// systemDirs are where the system keeps ps, lsof and the like: macOS and most
// Linux systems in the first ones, NixOS only in its system profile.
var systemDirs = []string{"/bin", "/usr/bin", "/usr/sbin", "/sbin"}

// nixDirs are NixOS's system and default profiles, for when the service runs
// with a PATH that misses them (a user service started with a bare PATH).
var nixDirs = []string{"/run/current-system/sw/bin", "/nix/var/nix/profiles/default/bin"}

// Program finds a system program by name: the system's own copy first (so a
// program of the same name earlier on PATH isn't run in its place), else the
// first on PATH, else NixOS's profiles. When there is none it returns the bare
// name, so running it fails with "executable file not found".
func Program(name string) string {
	return findProgram(name, exec.LookPath, os.Stat)
}

func findProgram(name string, look func(string) (string, error), stat func(string) (os.FileInfo, error)) string {
	isFile := func(p string) bool {
		fi, err := stat(p)
		return err == nil && !fi.IsDir()
	}
	for _, d := range systemDirs {
		if p := d + "/" + name; isFile(p) {
			return p
		}
	}
	if p, err := look(name); err == nil {
		return p
	}
	for _, d := range nixDirs {
		if p := d + "/" + name; isFile(p) {
			return p
		}
	}
	return name
}
