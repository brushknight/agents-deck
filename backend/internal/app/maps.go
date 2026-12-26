package app

import (
	"context"
	"log"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/links"
	"github.com/brushknight/agents-deck/backend/internal/domain/traffic"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/admin"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
)

// MapDeps is what the links and the map need.
type MapDeps struct {
	Demo    bool
	Store   *store.Store
	Deck    *deck.Model
	Admin   *admin.Admin
	Records *RecordsModule // the shared feed keeps the links and the map, when there is one
}

// MapModule is the links between agents and the map's positions. It sets
// Store.Removed and the deck's project index (Deck.ProjectByID).
type MapModule struct {
	Links     *links.Book
	Positions *agentmap.Positions
}

// NewMapModule opens the links between agents and the map's positions,
// and gives the deck's state the project index.
func NewMapModule(d MapDeps) *MapModule {
	st, dm, adm := d.Store, d.Deck, d.Admin

	// Links between agents, on the shared feed (a demo keeps them in
	// memory, a deck whose feed is off in links.json); removing an agent
	// removes its links. An agent's project can be set by hand, by id.
	linkBook := d.Records.openLinks()
	if linkBook == nil {
		var err error
		if linkBook, err = openLinks(d.Demo); err != nil {
			log.Printf("links: %v", err)
		}
	}
	// The agent map's positions, on the shared feed too; a demo's live in
	// memory, those of a deck whose feed is off in positions.json.
	positions := d.Records.openPositions()
	if positions == nil {
		positionsPath, viewsPath := paths.Positions(), paths.MapViews()
		if d.Demo {
			positionsPath, viewsPath = "", ""
		}
		var err error
		if positions, err = filestore.OpenPositions(positionsPath, viewsPath); err != nil {
			log.Printf("map positions: %v", err)
		}
	}
	st.Removed = func(id string) {
		if _, err := linkBook.Drop(id); err != nil {
			log.Printf("links: removing %s's: %v", id, err)
		}
		positions.Remove(id)
	}
	dm.ProjectByID = adm
	adm.Projects() // load the project index now, not inside the first snapshot

	return &MapModule{Links: linkBook, Positions: positions}
}

func (a *App) wireMap() {
	a.maps = NewMapModule(MapDeps{Demo: a.cfg.Demo, Store: a.agents.Store, Deck: a.agents.Deck, Admin: a.admin.Admin, Records: a.records})
}

// traffic keeps who sent which call to which agent, and hands the server
// the links, the positions and MCP's project tools (Server.Traffic,
// Server.Links, Server.Positions, Server.Projects). Their changes go out
// on the deck's notifier from here, and every agent gets its spot on the
// map when it joins the deck.
func (m *MapModule) traffic(r *runner, srv *server.Server, adm *admin.Admin, countMessages func(*traffic.Log, func() bool)) {
	// Traffic: who sent which call to which agent, never the text; in
	// memory only (the last day, bounded), never on disk.
	srv.Traffic = traffic.New(time.Now)
	srv.Links = m.Links
	srv.Positions = m.Positions
	events := srv.Notifier() // the links, positions and traffic tell it from now on
	placing := srv.MapService()
	r.run("map spots", func(ctx context.Context) { placing.Follow(ctx, events) })
	if countMessages != nil {
		countMessages(srv.Traffic, adm.CountMessages) // messages between Claude sessions, from transcripts
	}
	// MCP's project tools change the same list, through the same checks.
	srv.Projects = adm.MCPProjects()
}

func (a *App) wireTraffic() {
	a.maps.traffic(&a.runner, a.web.Server, a.admin.Admin, a.agents.CountMessages)
}

// openLinks is the links book: in memory for a demo, else links.json in the
// data folder, saved on every change.
func openLinks(demo bool) (*links.Book, error) {
	if demo {
		return links.New(nil, nil), nil
	}
	return filestore.OpenLinks(paths.Links())
}
