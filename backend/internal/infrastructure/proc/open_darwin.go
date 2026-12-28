package proc

// openCmd: /usr/bin/open, with the target after "--" so it can't be read as
// an option.
func openCmd(target string) (string, []string) { return "/usr/bin/open", []string{"--", target} }

// revealCmd: open -R selects the file in Finder and runs nothing.
func revealCmd(path string) (string, []string) { return "/usr/bin/open", []string{"-R", "--", path} }
