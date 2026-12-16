package admin

import (
	"net/http"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/devicechange"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/portchange"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/buildlist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/devicelist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/portlist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	boardsvc "github.com/brushknight/agents-deck/backend/internal/application/services/boards"
	devicesvc "github.com/brushknight/agents-deck/backend/internal/application/services/device"
	fwsvc "github.com/brushknight/agents-deck/backend/internal/application/services/firmware"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/boarddesk"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// The boards and USB ports pages are the boards service's (services/boards)
// and their firmware commands the firmware service's: every handler here
// asks a query or sends a command marked Local, as the caller the listener
// checked. What each one reads and does, and the checks before a firmware
// job, are the desk's (infrastructure/boarddesk), which reads Deck Link
// through its port (ports/out/boardlink).

// The pages' shapes and states, as the CLI and the tests read them.
type (
	PortRow        = boarddesk.PortRow
	Identity       = boarddesk.Identity
	DeviceRow      = boarddesk.DeviceRow
	WifiRow        = boarddesk.WifiRow
	Pending        = boarddesk.Pending
	UplinkRow      = boarddesk.UplinkRow
	FirmwareStatus = boarddesk.FirmwareStatus
	FileUpload     = boarddesk.FileUpload
	BuildList      = boarddesk.BuildList
	// OTASource is the release catalog as the Deck Link hub reads it for
	// updates over Wi-Fi.
	OTASource = boarddesk.OTASource
)

// Port states.
const (
	PortNew        = boarddesk.PortNew
	PortRegistered = boarddesk.PortRegistered
	PortConnected  = boarddesk.PortConnected
	PortBusy       = boarddesk.PortBusy
	PortFlashing   = boarddesk.PortFlashing
	PortUnplugged  = boarddesk.PortUnplugged
	PortIgnored    = boarddesk.PortIgnored
	PortOther      = boarddesk.PortOther
)

// Firmware status states, and where an update comes from.
const (
	FwUpdate      = boarddesk.FwUpdate
	FwCurrent     = boarddesk.FwCurrent
	FwNewer       = boarddesk.FwNewer
	FwOwn         = boarddesk.FwOwn
	FwNoKey       = boarddesk.FwNoKey
	FwLocal       = boarddesk.FwLocal
	FwError       = boarddesk.FwError
	FwUnlisted    = boarddesk.FwUnlisted
	FwUnknown     = boarddesk.FwUnknown
	FwChecking    = boarddesk.FwChecking
	SourceRelease = boarddesk.SourceRelease
	SourceLocal   = boarddesk.SourceLocal
)

// boards is the desk behind the pages, made at first use.
func (a *Admin) boards() *boarddesk.Desk {
	a.deskOnce.Do(func() { a.desk = boarddesk.New(boardHost{a}) })
	return a.desk
}

// ---- the routes ---------------------------------------------------------------------

// listPorts: GET /admin/v1/ports.
func (a *Admin) listPorts(w http.ResponseWriter, r *http.Request) {
	list(a, w, r, portlist.PortListQuery{Caller: a.caller(r)})
}

// portAction: POST /admin/v1/ports/{id}/{register|identify|forget|borrow|return}.
// flash is the portflash command, sent before anything is looked up.
func (a *Admin) portAction(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("action") == "flash" {
		a.portFlash(w, r)
		return
	}
	m := portchange.PortChangeCommand{Port: r.PathValue("id"), Do: r.PathValue("action"), Body: r.Body, Caller: a.caller(r)}
	if ans, ok := send[portchange.PortChangeCommand, boardsvc.Answer](a, w, r, m); ok {
		writeAnswer(w, ans)
	}
}

// listDevices: GET /admin/v1/devices.
func (a *Admin) listDevices(w http.ResponseWriter, r *http.Request) {
	list(a, w, r, devicelist.DeviceListQuery{Caller: a.caller(r)})
}

// deviceAction: POST /admin/v1/devices/{id}/{approve|scope|rename|revoke|remove|wifi|uplink}.
// update is the boardupdate command, sent before anything is looked up.
func (a *Admin) deviceAction(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("action") == "update" {
		a.deviceUpdate(w, r)
		return
	}
	m := devicechange.DeviceChangeCommand{Device: r.PathValue("id"), Do: r.PathValue("action"), Body: r.Body, Caller: a.caller(r)}
	if ans, ok := send[devicechange.DeviceChangeCommand, boardsvc.Answer](a, w, r, m); ok {
		writeAnswer(w, ans)
	}
}

// listBuilds: GET /admin/v1/firmware/builds.
func (a *Admin) listBuilds(w http.ResponseWriter, r *http.Request) {
	list(a, w, r, buildlist.BuildListQuery{Caller: a.caller(r)})
}

// list asks one of the pages' queries and writes its answer: a refusal as
// the API has always worded it, the bus's as 403.
func list[Q bus.Message](a *Admin, w http.ResponseWriter, r *http.Request, q Q) {
	v, err := bus.Ask[Q, any](r.Context(), a.queries(), q)
	if err != nil {
		writeCommandErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// writeAnswer writes an action's answer: its body as JSON, or no body.
func writeAnswer(w http.ResponseWriter, ans boardsvc.Answer) {
	if ans.Body == nil {
		w.WriteHeader(ans.Status)
		return
	}
	writeJSON(w, ans.Status, ans.Body)
}

// ---- what the other pages and Deck Link read ---------------------------------------

// LinkPorts is what the Deck Link manager opens: the registered ports minus
// the ones the service holds right now (the daemon wires Manager.Ports here).
// A registered board found on another path is followed there first.
func (a *Admin) LinkPorts(ps []boardlink.PortConfig) []boardlink.PortConfig {
	return a.boards().LinkPorts(ps)
}

// FirmwareChanged is the Deck Link hub's OnFirmware: a board update over
// Wi-Fi moved on.
func (a *Admin) FirmwareChanged(j boardlink.FirmwareJob) { a.boards().FirmwareChanged(j) }

// Labels are the names given to devices in Settings, by device id.
func (a *Admin) Labels() map[string]string { return a.boards().Labels() }

func (a *Admin) deviceRows() []DeviceRow { return a.boards().DeviceRows() }

func (a *Admin) portRows() []PortRow { return a.boards().PortRows() }

// devices is the device service over the page's registry and tokens. The
// page signs no certificates (pairing goes through the deck's listener),
// and redraws the dashboard itself after every action.
func (a *Admin) devices() *devicesvc.Service {
	return devicesvc.NewService(devicesvc.Deps{Devices: a.Devices, Tokens: a.Tokens,
		NewCode: func() string { return pki.RandomToken()[:20] }, Now: time.Now})
}

// boardHost is what the desk reads from the management API.
type boardHost struct{ a *Admin }

var _ boarddesk.Host = boardHost{}

func (h boardHost) Parts() boarddesk.Parts {
	a := h.a
	return boarddesk.Parts{Store: a.Store, Devices: a.Devices, DataDir: a.DataDir,
		Links: a.Links, PortStatus: a.PortStatus, WifiSSID: a.WifiSSID, SendWifi: a.SendWifi, SendDefault: a.SendDefault,
		ListPorts: a.ListPorts, Flasher: a.Flasher, Firmware: a.Firmware, OTA: a.OTA, Local: a.Local, Bluetooth: a.Bluetooth}
}

func (h boardHost) ReadConfig() map[string]any                         { return h.a.readConfig() }
func (h boardHost) EditConfig(fn func(cfg map[string]any) error) error { return h.a.editConfig(fn) }
func (h boardHost) Catalogue() *fwsvc.Catalogue                        { return h.a.catalogue() }
func (h boardHost) Jobs() *fwsvc.Jobs                                  { return h.a.jobs.book() }
func (h boardHost) ReleaseKey() bool                                   { return h.a.releaseKey() }
func (h boardHost) DeviceService() *devicesvc.Service                  { return h.a.devices() }
