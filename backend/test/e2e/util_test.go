//go:build e2e

package e2e

import "os"

func readFile(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

func statFile(path string) (os.FileInfo, error) { return os.Stat(path) }
