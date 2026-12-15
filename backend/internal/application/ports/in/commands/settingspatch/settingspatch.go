// Package settingspatch is the command that changes settings (the Settings
// page, agentctl settings): only the keys given change. It works on this
// computer only: the management API is never on the network listener, and
// the bus refuses it from the network all the same.
package settingspatch

import (
	"io"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// SettingsPatchCommand changes the settings its body names.
type SettingsPatchCommand struct {
	Body   io.Reader     // the JSON body; read only once the bus let it through
	Caller access.Caller // set by the transport
}

func (SettingsPatchCommand) Name() string            { return "PATCH /admin/v1/settings" }
func (SettingsPatchCommand) Need() access.Scope      { return access.Admin }
func (SettingsPatchCommand) Surface() access.Surface { return access.Local }
func (c SettingsPatchCommand) By() access.Caller     { return c.Caller }
