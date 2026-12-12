package filestore

import "github.com/brushknight/agents-deck/backend/internal/application/ports/out/statefile"

// JSON is the state file store (statefile.Store) on disk: ReadJSON and
// WriteJSON.
type JSON struct{}

var _ statefile.Store = JSON{}

func (JSON) ReadJSON(path string, v any) error  { return ReadJSON(path, v) }
func (JSON) WriteJSON(path string, v any) error { return WriteJSON(path, v) }

// Is makes every *BadError match statefile.ErrSetAside: the file could not
// be read (moved aside, or not even that). The caller starts without it,
// on the safe side.
func (e *BadError) Is(target error) bool { return target == statefile.ErrSetAside }
