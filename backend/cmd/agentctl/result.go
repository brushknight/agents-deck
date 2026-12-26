package main

import (
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/results"
)

// resultUsage is agentctl result's usage line.
const resultUsage = "usage: agentctl result <agent> [--diff | --get <path> [-o <file>]]"

// resultCmd shows what an agent left, on whichever machine it runs: its
// branch, changed files, last answer and links; --diff its changes; --get
// copies one file from its folder here. Everything another machine sent
// is cleaned of control characters before it reaches the terminal.
func resultCmd(args []string) error {
	fs := flag.NewFlagSet("result", flag.ContinueOnError)
	diff := fs.Bool("diff", false, "print the agent's changes against its last commit")
	get := fs.String("get", "", "copy this file from the agent's folder (a path inside it)")
	out := fs.String("o", "", "with --get: where to write it (default: its name, in this folder; - for stdout)")
	if err := fs.Parse(reorder(args, map[string]bool{"--get": true, "-get": true, "-o": true, "--o": true})); err != nil {
		return err
	}
	if fs.NArg() != 1 || (*diff && *get != "") || (*out != "" && *get == "") {
		return errors.New(resultUsage)
	}
	a, err := resolve(fs.Arg(0), "result")
	if err != nil {
		return err
	}
	base := "/v1/agents/" + url.PathEscape(a.ID) + "/result"
	switch {
	case *diff:
		var d results.Diff
		if err := callTimeout("GET", base+"/diff", nil, &d, 70*time.Second); err != nil {
			return err
		}
		fmt.Print(results.Clean(d.Text, results.MaxDiff, true))
		if d.Cut {
			fmt.Fprintln(os.Stderr, "(cut at 1 MB: see the rest on the agent's machine)")
		}
		return nil
	case *get != "":
		rel, err := results.CleanPath(*get)
		if err != nil {
			return fmt.Errorf("--get %s: %w", *get, err)
		}
		var f results.File
		if err := callTimeout("GET", base+"/file?path="+url.QueryEscape(rel), nil, &f, 70*time.Second); err != nil {
			return err
		}
		dest := *out
		if dest == "" {
			dest = filepath.Base(filepath.FromSlash(rel))
		}
		if dest == "-" {
			_, err := os.Stdout.Write(f.Data)
			return err
		}
		w, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) // never over a file that is there
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%s is there already: pick another name with -o", dest)
		}
		if err != nil {
			return err
		}
		if _, err := w.Write(f.Data); err != nil {
			_ = w.Close()
			return err
		}
		if err := w.Close(); err != nil {
			return err
		}
		fmt.Printf("copied %s (%d bytes) to %s\n", rel, len(f.Data), dest)
		return nil
	}
	var s results.Summary
	if err := callTimeout("GET", base, nil, &s, 70*time.Second); err != nil {
		return err
	}
	s = results.CleanSummary(s)
	where := ""
	if s.Machine != "" {
		where = " on " + s.Machine
	}
	fmt.Printf("%s%s, in %s\n", fs.Arg(0), where, s.Folder)
	switch {
	case !s.Git:
		fmt.Println("not in a git repository")
	case s.Branch != "":
		fmt.Printf("branch %s at %s\n", s.Branch, s.Head)
	default:
		fmt.Printf("no branch (at %s)\n", s.Head)
	}
	if s.Git {
		if len(s.Changed) == 0 {
			fmt.Println("no changes against the last commit")
		} else {
			fmt.Printf("changed (%d):\n", len(s.Changed)+s.More)
			for _, c := range s.Changed {
				fmt.Printf("  %-9s %s\n", c.Status, c.Path)
			}
			if s.More > 0 {
				fmt.Printf("  and %d more\n", s.More)
			}
		}
	}
	if s.Answer != "" {
		fmt.Printf("last answer: %s\n", s.Answer)
	}
	for _, l := range s.Links {
		fmt.Printf("link: %s\n", l)
	}
	return nil
}
