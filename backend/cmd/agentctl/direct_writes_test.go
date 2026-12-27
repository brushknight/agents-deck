package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// directWrites lists the CLI's direct file writes beside the service, outside
// serve and its wiring: each call to os, filestore and the few state owners
// below, in the file and function that makes it (or "(package)" for a
// package-level var), and why it may. A call made twice in one function is
// listed with "x2". A configfile.At whose file is only read (Read, Broken,
// the broken flag) isn't a write. TestDirectWritesListed is a
// tripwire for direct file writes, not a full guard: a write through a method
// or another package isn't seen. Those the CLI makes today, not on the list:
//   - install and uninstall: the login service's registration (paths.Ensure,
//     the service manager);
//   - update with the service stopped: u.Download and u.Apply replace the
//     program;
//   - flash without --board: writes a board over serial;
//   - sim: its transcript file, written in internal/infrastructure/sim;
//   - link check: a temp folder;
//   - attach: tmux new-window, or exec of tmux.
var directWrites = map[string]string{
	// The config fallback: only when the service is stopped or older than
	// POST /local/config, through config.json's one owner (configfile) and
	// accounts.Edit, which edits through it too.
	"configedit.go applyConfigEdit configfile.At": "config.json while the service is stopped",
	"configedit.go applyConfigEdit accounts.Edit": "config.json's accounts while the service is stopped",

	// agentctl devices reset: refuses while the service answers (or stops the
	// one registered to start at login first), so nothing holds these files.
	"devices_reset.go resetCertificates os.MkdirAll":        "the dated backup folder",
	"devices_reset.go copyPrivate filestore.Write":          "the backup copies, owner-only",
	"devices_reset.go resetCertificates devices.Registry{}": "devices.json through its registry: network devices leave, boards lose their Wi-Fi certificate",
	"devices_reset.go resetCertificates pki.RemoveCA":       "the CA certificate and its stored key",
	"devices_reset.go resetCertificates os.Remove":          "the network listener's certificate and key, made again on the next start",

	// agentctl link check: the deck it plays keeps its registry and audit
	// log in a temporary folder of its own, removed when the check ends
	// (link.Check used to make it; it can't build the server's core now).
	"link.go linkCheckCore devices.Registry{}": "the check's own devices.json, in its temporary folder",
	"link.go linkCheckCore devices.Audit{}":    "the check's own audit log, in its temporary folder",
	"link.go linkCheckCore os.RemoveAll x2":    "the check's temporary folder, when the check ends or fails to start",

	// agentctl doctor: a probe file, made and removed at once.
	"doctor.go writableDir os.MkdirAll":   "the data folder, if missing, to test it",
	"doctor.go writableDir os.CreateTemp": "the probe file",
	"doctor.go writableDir os.Remove":     "the probe file",

	// Files the person names on the command line.
	"main.go pair os.WriteFile":            "agentctl pair --bundle <file>: the device's bundle",
	"update.go releaseKeyCmd os.WriteFile": "agentctl release-key sign: the .sig beside the file signed",
	"result.go resultCmd os.OpenFile":      "agentctl result --get: the file copied from an agent's folder, never over one that is there",

	// The service log: a line saying what the CLI is about to do to the
	// service, and serve --log, which is the service writing its own log.
	"service.go noteInServiceLog os.OpenFile": "a line appended to the service log",
	"service.go serviceLog os.OpenFile":       "serve --log <file>: the service's own log (Windows keeps no other)",

	// The status line's marker: which limits this account last sent.
	"statusline.go reported os.MkdirAll":     "the marker's folder",
	"statusline.go reported filestore.Write": "the marker, one per account",

	// agentctl set mouse applies the setting to the tmux server at once.
	"main.go setCmd tmux.ServerDefaults": "tmux's mouse options on the running agents",
}

// The packages the scan knows, by import path (aliases count).
const internalPkg = "github.com/brushknight/agents-deck/backend/internal/"

