//go:build !windows

package main

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/testguard"
)

// commandsInMain is every command main dispatches on, read from its
// switch, so a command added later is in the test without a word here.
func commandsInMain(t *testing.T) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		fn, ok := n.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "main" {
			return true
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			sw, ok := n.(*ast.SwitchStmt)
			if !ok {
				return true
			}
			if id, ok := sw.Tag.(*ast.Ident); !ok || id.Name != "cmd" {
				return true
			}
			for _, c := range sw.Body.List {
				for _, e := range c.(*ast.CaseClause).List {
					if lit, ok := e.(*ast.BasicLit); ok {
						s, _ := strconv.Unquote(lit.Value)
						out = append(out, s)
					}
				}
			}
			return false
		})
		return false
	})
	sort.Strings(out)
	if len(out) < 40 {
		t.Fatalf("read only %d commands from main's switch", len(out))
	}
	return out
}

// subcommands of the commands that have them, as the help lists them.
var subcommands = map[string][]string{
	"machines":  {"invite", "join", "remove", "resolve", "leave", "waiting", "cancel", "start-on"},
	"devices":   {"revoke", "approve", "remove", "scope", "rename", "update", "reset", "uplink"},
	"link":      {"ports", "add", "rm", "wifi", "pair", "update", "sim", "check"},
	"mcp":       {"token"},
	"cpu":       {"limit", "schedule"},
	"firmware":  {"ls", "add", "rm"},
	"telegram":  {"setup", "chats", "link", "unlink"},
	"sim":       {"start", "stop"},
	"accounts":  {"add", "default", "rm"},
	"bluetooth": {"scan", "ls", "add"},
	"ports":     {"register", "identify", "forget"},
	"set":       {"hat", "term", "mouse"},
	"settings":  {"cpuGuard"},
	"pair":      {"phone"},
	"result":    {"k3f9a2"},
	"restart":   {"k3f9a2"},
}

// Every command and subcommand of agentctl, with -h or --help anywhere
// before "--", prints its help and does nothing: no call to the service
// (a fake one that counts them), no file in the data folder, no service
// started, no code made. agentctl machines invite --help once made a
// real join code.
func TestHelpFlagNeverActs(t *testing.T) {
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go tool to build agentctl")
	}
	bin := t.TempDir()
	if out, err := exec.Command(gobin, "build", "-o", filepath.Join(bin, "agentctl"), ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte("#!/bin/sh\necho 'test: no tmux here' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := os.MkdirTemp(os.Getenv("TMPDIR"), "h") // short: the socket path has a limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(data) })
	home := t.TempDir()
	t.Setenv("AGENTSTERM_HOME", data) // for paths.Socket only; the runs get their own env
	sock := paths.Socket()
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var last atomic.Value
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		last.Store(r.Method + " " + r.URL.Path)
		http.Error(w, `{"error":"a test service: nothing here"}`, http.StatusTeapot)
	})}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	env := []string{"AGENTSTERM_HOME=" + data, "HOME=" + home, "PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"AGENTSTERM_TMUX_SOCKET=agentsdeck-test-help-" + strconv.Itoa(os.Getpid()), "TMPDIR=" + os.Getenv("TMPDIR"), "AGENTS_DECK_BLE_HELPER=none"}
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); k == testguard.Env || strings.HasPrefix(k, "GO") {
			env = append(env, kv)
		}
	}
	files := func() string {
		var names []string
		_ = filepath.Walk(data, func(p string, _ os.FileInfo, _ error) error { names = append(names, p); return nil })
		return strings.Join(names, "\n")
	}
	before := files()

	var runs [][]string
	for _, c := range commandsInMain(t) {
		if noHelpCheck[c] || c == "help" || c == "-h" || c == "-help" || c == "--help" {
			continue
		}
		runs = append(runs, []string{c, "--help"}, []string{c, "-h"}, []string{c, "-help"})
		for _, s := range subcommands[c] {
			runs = append(runs, []string{c, s, "--help"}, []string{c, s, "x", "-h"})
		}
	}
	for _, args := range runs {
		name := strings.Join(args, " ")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		cmd := exec.CommandContext(ctx, filepath.Join(bin, "agentctl"), args...)
		cmd.Env = env
		cmd.Stdin = strings.NewReader("") // nothing to read: a prompt would end at once
		out, err := cmd.CombinedOutput()
		timedOut := ctx.Err() == context.DeadlineExceeded
		cancel()
		if timedOut {
			t.Errorf("agentctl %s: still running after 10 s (it acted instead of printing help)", name)
			continue
		}
		if err != nil {
			t.Errorf("agentctl %s: %v\n%s", name, err, out)
		}
		if n := calls.Load(); n != 0 {
			t.Errorf("agentctl %s called the service: %d calls, the last %v", name, n, last.Load())
			calls.Store(0)
		}
		if !strings.Contains(string(out), "agentctl") {
			t.Errorf("agentctl %s printed no help:\n%s", name, out)
		}
		if now := files(); now != before {
			t.Errorf("agentctl %s changed the data folder:\n%s", name, now)
			before = now
		}
	}
	// After "--" help isn't shown, and the shell's completion of --help
	// still completes.
	if !wantsHelp([]string{"x", "--help"}) || wantsHelp([]string{"--", "--help"}) || !noHelpCheck["__complete"] {
		t.Error("wantsHelp")
	}
}

// The help for a command is its own entries, and aliases find them.
func TestHelpForACommand(t *testing.T) {
	if h := helpFor("machines"); !strings.HasPrefix(h, "  agentctl machines ") || strings.Contains(h, "agentctl telegram") {
		t.Errorf("machines:\n%s", h)
	}
	if helpFor("machine") != helpFor("machines") {
		t.Error("the alias machine")
	}
	if h := helpFor("link"); !strings.Contains(h, "agentctl link wifi") {
		t.Errorf("link:\n%s", h)
	}
}

// -help, as Go's flag package takes it, is help too: install and uninstall
// take no arguments, and "agentctl uninstall -help" uninstalled.
func TestSingleDashHelp(t *testing.T) {
	for _, a := range []string{"-help", "-h", "--help"} {
		if !wantsHelp([]string{a}) {
			t.Errorf("%s is not taken as help", a)
		}
	}
	for _, cmd := range []string{"install", "uninstall"} {
		if err := noArgs(cmd, []string{"--now"}); err == nil {
			t.Errorf("%s takes an argument it doesn't know", cmd)
		}
		if err := noArgs(cmd, nil); err != nil {
			t.Errorf("%s: %v", cmd, err)
		}
	}
}
