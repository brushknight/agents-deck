package admin

import (
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/boardfile"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/boardinstall"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/boardupdate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/buildadd"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/buildremove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/portfile"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/portflash"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/portinstall"
	fwsvc "github.com/brushknight/agents-deck/backend/internal/application/services/firmware"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/boarddesk"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/firmware"
)

// Board firmware is the firmware service's (services/firmware): the
// release catalogue in hand, the jobs and the commands that start them.
// Every handler here sends a command marked Local, as the caller the
// listener checked; the checks on boards, ports and picked files stay here
// behind fwDesk, in the order they always ran.

// catalogue is the release catalogue in hand. It reads Firmware each time,
// so a test (or the demo) can swap it.
func (a *Admin) catalogue() *fwsvc.Catalogue {
	a.fwOnce.Do(a.makeFirmware)
	return a.cat
}

// firmware is the firmware service.
func (a *Admin) firmware() *fwsvc.Service {
	a.fwOnce.Do(a.makeFirmware)
	return a.fw
}

func (a *Admin) makeFirmware() {
	a.cat = fwsvc.NewCatalogue(func() fwsvc.Releases {
		if a.Firmware == nil {
			return nil
		}
		return a.Firmware
	}, time.Now, a.background)
	a.fw = fwsvc.NewService(a.jobs.book(), a.cat, a.boards().FirmwareDesk(), a.boards().Hardware())
}

// send sends a command on the management API's bus. A refusal, the bus's
// or the checks', is answered here; ok says the caller writes the result.
func send[M bus.Message, R any](a *Admin, w http.ResponseWriter, r *http.Request, m M) (R, bool) {
	res, err := bus.Send[M, R](r.Context(), a.queries(), m)
	if err != nil {
		writeCommandErr(w, err)
		return res, false
	}
	return res, true
}

// writeCommandErr answers a command that didn't run: a check's refusal as
// the API has always worded it, the bus's as 403.
func writeCommandErr(w http.ResponseWriter, err error) {
	var no *apperrors.Refusal
	switch {
	case errors.As(err, &no) && no.WithJob:
		writeJSON(w, no.Status, map[string]any{"error": no.Reason, "job": no.Job})
	case errors.As(err, &no):
		writeErr(w, no.Status, no.Reason)
	default:
		writeQueryErr(w, err)
	}
}

// ---- the routes ---------------------------------------------------------------------

// portFlash: POST /admin/v1/ports/{id}/flash {"board", "version", "source"}
// (portAction hands it over).
func (a *Admin) portFlash(w http.ResponseWriter, r *http.Request) {
	m := portflash.PortFlashCommand{Port: r.PathValue("id"), Body: r.Body, Caller: a.caller(r)}
	if job, ok := send[portflash.PortFlashCommand, fwsvc.Job](a, w, r, m); ok {
		writeJSON(w, http.StatusAccepted, job)
	}
}

// deviceUpdate: POST /admin/v1/devices/{id}/update {"version", "source"}
// (deviceAction hands it over).
func (a *Admin) deviceUpdate(w http.ResponseWriter, r *http.Request) {
	m := boardupdate.BoardUpdateCommand{Device: r.PathValue("id"), Body: r.Body, Caller: a.caller(r)}
	if job, ok := send[boardupdate.BoardUpdateCommand, fwsvc.Job](a, w, r, m); ok {
		writeJSON(w, http.StatusAccepted, job)
	}
}

// installFile: POST /admin/v1/devices/{id}/install-file {"file", "version"}.
func (a *Admin) installFile(w http.ResponseWriter, r *http.Request) {
	m := boardinstall.BoardInstallCommand{Device: r.PathValue("id"), Body: r.Body, Caller: a.caller(r)}
	if job, ok := send[boardinstall.BoardInstallCommand, fwsvc.Job](a, w, r, m); ok {
		writeJSON(w, http.StatusAccepted, job)
	}
}

// portInstallFile: POST /admin/v1/ports/{id}/install-file {"file"}.
func (a *Admin) portInstallFile(w http.ResponseWriter, r *http.Request) {
	m := portinstall.PortInstallCommand{Port: r.PathValue("id"), Body: r.Body, Caller: a.caller(r)}
	if job, ok := send[portinstall.PortInstallCommand, fwsvc.Job](a, w, r, m); ok {
		writeJSON(w, http.StatusAccepted, job)
	}
}

// firmwareFile: POST /admin/v1/devices/{id}/firmware-file. The body is the
// file itself (at most firmware.MaxFileImage); X-File-Name names it.
func (a *Admin) firmwareFile(w http.ResponseWriter, r *http.Request) {
	m := boardfile.BoardFileCommand{Device: r.PathValue("id"), File: fileBody(w, r), Size: r.ContentLength,
		FileName: r.Header.Get("X-File-Name"), Caller: a.caller(r)}
	if up, ok := send[boardfile.BoardFileCommand, any](a, w, r, m); ok {
		writeJSON(w, http.StatusOK, up)
	}
}

// portFirmwareFile: POST /admin/v1/ports/{id}/firmware-file. The body is
// the file itself; X-File-Name names it.
func (a *Admin) portFirmwareFile(w http.ResponseWriter, r *http.Request) {
	m := portfile.PortFileCommand{Port: r.PathValue("id"), File: fileBody(w, r), Size: r.ContentLength,
		FileName: r.Header.Get("X-File-Name"), Caller: a.caller(r)}
	if up, ok := send[portfile.PortFileCommand, any](a, w, r, m); ok {
		writeJSON(w, http.StatusOK, up)
	}
}

// addBuild: POST /admin/v1/firmware/builds, multipart/form-data with the
// parts manifest (the board's .manifest.json), full (the .bin) and, for a
// board with Wi-Fi, app (the .app.bin).
func (a *Admin) addBuild(w http.ResponseWriter, r *http.Request) {
	m := buildadd.BuildAddCommand{Parts: http.MaxBytesReader(w, r.Body, boarddesk.MaxBuildUpload), Size: r.ContentLength,
		ContentType: r.Header.Get("Content-Type"), Caller: a.caller(r)}
	if lb, ok := send[buildadd.BuildAddCommand, any](a, w, r, m); ok {
		writeJSON(w, http.StatusOK, lb)
	}
}

// removeBuild: DELETE /admin/v1/firmware/builds/{board}/{version}; version
// "all" removes every build of the board.
func (a *Admin) removeBuild(w http.ResponseWriter, r *http.Request) {
	m := buildremove.BuildRemoveCommand{Board: r.PathValue("board"), Version: r.PathValue("version"), Caller: a.caller(r)}
	if removed, ok := send[buildremove.BuildRemoveCommand, []string](a, w, r, m); ok {
		writeJSON(w, http.StatusOK, map[string]any{"removed": removed})
	}
}

// fileBody is an uploaded file, capped at the biggest image.
func fileBody(w http.ResponseWriter, r *http.Request) io.Reader {
	return http.MaxBytesReader(w, r.Body, firmware.MaxFileImage)
}