var watched = map[string]string{
	"os": "os", internalPkg + "infrastructure/filestore": "filestore", internalPkg + "infrastructure/configfile": "configfile",
	internalPkg + "infrastructure/accounts": "accounts", internalPkg + "infrastructure/pki": "pki", internalPkg + "infrastructure/tmux": "tmux",
	internalPkg + "application/devices": "devices", internalPkg + "application/queue": "queue", internalPkg + "application/store": "store",
}

// serve.go reads the flags and config.json and hands them to the app
// (internal/app), which is the service itself, not the CLI.
var serviceFiles = map[string]bool{"serve.go": true}

// The calls that write or change state, by package and function. Any
// filestore call counts.
var writeCalls = map[string]bool{
	"os.WriteFile": true, "os.Rename": true, "os.Remove": true, "os.RemoveAll": true, "os.Create": true,
	"os.CreateTemp": true, "os.OpenFile": true, "os.Mkdir": true, "os.MkdirAll": true, "os.Chmod": true,
	"os.Symlink": true, "os.Link": true, "os.Truncate": true, "os.Chtimes": true,
	"configfile.At": true, "accounts.Edit": true, "pki.RemoveCA": true, "pki.LoadOrCreateCA": true,
	"tmux.ServerDefaults": true,
}

// The state the CLI may only reach through a value of these types.
var writeTypes = map[string]bool{"devices.Registry": true, "devices.Tokens": true, "devices.Audit": true, "queue.Queue": true, "store.Store": true}

func TestDirectWritesListed(t *testing.T) {
	found, err := scanDirectWrites(".")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for k, n := range found {
		if n > 1 {
			k = fmt.Sprintf("%s x%d", k, n)
		}
		seen[k] = true
	}
	var extra, gone []string
	for k := range seen {
		if _, ok := directWrites[k]; !ok {
			extra = append(extra, k)
		}
	}
	for k := range directWrites {
		if !seen[k] {
			gone = append(gone, k)
		}
	}
	sort.Strings(extra)
	sort.Strings(gone)
	for _, k := range extra {
		t.Errorf("the CLI writes beside the service, not listed in directWrites: %s", k)
	}
	for _, k := range gone {
		t.Errorf("listed in directWrites, no longer there (take it off): %s", k)
	}
}

// scanDirectWrites counts the write calls in dir's Go files, outside tests
// and serviceFiles, by "file function call".
func scanDirectWrites(dir string) (map[string]int, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	found := map[string]int{}
	for _, path := range files {
		f := filepath.Base(path)
		if strings.HasSuffix(f, "_test.go") || serviceFiles[f] {
			continue
		}
		af, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return nil, err
		}
		pkg := map[string]string{} // the name in this file -> the package's
		for _, im := range af.Imports {
			path, _ := strconv.Unquote(im.Path.Value)
			short, ok := watched[path]
			if !ok {
				continue
			}
			local := filepath.Base(path)
			if im.Name != nil {
				local = im.Name.Name
			}
			pkg[local] = short
		}
		for _, d := range af.Decls {
			fn := "(package)" // a package-level var's func or value counts too
			if fd, ok := d.(*ast.FuncDecl); ok {
				fn = fd.Name.Name
			}
			readOnly := configReads(d, pkg)
			ast.Inspect(d, func(n ast.Node) bool {
				name := ""
				switch x := n.(type) {
				case *ast.CallExpr:
					if sel, ok := x.Fun.(*ast.SelectorExpr); ok && !readOnly[x] {
						if id, ok := sel.X.(*ast.Ident); ok && pkg[id.Name] != "" {
							if q := pkg[id.Name] + "." + sel.Sel.Name; writeCalls[q] || pkg[id.Name] == "filestore" {
								name = q
							}
						}
					}
				case *ast.CompositeLit:
					if sel, ok := x.Type.(*ast.SelectorExpr); ok {
						if id, ok := sel.X.(*ast.Ident); ok && writeTypes[pkg[id.Name]+"."+sel.Sel.Name] {
							name = pkg[id.Name] + "." + sel.Sel.Name + "{}"
						}
					}
				}
				if name != "" {
					found[f+" "+fn+" "+name]++
				}
				return true
			})
		}
	}
	return found, nil
}

