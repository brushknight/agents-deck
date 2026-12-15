package main

import (
	"context"
	"log"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/links"
	"github.com/brushknight/agents-deck/backend/internal/paths"
	"github.com/brushknight/agents-deck/backend/internal/traffic"
)

// linksAndMap opens the links between agents and the map's positions, and
// gives the deck's state the project index.
// needs: demoMode, st, deckModel, adm
// sets: linkBook, positions; st.Removed, deckModel.ProjectByID
func (w *wiring) linksAndMap() {
	demoMode, st, dm, adm := w.demoMode, w.st, w.deckModel, w.adm

	// Links between agents (a demo keeps them in memory); removing an agent
	// removes its links. An agent's project can be set by hand, by id.
	linkBook, err := openLinks(*demoMode)
	if err != nil {
		log.Printf("links: %v", err)
	}
	// The agent map's positions; a demo's live in memory.
	positionsPath, viewsPath := paths.Positions(), paths.MapViews()
	if *demoMode {
		positionsPath, viewsPath = "", ""
	}
	positions, err := filestore.OpenPositions(positionsPath, viewsPath)
	if err != nil {
		log.Printf("map positions: %v", err)
	}
	st.Removed = func(id string) {
		if _, err := linkBook.Drop(id); err != nil {
			log.Printf("links: removing %s's: %v", id, err)
		}
		positions.Remove(id)
	}
	dm.ProjectByID = adm
	adm.Projects() // load the project index now, not inside the first snapshot

	w.linkBook, w.positions = linkBook, positions
}

// traffic keeps who sent which call to which agent, and hands the server
// the links, the positions and MCP's project tools. Their changes go out on
// the deck's notifier from here, and every agent gets its spot on the map
// when it joins the deck.
// needs: srv, adm, linkBook, positions, countMessages
// sets: srv.Traffic, srv.Links, srv.Positions, srv.Projects
func (w *wiring) traffic() {
	srv, adm, linkBook, positions, countMessages := w.srv, w.adm, w.linkBook, w.positions, w.countMessages

	// Traffic: who sent which call to which agent, never the text; in
	// memory only (the last day, bounded), never on disk.
	srv.Traffic = traffic.New(time.Now)
	srv.Links = linkBook
	srv.Positions = positions
	events := srv.Notifier() // the links, positions and traffic tell it from now on
	placing := srv.MapService()
	w.run("map spots", func(ctx context.Context) { placing.Follow(ctx, events) })
	if countMessages != nil {
		countMessages(srv.Traffic, adm.CountMessages) // messages between Claude sessions, from transcripts
	}
	// MCP's project tools change the same list, through the same checks.
	srv.Projects = adm.MCPProjects()
}

// openLinks is the links book: in memory for a demo, else links.json in the
// data folder, saved on every change.
func openLinks(demo bool) (*links.Book, error) {
	if demo {
		return links.New(nil, nil), nil
	}
	return filestore.OpenLinks(paths.Links())
}
