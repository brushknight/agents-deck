// Command gentokens writes the deck's design tokens from
// clients/tokens/tokens.json into the two places that use them: the :root
// block of the web dashboard's settings.css (between its marker comments)
// and clients/flutter/agents_ui/lib/src/tokens/deck_tokens.dart.
//
// Run it from backend/ after editing tokens.json:
//
//	go run ./cmd/gentokens
//
// With -check it writes nothing and fails when a generated file is out of
// date. A test (gen_test.go) does the same check in go test.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

func main() {
	root := flag.String("root", "", "the repository's root (default: found from the working directory)")
	check := flag.Bool("check", false, "write nothing; fail when a generated file is out of date")
	flag.Parse()
	if err := run(*root, *check); err != nil {
		fmt.Fprintln(os.Stderr, "gentokens:", err)
		os.Exit(1)
	}
}

func run(root string, check bool) error {
	if root == "" {
		var err error
		if root, err = findRoot(); err != nil {
			return err
		}
	}
	out, err := generateAt(root)
	if err != nil {
		return err
	}
	paths := make([]string, 0, len(out))
	for p := range out {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var stale []string
	for _, p := range paths {
		full := filepath.Join(root, filepath.FromSlash(p))
		old, err := os.ReadFile(full)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if bytes.Equal(old, out[p]) {
			continue
		}
		if check {
			stale = append(stale, p)
			continue
		}
		if err := os.WriteFile(full, out[p], 0o644); err != nil {
			return err
		}
		fmt.Println("wrote", p)
	}
	if len(stale) > 0 {
		return fmt.Errorf("out of date with %s: %v; run: %s", tokensPath, stale, runCommand)
	}
	return nil
}

// generateAt reads the inputs under root and gives the generated files.
func generateAt(root string) (map[string][]byte, error) {
	tokens, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(tokensPath)))
	if err != nil {
		return nil, err
	}
	css, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(cssPath)))
	if err != nil {
		return nil, err
	}
	return generate(tokens, css)
}

// findRoot walks up from the working directory to the folder that holds
// tokens.json.
func findRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(tokensPath))); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no %s above the working directory; pass -root", tokensPath)
		}
		dir = parent
	}
}