// configFileReads are config.json owner's methods that never write the
// file: reading it, and the process's own broken flag and check.
var configFileReads = map[string]bool{"Read": true, "Broken": true, "Path": true, "MarkBroken": true, "SetCheck": true}

// configReads are the configfile.At calls in d whose owner is only read:
// configfile.At(p).Broken(), or f := configfile.At(p) with every use of f
// one of configFileReads. Any other use (Edit, or f handed on) is a write.
func configReads(d ast.Decl, pkg map[string]string) map[*ast.CallExpr]bool {
	isAt := func(e ast.Expr) (*ast.CallExpr, bool) {
		c, ok := e.(*ast.CallExpr)
		if !ok {
			return nil, false
		}
		sel, ok := c.Fun.(*ast.SelectorExpr)
		if !ok {
			return nil, false
		}
		id, ok := sel.X.(*ast.Ident)
		return c, ok && pkg[id.Name] == "configfile" && sel.Sel.Name == "At"
	}
	out := map[*ast.CallExpr]bool{}
	held := map[string]*ast.CallExpr{} // f := configfile.At(p)
	ast.Inspect(d, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok && configFileReads[sel.Sel.Name] {
				if at, ok := isAt(sel.X); ok {
					out[at] = true
				}
			}
		case *ast.AssignStmt:
			if len(x.Lhs) == 1 && len(x.Rhs) == 1 {
				// Only f := configfile.At(p): with =, f may be a package
				// variable that another function edits.
				if id, ok := x.Lhs[0].(*ast.Ident); ok && x.Tok == token.DEFINE {
					if at, ok := isAt(x.Rhs[0]); ok {
						held[id.Name] = at
					}
				}
			}
		}
		return true
	})
	for v, at := range held {
		only := true
		ast.Inspect(d, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.SelectorExpr:
				if id, ok := x.X.(*ast.Ident); ok && id.Name == v {
					if !configFileReads[x.Sel.Name] {
						only = false
					}
					return false
				}
			case *ast.AssignStmt:
				if len(x.Lhs) == 1 {
					if id, ok := x.Lhs[0].(*ast.Ident); ok && id.Name == v {
						for _, r := range x.Rhs {
							ast.Inspect(r, func(m ast.Node) bool {
								if id, ok := m.(*ast.Ident); ok && id.Name == v {
									only = false
								}
								return true
							})
						}
						return false
					}
				}
			case *ast.Ident:
				if x.Name == v {
					only = false // f handed on, or used some other way
				}
			}
			return true
		})
		if only {
			out[at] = true
		}
	}
	return out
}

// The scan itself, on made-up files: aliases, a call made twice, a
// package-level func, a config.json owner only read, the wiring files and
// tests skipped, a file only named like the wiring scanned.
func TestDirectWritesScan(t *testing.T) {
	found, err := scanDirectWrites(filepath.Join("testdata", "directwrites"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{
		"cli.go (package) os.Remove":        1,
		"cli.go aliased os.WriteFile":       1,
		"cli.go aliased filestore.Write":    1,
		"cli.go twice os.Remove":            2,
		"cli.go edits configfile.At":        1,
		"cli.go handsOnHeld configfile.At":  1,
		"cli.go handsOn configfile.At":      1,
		"cli.go load configfile.At":         1,
		"cli.go wraps configfile.At":        1,
		"cli.go owners devices.Registry{}":  1,
		"cli.go owners tmux.ServerDefaults": 1,
		"wire_zz.go notWiring os.WriteFile": 1,
	}
	if fmt.Sprint(found) != fmt.Sprint(want) {
		t.Errorf("scan:\n got %v\nwant %v", found, want)
	}
}
