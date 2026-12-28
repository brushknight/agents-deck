package admin

import (
	"context"
	"errors"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/devicelist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/mcpget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/portlist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/projectlist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/settingsget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/systemget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/updateget"
	devicesvc "github.com/brushknight/agents-deck/backend/internal/application/services/device"
	diagsvc "github.com/brushknight/agents-deck/backend/internal/application/services/diagnostics"
	projectsvc "github.com/brushknight/agents-deck/backend/internal/application/services/project"
	settingssvc "github.com/brushknight/agents-deck/backend/internal/application/services/settings"
	updatesvc "github.com/brushknight/agents-deck/backend/internal/application/services/update"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// ViewReads are the reads of the management API another machine's view can
// make (domain/viewpass has the whole list, and the fields of each).
var ViewReads = []string{"agents", "devices", "mcp", "ports", "projects", "settings", "system", "update"}

// ViewRead answers one of ViewReads for by: what the page's GET answers,
// asked as the same query on the bus. It only asks: there is no command
// behind any name. The view service checks the view and the name before
// this, and cuts the answer to the fields a view may have after it.
func (a *Admin) ViewRead(ctx context.Context, what string, by access.Caller) (any, error) {
	b := a.queries()
	switch what {
	case "system":
		return bus.Ask[systemget.SystemGetQuery, diagsvc.System](ctx, b, systemget.SystemGetQuery{Caller: by})
	case "settings":
		return bus.Ask[settingsget.SettingsGetQuery, settingssvc.Settings](ctx, b, settingsget.SettingsGetQuery{Caller: by})
	case "update":
		return bus.Ask[updateget.UpdateGetQuery, updatesvc.View](ctx, b, updateget.UpdateGetQuery{Caller: by})
	case "projects":
		return bus.Ask[projectlist.ProjectListQuery, projectsvc.Listed](ctx, b, projectlist.ProjectListQuery{Caller: by})
	case "devices":
		return bus.Ask[devicelist.DeviceListQuery, any](ctx, b, devicelist.DeviceListQuery{Caller: by})
	case "ports":
		return bus.Ask[portlist.PortListQuery, any](ctx, b, portlist.PortListQuery{Caller: by})
	case "mcp":
		return bus.Ask[mcpget.MCPGetQuery, devicesvc.MCPInfo](ctx, b, mcpget.MCPGetQuery{Caller: by})
	case "agents":
		return a.agentsPage(), nil
	}
	return nil, errors.New("no such read")
}
