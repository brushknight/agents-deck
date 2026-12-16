// Package settingsget is the query for every setting of this computer's
// deck, as the Settings page and agentctl settings show them. It works on
// this computer only: the management API is never on the network listener,
// and the bus refuses it from the network all the same.
package settingsget

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// SettingsGetQuery asks for every setting as one document.
type SettingsGetQuery struct {
	Caller access.Caller // set by the transport
}

func (SettingsGetQuery) Name() string            { return "GET /admin/v1/settings" }
func (SettingsGetQuery) Need() access.Scope      { return access.Admin }
func (SettingsGetQuery) Surface() access.Surface { return access.Local }
func (c SettingsGetQuery) By() access.Caller     { return c.Caller }
