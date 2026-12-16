package boarddesk

import (
	"context"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/boardfile"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/boardinstall"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/boardupdate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/buildadd"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/buildremove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/portfile"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/portflash"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/portinstall"
	fwsvc "github.com/brushknight/agents-deck/backend/internal/application/services/firmware"
)

// fwDesk is the checks each firmware command makes here (fwsvc.Desk), in
// the order they always ran.
type fwDesk struct{ a *Desk }

var _ fwsvc.Desk = fwDesk{}

func (d fwDesk) PortFlash(ctx context.Context, c portflash.PortFlashCommand) (fwsvc.Plan, error) {
	return d.a.planPortFlash(ctx, c)
}

func (d fwDesk) BoardUpdate(ctx context.Context, c boardupdate.BoardUpdateCommand) (fwsvc.Plan, error) {
	return d.a.planDeviceUpdate(ctx, c)
}

func (d fwDesk) BoardInstall(_ context.Context, c boardinstall.BoardInstallCommand) (fwsvc.Plan, error) {
	return d.a.planInstallFile(c)
}

func (d fwDesk) PortInstall(_ context.Context, c portinstall.PortInstallCommand) (fwsvc.Plan, error) {
	return d.a.planPortInstallFile(c)
}

func (d fwDesk) BoardFile(_ context.Context, c boardfile.BoardFileCommand) (any, error) {
	return d.a.takeFirmwareFile(c)
}

func (d fwDesk) PortFile(_ context.Context, c portfile.PortFileCommand) (any, error) {
	return d.a.takePortFirmwareFile(c)
}

func (d fwDesk) BuildAdd(_ context.Context, c buildadd.BuildAddCommand) (any, error) {
	return d.a.takeBuild(c)
}

func (d fwDesk) BuildRemove(_ context.Context, c buildremove.BuildRemoveCommand) ([]string, error) {
	return d.a.dropBuild(c)
}
