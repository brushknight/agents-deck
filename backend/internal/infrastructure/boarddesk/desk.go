// Package boarddesk is the desk behind the management API's boards and USB
// ports pages: the rows the pages list, what each action on a board or a
// port does, and the checks each firmware command makes before its job
// starts. The services send their queries and commands here through their
// Desk ports (services/boards, services/firmware), as the caller the bus
// let through; the management API's handlers only send them.
//
// It reads the boards through Deck Link's port (ports/out/boardlink), never
// internal/link, and the parts it was given each time it reads one, so a
// part wired later counts.
package boarddesk

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/bluetooth"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/flasher"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/serialports"
	devicesvc "github.com/brushknight/agents-deck/backend/internal/application/services/device"
	fwsvc "github.com/brushknight/agents-deck/backend/internal/application/services/firmware"
	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/firmware"
	"github.com/brushknight/agents-deck/backend/internal/store"
)

// Job is a firmware job (services/firmware).
type Job = fwsvc.Job

// OTA offers a board on Wi-Fi a new firmware version, which it then
// downloads from the service over its own link (the Deck Link hub). Its
// progress comes back through FirmwareChanged. nil: this service can't
// update boards over Wi-Fi, and a Wi-Fi board says so.
type OTA interface {
	OfferFirmware(deviceID, board, version string) error
}

// Bluetooth finds boards nearby, adds them and says how each board's
// Bluetooth link is (the Deck Link adapter's uplinks, or the demo's).
type Bluetooth interface {
	bluetooth.Radio
	State(d devices.Device) bluetooth.LinkState
}

// Parts are what the pages read: the management API's fields as they are
// now.
type Parts struct {
	Store   *store.Store // redrawn after a change (nil: none)
	Devices *devices.Registry
	DataDir string // the service's data folder: names, picked files, builds

	// Deck Link: boards connected now, the registered ports' state, the
	// default Wi-Fi network and sending Wi-Fi to a board on USB.
	Links       func() []boardlink.LinkInfo
	PortStatus  func() []boardlink.PortStatus
	WifiSSID    func() string
	SendWifi    func(board, ssid, password string, forget bool) (int, string)
	SendDefault func(board string) (int, string)

	ListPorts serialports.List
	Flasher   flasher.Flasher
	Firmware  fwsvc.Releases
	OTA       OTA
	Local     LocalFirmware
	Bluetooth Bluetooth
}

// Host is what stays with the management API: its parts, config.json
// under its one owner, the release catalogue and the jobs (which the
// update page and the jobs list share), whether this build holds the
// release key, and the device service.
type Host interface {
	Parts() Parts
	ReadConfig() map[string]any
	EditConfig(fn func(cfg map[string]any) error) error
	Catalogue() *fwsvc.Catalogue
	Jobs() *fwsvc.Jobs
	ReleaseKey() bool
	DeviceService() *devicesvc.Service
}

// Desk keeps what the pages hold between calls: the ports taken from Deck
// Link, what each port's bootloader answered, the files picked for boards,
// the updates over Wi-Fi being followed and the names given to devices.
type Desk struct {
	host   Host
	jobs   hostJobs
	ports  portHolds
	probes probeBook
	files  fileBook
	ota    otaWatch
	labels labelBook
}

// New is the desk over host.
func New(host Host) *Desk { return &Desk{host: host, jobs: hostJobs{host}} }

func (a *Desk) p() Parts { return a.host.Parts() }

// hostJobs are the firmware service's jobs, as the host keeps them.
type hostJobs struct{ h Host }

// running is the job of this kind on this port or device, if one runs.
func (j hostJobs) running(match func(Job) bool) (Job, bool) { return j.h.Jobs().Running(match) }

// cachedCatalog is the last catalog read, without asking the network.
func (a *Desk) cachedCatalog() (*firmware.Catalog, string) { return a.host.Catalogue().Cached() }

// refreshCatalog reads the latest release's catalog in the background when
// the one in hand is old (lists never wait for the network).
func (a *Desk) refreshCatalog() { a.host.Catalogue().Refresh() }

// loadCatalog reads the latest release's catalog now.
func (a *Desk) loadCatalog(ctx context.Context) (firmware.Catalog, error) {
	return a.host.Catalogue().Load(ctx)
}

func (a *Desk) releaseKey() bool { return a.host.ReleaseKey() }

