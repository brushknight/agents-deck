package admin

import (
	"context"
	"net/http"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/updateapply"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/updatecheck"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/updateget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/installer"
	fwsvc "github.com/brushknight/agents-deck/backend/internal/application/services/firmware"
	updatesvc "github.com/brushknight/agents-deck/backend/internal/application/services/update"
	rule "github.com/brushknight/agents-deck/backend/internal/domain/firmware"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/firmware"
)

// cachedCatalog is the last catalog read, without asking the network.
func (a *Admin) cachedCatalog() (*rule.Catalog, string) { return a.catalogue().Cached() }

// refreshCatalog reads the latest release's catalog in the background when
// the one in hand is old (lists never wait for the network).
func (a *Admin) refreshCatalog() { a.catalogue().Refresh() }

// loadCatalog reads the latest release's catalog now.
func (a *Admin) loadCatalog(ctx context.Context) (rule.Catalog, error) {
	return a.catalogue().Load(ctx)
}

// releaseKey: whether this build can check downloads (and so install them).
func (a *Admin) releaseKey() bool {
	switch c := a.Firmware.(type) {
	case *firmware.Client:
		return c.Releases != nil && c.Releases.HasKey()
	case interface{ HasReleaseKey() bool }: // the demo's
		return c.HasReleaseKey()
	}
	return a.Firmware != nil
}

// firmwareCatalog: GET /admin/v1/firmware.
func (a *Admin) firmwareCatalog(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	cat, err := a.loadCatalog(ctx)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "couldn't read the firmware list of the latest release: "+err.Error())
		return
	}
	boards := cat.Boards
	if boards == nil {
		boards = []rule.Board{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": cat.Version, "boards": boards, "releaseKey": a.releaseKey()})
}

// ---- the app's own updates ---------------------------------------------------------

// The update page is the update service's (services/update): every handler
// asks its query or sends its command marked Local, as the caller the
// listener checked.

// updates is the update service, made at first use: it keeps when the deck
// last looked, for the page and the daily check alike.
func (a *Admin) updates() *updatesvc.Service {
	a.updOnce.Do(func() {
		a.upd = updatesvc.NewService(updatesvc.Deps{
			Installer:  func() installer.Installer { return a.Updater },
			Current:    func() (string, string) { return a.Version, a.Install },
			Config:     adminConfig{a},
			Jobs:       a.jobs.book(),
			ReleaseKey: a.releaseKey,
			Catalogue: func(ctx context.Context) {
				if a.Firmware != nil {
					_, _ = a.loadCatalog(ctx)
				}
			},
			Background: a.background,
			Now:        time.Now,
		})
	})
	return a.upd
}

// RunUpdates checks for updates shortly after start (FirstCheck) and then
// daily (CheckEvery), as the update mode says ("off" never checks), until
// ctx ends.
func (a *Admin) RunUpdates(ctx context.Context) { a.updates().Run(ctx, a.FirstCheck, a.CheckEvery) }

// updateState: GET /admin/v1/update.
func (a *Admin) updateState(w http.ResponseWriter, r *http.Request) {
	v, err := bus.Ask[updateget.UpdateGetQuery, updatesvc.View](r.Context(), a.queries(), updateget.UpdateGetQuery{Caller: a.caller(r)})
	if err != nil {
		writeQueryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// updateCheck: POST /admin/v1/update/check. It answers the state once the
// release is read; a download that follows runs on.
func (a *Admin) updateCheck(w http.ResponseWriter, r *http.Request) {
	m := updatecheck.UpdateCheckCommand{Caller: a.caller(r)}
	if v, ok := send[updatecheck.UpdateCheckCommand, updatesvc.View](a, w, r, m); ok {
		writeJSON(w, http.StatusOK, v)
	}
}

// updateApply: POST /admin/v1/update/apply downloads (if needed) and
// installs the latest release as a job. The service restarts at the end.
func (a *Admin) updateApply(w http.ResponseWriter, r *http.Request) {
	m := updateapply.UpdateApplyCommand{Caller: a.caller(r)}
	if j, ok := send[updateapply.UpdateApplyCommand, fwsvc.Job](a, w, r, m); ok {
		writeJSON(w, http.StatusAccepted, j)
	}
}
