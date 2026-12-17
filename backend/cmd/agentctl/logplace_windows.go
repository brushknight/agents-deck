package main

import "os"

// devInode: no systemd journal on Windows.
func devInode(os.FileInfo) string { return "" }
