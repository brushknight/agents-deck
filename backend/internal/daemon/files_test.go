package daemon

import "github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"

// The daemon's files on disk, as serve sets them.
func init() { Files = filestore.JSON{} }
