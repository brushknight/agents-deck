// Package datafolderopen is the command that shows the service's data folder (its log
// and settings) in the file manager of this computer.
// It works on this computer only: the management API is never on the
// network listener, and the bus refuses it from the network all the same.
package datafolderopen

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// DataFolderOpenCommand opens the data folder.
type DataFolderOpenCommand struct {
	Caller access.Caller // set by the transport
}

func (DataFolderOpenCommand) Name() string            { return "POST /admin/v1/open-data-folder" }
func (DataFolderOpenCommand) Need() access.Scope      { return access.Admin }
func (DataFolderOpenCommand) Surface() access.Surface { return access.Local }
func (c DataFolderOpenCommand) By() access.Caller     { return c.Caller }
