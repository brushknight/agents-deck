package proc

// openCmd: rundll32 hands the target to the shell without going through
// cmd.exe, so "&" and other characters in a URL stay as they are.
func openCmd(target string) (string, []string) {
	return "rundll32.exe", []string{"url.dll,FileProtocolHandler", target}
}

// revealCmd: Explorer with the file selected; /select runs nothing.
func revealCmd(path string) (string, []string) { return "explorer.exe", []string{"/select," + path} }
