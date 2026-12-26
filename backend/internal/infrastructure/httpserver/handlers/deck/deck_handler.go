// Package deck holds the API's routes for the deck as a whole: its state,
// the order of its tiles, the magic trick, hats, the live sessions it can
// add, restoring lost agents, and the Claude accounts.
package deck

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/deckorder"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/hatset"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/magicview"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/sessionadd"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/sessionsrestore"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/stashtake"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/deckstate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/hatlist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/sessionlist"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// Routes puts the deck's routes on mux, sending on the bus b gives.
func Routes(mux *http.ServeMux, b func() *bus.Bus) {
	mux.HandleFunc("GET /v1/state", func(w http.ResponseWriter, r *http.Request) {
		st, err := bus.Ask[deckstate.DeckStateQuery, model.State](r.Context(), b(), deckstate.DeckStateQuery{Caller: httpapi.Caller(r)})
		if err != nil {
			httpapi.Act(w, err)
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, st)
	})
	mux.HandleFunc("POST /v1/stash", func(w http.ResponseWriter, r *http.Request) { postStash(b(), w, r) })
	mux.HandleFunc("POST /v1/magic/view", func(w http.ResponseWriter, r *http.Request) { postMagicView(b(), w, r) })
	mux.HandleFunc("POST /v1/order", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			IDs []string `json:"ids"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16384)).Decode(&body); err != nil || len(body.IDs) == 0 {
			httpapi.WriteError(w, http.StatusBadRequest, apperrors.OrderBodyHelp)
			return
		}
		httpapi.Send(b(), w, r, deckorder.DeckOrderCommand{IDs: body.IDs, Caller: httpapi.Caller(r)})
	})
	mux.HandleFunc("GET /v1/hats", func(w http.ResponseWriter, r *http.Request) {
		l, err := bus.Ask[hatlist.HatListQuery, agentsvc.HatList](r.Context(), b(), hatlist.HatListQuery{Caller: httpapi.Caller(r)})
		if err != nil {
			httpapi.Act(w, err)
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, httpapi.HatsBody(l))
	})
	mux.HandleFunc("POST /v1/hats", func(w http.ResponseWriter, r *http.Request) {
		var body httpapi.HatBody
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil || body.Folder == "" {
			httpapi.WriteError(w, http.StatusBadRequest, apperrors.FolderHatBodyHelp)
			return
		}
		httpapi.Send(b(), w, r, hatset.HatSetCommand{Folder: body.Folder, Shape: body.Shape, Color: body.Color, Auto: body.Auto, Caller: httpapi.Caller(r)})
	})
	mux.HandleFunc("GET /v1/live", func(w http.ResponseWriter, r *http.Request) {
		l, err := bus.Ask[sessionlist.SessionListQuery, any](r.Context(), b(), sessionlist.SessionListQuery{Caller: httpapi.Caller(r)})
		if err != nil {
			httpapi.Act(w, err)
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"sessions": l})
	})
	mux.HandleFunc("POST /v1/live/{session}/add", func(w http.ResponseWriter, r *http.Request) {
		body := struct {
			Slot *int `json:"slot"`
		}{}
		_ = json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&body) // optional
		slot := -1
		if body.Slot != nil && *body.Slot >= 0 && *body.Slot <= store.MaxSlot {
			slot = *body.Slot
		}
		httpapi.Send(b(), w, r, sessionadd.SessionAddCommand{SessionID: r.PathValue("session"), Slot: slot, Caller: httpapi.Caller(r)})
	})
	mux.HandleFunc("POST /v1/restore", func(w http.ResponseWriter, r *http.Request) {
		body := struct {
			IDs []string `json:"ids"`
		}{}
		// The body is optional, but one past the limit is refused: cut short,
		// its list would read as none, and none restores every lost agent.
		raw, _ := io.ReadAll(io.LimitReader(r.Body, apperrors.RestoreBodyMax+1))
		if len(raw) > apperrors.RestoreBodyMax {
			httpapi.WriteError(w, http.StatusBadRequest, apperrors.RestoreBodyHelp)
			return
		}
		_ = json.NewDecoder(bytes.NewReader(raw)).Decode(&body) // optional
		res, err := bus.Send[sessionsrestore.SessionsRestoreCommand, any](r.Context(), b(),
			sessionsrestore.SessionsRestoreCommand{IDs: body.IDs, Caller: httpapi.Caller(r)})
		if err != nil {
			httpapi.Act(w, err)
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"results": res})
	})
	mux.HandleFunc("GET /v1/accounts", func(w http.ResponseWriter, r *http.Request) {
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"accounts": httpapi.AccountList()})
	})
}

// postStash: POST /v1/stash {"ids": [...]} or {"all": true}, from the
// magic trick's receiver: take those agents, or the ones the giver shows;
// {"ids": []} gives them back (this computer may give them back too).
func postStash(b *bus.Bus, w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []string `json:"ids"`
		All bool     `json:"all"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil || body.IDs == nil && !body.All {
		httpapi.WriteError(w, http.StatusBadRequest, apperrors.StashBodyHelp)
		return
	}
	if len(body.IDs) > apperrors.StashMax {
		httpapi.WriteError(w, http.StatusBadRequest, apperrors.StashTooMany)
		return
	}
	httpapi.Send(b, w, r, stashtake.StashTakeCommand{IDs: body.IDs, All: body.All, Caller: httpapi.Caller(r)})
}

// postMagicView: POST /v1/magic/view {"ids": [...]}, from the giver: the
// agents it shows now. From anyone else, ignored.
func postMagicView(b *bus.Bus, w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil || body.IDs == nil {
		httpapi.WriteError(w, http.StatusBadRequest, apperrors.MagicBodyHelp)
		return
	}
	if len(body.IDs) > apperrors.StashMax {
		body.IDs = body.IDs[:apperrors.StashMax]
	}
	httpapi.Send(b, w, r, magicview.MagicViewCommand{IDs: body.IDs, Caller: httpapi.Caller(r)})
}
