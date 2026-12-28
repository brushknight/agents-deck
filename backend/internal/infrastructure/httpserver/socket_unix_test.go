//go:build !windows

package httpserver

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A socket in a folder others can write to (someone could put their own in
// its place) is refused, before anything listens.
func TestServeUnixRefusesAFolderOthersWriteTo(t *testing.T) {
	dir, err := os.MkdirTemp("", "u") // short: a socket path has a length limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0o1777); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "s")
	err = ServeUnix(context.Background(), path, http.NotFoundHandler())
	if err == nil || !strings.Contains(err.Error(), "open to other users") {
		t.Fatalf("ServeUnix in a 1777 folder: %v", err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("a socket was made")
	}
	long := filepath.Join(dir, strings.Repeat("s", 120))
	if err := ServeUnix(context.Background(), long, http.NotFoundHandler()); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("a too-long path: %v", err)
	}
}
