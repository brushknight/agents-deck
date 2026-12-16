package admin

import (
	"context"
	"path/filepath"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/boarddesk"
)

// The boards desk's state, as the tests here look at it (the desk is
// infrastructure/boarddesk since M04b).

func (a *Admin) registeredPorts() []boardlink.PortConfig { return a.boards().RegisteredPorts() }

func (a *Admin) setRegisteredPorts(fn func([]boardlink.PortConfig) []boardlink.PortConfig) error {
	return a.boards().SetRegisteredPorts(fn)
}

func (a *Admin) registered(path string) bool           { return a.boards().Registered(path) }
func (a *Admin) ignored() map[string]bool              { return a.boards().Ignored() }
func (a *Admin) setIgnored(path string, on bool) error { return a.boards().SetIgnored(path, on) }
func (a *Admin) held(path string) bool                 { return a.boards().Held(path) }
func (a *Admin) release(ctx context.Context, path string) error {
	return a.boards().Hardware().Hold(ctx, path)
}
func (a *Admin) lend(ctx context.Context, path string, d time.Duration) error {
	return a.boards().Lend(ctx, path, d)
}
func (a *Admin) setLabel(id, name string) error { return a.boards().SetLabel(id, name) }
func (a *Admin) labelsPath() string             { return filepath.Join(a.DataDir, "device-names.json") }

func portID(path string) string { return boarddesk.PortID(path) }
