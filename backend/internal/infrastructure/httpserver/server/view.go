package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/deckstate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/machinelist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/mapget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// maxViewAnswer caps one read's answer.
const maxViewAnswer = 4 << 20

// wireViews gives the view service what it reads this machine with, and
// this machine's home folder, which a view gets as "~".
func (s *Server) wireViews() {
	v := s.Node.Views
	if v == nil || v.Reader != nil {
		return
	}
	v.Reader = s.viewRead
	if home, err := os.UserHomeDir(); err == nil {
		v.Home = home
	}
}

// viewRead answers one read of a view (the view service's Reader), as this
// machine's own dashboard would get it: the query behind the name, asked
// on the bus here and never sent on to another machine. A view names a
// read, never a path, and there is no command behind any name. The service
// checked the view and the name, and cuts the answer to the read's shape
// afterwards.
//
// The caller is this machine's dashboard, marked as asked from another
// machine: the management API's reads are for this computer only, and the
// view password and the fixed list of reads are what stand in front of
// them here. The management pages are asked with admin scope, and that is
// why a machine needs admin scope here to view at all (node.viewScope):
// the link checks it on every view call, this one included, before the
// service is reached.
func (s *Server) viewRead(ctx context.Context, what string) ([]byte, error) {
	if !viewpass.CanRead(what) {
		return nil, errors.New("no such read")
	}
	by := access.Caller{Kind: access.KindWeb}.Holding(access.View, access.Local)
	by.FromMachine = true
	var v any
	var err error
	switch what {
	case "state":
		v, err = bus.Ask[deckstate.DeckStateQuery, model.State](ctx, s.Commands(), deckstate.DeckStateQuery{Caller: by})
	case "map":
		v, err = bus.Ask[mapget.MapGetQuery, agentmap.Map](ctx, s.Commands(), mapget.MapGetQuery{Caller: by})
	case "machines":
		var ms []machines.State
		ms, err = bus.Ask[machinelist.MachineListQuery, []machines.State](ctx, s.Commands(), machinelist.MachineListQuery{Caller: by})
		v = map[string]any{"machines": ms}
	case "accounts":
		v = map[string]any{"accounts": httpapi.AccountList()}
	default:
		if s.AdminRead == nil {
			return nil, errors.New("this machine has no management API")
		}
		v, err = s.AdminRead(ctx, what, by.Holding(access.Admin, access.Local))
	}
	if err != nil {
		return nil, err
	}
	out, err := json.Marshal(v)
	switch {
	case err != nil:
		return nil, err
	case len(out) > maxViewAnswer:
		return nil, errors.New("the answer is over the limit")
	}
	return out, nil
}