// devices is the device service over the page's registry and tokens.
func (a *Desk) devices() *devicesvc.Service { return a.host.DeviceService() }

func (a *Desk) readConfig() map[string]any { return a.host.ReadConfig() }

func (a *Desk) editConfig(fn func(cfg map[string]any) error) error { return a.host.EditConfig(fn) }

// Exported for the management API: what its other pages count, and what
// Deck Link is wired to.

// PortRows are the USB ports, as GET /admin/v1/ports lists them.
func (a *Desk) PortRows() []PortRow { return a.portRows() }

// DeviceRows are the devices, as GET /admin/v1/devices lists them.
func (a *Desk) DeviceRows() []DeviceRow { return a.deviceRows() }

// PortID is how a port at path is named in URLs (its last part).
func PortID(path string) string { return portID(path) }

// RegisteredPorts is config.json "link.ports"; SetRegisteredPorts rewrites
// it with fn's answer.
func (a *Desk) RegisteredPorts() []boardlink.PortConfig { return a.registeredPorts() }

func (a *Desk) SetRegisteredPorts(fn func([]boardlink.PortConfig) []boardlink.PortConfig) error {
	return a.setRegisteredPorts(fn)
}

// Registered says whether the port at path is registered.
func (a *Desk) Registered(path string) bool { return a.registered(path) }

// Ignored are the ports you said aren't yours (config.json
// "ignoredPorts"); SetIgnored adds path to them or takes it out.
func (a *Desk) Ignored() map[string]bool { return a.ignored() }

func (a *Desk) SetIgnored(path string, on bool) error { return a.setIgnored(path, on) }

// Held says whether the service holds the port at path, taken from Deck
// Link; Lend takes it for another program on this computer for d at most.
func (a *Desk) Held(path string) bool { return a.held(path) }

func (a *Desk) Lend(ctx context.Context, path string, d time.Duration) error {
	return a.lend(ctx, path, d)
}

// FirmwareDesk is the checks each firmware command makes (fwsvc.Desk).
func (a *Desk) FirmwareDesk() fwsvc.Desk { return fwDesk{a} }

// Hardware is what a firmware job reaches (fwsvc.Hardware).
func (a *Desk) Hardware() fwsvc.Hardware { return fwHardware{a} }

// ---- helpers ------------------------------------------------------------------

// refuse is a check that failed: the status the API answers, and why.
func refuse(status int, reason string) error { return fwsvc.Refuse(status, reason) }

// readJSON decodes an optional JSON body from body (empty is fine).
func readJSON(body io.Reader, max int64, v any) error {
	if body == nil {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(body, max))
	if err != nil {
		return err
	}
	if len(b) == 0 {
		return nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return errors.New("the body is not valid JSON")
	}
	return nil
}

// flashPlan is a flash of image over USB on port at offset, as a job.
func flashPlan(port serialports.Info, base Job, offset uint32, image fwsvc.Image) fwsvc.Plan {
	base.Port = portID(port.Path)
	return fwsvc.Plan{Job: base, Flash: &fwsvc.Flash{Port: port, Offset: offset, Image: image}}
}

// otaPlan offers a board on Wi-Fi a version as a job, saying steps first.
func otaPlan(base Job, device, board, version string, steps ...string) fwsvc.Plan {
	return fwsvc.Plan{Job: base, OTA: &fwsvc.OTA{Device: device, Board: board, Version: version, Steps: steps}}
}

// fwHardware is what a firmware job reaches through this desk
// (fwsvc.Hardware): the flasher, the ports it holds, the image files and
// the boards on Wi-Fi.
type fwHardware struct{ a *Desk }

var _ fwsvc.Hardware = fwHardware{}

func (h fwHardware) Flasher() flasher.Flasher                    { return h.a.p().Flasher }
func (h fwHardware) Hold(ctx context.Context, path string) error { return h.a.release(ctx, path) }
func (h fwHardware) HandBack(path string)                        { h.a.handBack(path) }

func (h fwHardware) Size(path string) (int64, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

func (h fwHardware) Open(path string) (io.ReadCloser, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, fi.Size(), nil
}

func (h fwHardware) FollowOTA(ctx context.Context, up fwsvc.Progress, device, board, version string) error {
	return h.a.runOTA(ctx, up, device, board, version)
}
