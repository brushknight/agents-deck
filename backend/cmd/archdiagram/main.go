// Command archdiagram writes docs/architecture/layers.md: the backend's
// layers and the imports between its packages, drawn with Mermaid from the
// code and the layer table in internal/archtest.
//
// Run it from backend/ after adding, moving or rewiring a package:
//
//	go run ./cmd/archdiagram
//
// With -check it writes nothing and fails when the page is out of date. A
// test in internal/archtest does the same check in go test.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/brushknight/agents-deck/backend/internal/archtest"
)

func main() {
	root := flag.String("root", ".", "the backend's folder, the one with go.mod")
	check := flag.Bool("check", false, "write nothing; fail when the page is out of date")
	flag.Parse()
	if err := run(*root, *check); err != nil {
		fmt.Fprintln(os.Stderr, "archdiagram:", err)
		os.Exit(1)
	}
}

func run(root string, check bool) error {
	path, out, err := archtest.DiagramFile(root)
	if err != nil {
		return err
	}
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if bytes.Equal(old, out) {
		return nil
	}
	if check {
		return fmt.Errorf("%s is out of date with the code; run: %s", archtest.DiagramPath, archtest.DiagramCommand)
	}
	if err := os.WriteFile(path, out, 0o644); err != nil {
		return err
	}
	fmt.Println("wrote", archtest.DiagramPath)
	return nil
}
