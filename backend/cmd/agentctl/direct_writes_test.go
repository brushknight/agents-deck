package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// directWrites is everything the CLI writes or changes itself, beside the
// service, outside serve and its wiring: each call, in the file and function
// that makes it, and why it may. A new one fails TestDirectWritesListed until
// it is added here, so each is a decision.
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

	// agentctl doctor: a probe file, made and removed at once.
	"doctor.go writableDir os.MkdirAll":   "the data folder, if missing, to test it",
	"doctor.go writableDir os.CreateTemp": "the probe file",
	"doctor.go writableDir os.Remove":     "the probe file",

	// Files the person names on the command line.
	"main.go pair os.WriteFile":            "agentctl pair --bundle <file>: the device's bundle",
	"update.go releaseKeyCmd os.WriteFile": "agentctl release-key sign: the .sig beside the file signed",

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

// The calls that write or change state, by package and function. Any
// filestore call counts.
var writeCalls = map[string]bool{
	"os.WriteFile": true, "os.Rename": true, "os.Remove": true, "os.RemoveAll": true, "os.Create": true,
	"os.CreateTemp": true, "os.OpenFile": true, "os.Mkdir": true, "os.MkdirAll": true, "os.Chmod": true,
	"os.Symlink": true, "os.Link": true, "os.Truncate": true, "os.Chtimes": true,
	"configfile.At": true, "accounts.Edit": true, "pki.RemoveCA": true, "pki.LoadOrCreateCA": true,
	"tmux.ServerDefaults": true, "tmux.Run": true,
}

// The state the CLI may only reach through a value of these types.
var writeTypes = map[string]bool{"devices.Registry": true, "devices.Tokens": true, "devices.Audit": true, "queue.Queue": true, "store.Store": true}

func TestDirectWritesListed(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	found := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "serve.go" || strings.HasPrefix(f, "wire_") {
			continue // the service itself
		}
		af, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range af.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fd, func(n ast.Node) bool {
				name := ""
				switch x := n.(type) {
				case *ast.CallExpr:
					if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
						if id, ok := sel.X.(*ast.Ident); ok && (writeCalls[id.Name+"."+sel.Sel.Name] || id.Name == "filestore") {
							name = id.Name + "." + sel.Sel.Name
						}
					}
				case *ast.CompositeLit:
					if sel, ok := x.Type.(*ast.SelectorExpr); ok {
						if id, ok := sel.X.(*ast.Ident); ok && writeTypes[id.Name+"."+sel.Sel.Name] {
							name = id.Name + "." + sel.Sel.Name + "{}"
						}
					}
				}
				if name != "" {
					found[f+" "+fd.Name.Name+" "+name] = true
				}
				return true
			})
		}
	}
	var extra, gone []string
	for k := range found {
		if _, ok := directWrites[k]; !ok {
			extra = append(extra, k)
		}
	}
	for k := range directWrites {
		if !found[k] {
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
