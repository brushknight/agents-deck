// A made-up CLI file for TestDirectWritesScan: never built.
package main

import (
	"os"
	osx "os"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/configfile"
	fs "github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
)

var later = func() { _ = os.Remove("a") }

func aliased() {
	_ = osx.WriteFile("a", nil, 0o600)
	_ = fs.Write("a", nil)
}

func twice() {
	_ = os.Remove("a")
	_ = os.Remove("b")
}

func readsOnly() {
	f := configfile.At("a")
	f.MarkBroken(nil)
	_ = configfile.At("a").Broken()
	_, _ = os.ReadFile("a")
}

func edits() {
	f := configfile.At("a")
	_ = f.Edit(nil)
}

func handsOn() { use(configfile.At("a")) }

func handsOnHeld() {
	f := configfile.At("a")
	f.MarkBroken(nil)
	use(f)
}

var cf *configfile.File

// Held in a package variable: save edits it, so the At counts.
func load() {
	cf = configfile.At("a")
	_ = cf.Broken()
}

func save() { _ = cf.Edit(nil) }

// Handed through wrap, which may write.
func wraps() {
	f := configfile.At("a")
	f = wrap(f)
	f.MarkBroken(nil)
}

func owners() {
	_ = &devices.Registry{}
	tmux.ServerDefaults("a")
}
