package boarddesk

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/portchange"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/portflash"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/portlist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/flasher"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/serialports"
	"github.com/brushknight/agents-deck/backend/internal/application/services/boards"
	fwsvc "github.com/brushknight/agents-deck/backend/internal/application/services/firmware"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/firmware"
)

// Port states.
const (
	PortNew        = "new"        // a likely board, not registered, never opened
	PortRegistered = "registered" // registered; the deck opens it, no board has said hello yet
	PortConnected  = "connected"  // a board runs our firmware on it
	PortBusy       = "busy"       // another program has it open, or it can't be opened
	PortFlashing   = "flashing"   // the service is writing or reading the board
	PortUnplugged  = "unplugged"  // registered, not there now
	PortIgnored    = "ignored"    // you said it isn't yours
	PortOther      = "other"      // a USB serial port that doesn't look like a board
)

// PortRow is one serial port in GET /admin/v1/ports.
type PortRow struct {
	ID         string `json:"id"` // the last part of its path: cu.usbmodem1101, ttyACM0, COM5
	Path       string `json:"path"`
	VID        string `json:"vid,omitempty"`
	PID        string `json:"pid,omitempty"`
	Serial     string `json:"serial,omitempty"`
	Product    string `json:"product,omitempty"`
	Likely     string `json:"likely,omitempty"`     // esp32-usb, ch340, cp210x, ftdi
	LikelyName string `json:"likelyName,omitempty"` // in words
	State      string `json:"state"`
	Detail     string `json:"detail,omitempty"` // the deck's own words for a registered port
	Registered bool   `json:"registered"`
	Device     string `json:"device,omitempty"` // the board on it (its id)
	Name       string `json:"name,omitempty"`   // that board's name
	Job        string `json:"job,omitempty"`
}

// portID is how a port is named in URLs.
func portID(path string) string {
	if path == "" {
		return ""
	}
	return filepath.Base(strings.ReplaceAll(path, `\`, "/"))
}

// portHolds are the registered ports the service took back from the Deck
// Link manager to read or write a board itself.
type portHolds struct {
	mu   sync.Mutex
	held map[string]bool
	lent map[string]*time.Timer // ports lent to another program (borrow): handed back when it ends
	// following registered boards by their USB identity (followPorts)
	looked   time.Time
	noSerial map[string]bool // registered paths whose device has no serial number
}

// followEvery is how often, at most, the deck lists the USB ports to follow
// a registered board that moved (listing runs ioreg on a Mac).
var followEvery = 10 * time.Second

// usbKey is a USB serial port's identity whatever its path: vendor, product
// and serial number. "" when the device has no serial number.
func usbKey(i serialports.Info) string {
	if i.VID == "" || i.Serial == "" {
		return ""
	}
	return i.VID + ":" + i.PID + ":" + i.Serial
}

// LinkPorts is what the Deck Link manager opens: the registered ports minus
// the ones the service holds right now (the daemon wires Manager.Ports here).
// A registered board found on another path is followed there first.
func (a *Desk) LinkPorts(ps []boardlink.PortConfig) []boardlink.PortConfig {
	ps = a.followPorts(ps)
	a.ports.mu.Lock()
	defer a.ports.mu.Unlock()
	out := make([]boardlink.PortConfig, 0, len(ps))
	for _, p := range ps {
		if !a.ports.held[p.Path] {
			out = append(out, p)
		}
	}
	return out
}

func (a *Desk) held(path string) bool {
	a.ports.mu.Lock()
	defer a.ports.mu.Unlock()
	return a.ports.held[path]
}

// release takes a port from the Deck Link manager and waits until its
// session has closed the port (the manager checks every 2 seconds).
func (a *Desk) release(ctx context.Context, path string) error {
	a.ports.mu.Lock()
	if a.ports.held == nil {
		a.ports.held = map[string]bool{}
	}
	if a.ports.held[path] {
		a.ports.mu.Unlock()
		return errors.New("the service is already using this port")
	}
	a.ports.held[path] = true
	a.ports.mu.Unlock()
	if a.p().PortStatus == nil {
		return nil
	}
	deadline := time.Now().Add(8 * time.Second)
	for {
		open := false
		for _, st := range a.p().PortStatus() {
			if st.Path == path {
				open = true
			}
		}
		if !open {
			return nil
		}
		if time.Now().After(deadline) {
			a.handBack(path)
			return errors.New("the deck didn't let go of the port: try again in a moment")
		}
		select {
		case <-ctx.Done():
			a.handBack(path)
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// handBack returns a port to the Deck Link manager, which opens it again
// within 2 seconds so the board can say hello and pair.
func (a *Desk) handBack(path string) {
	a.ports.mu.Lock()
	delete(a.ports.held, path)
	if t := a.ports.lent[path]; t != nil {
		t.Stop()
		delete(a.ports.lent, path)
	}
	a.ports.mu.Unlock()
}

// maxBorrow: how long a port can be lent (borrow) before the deck takes it back.
const maxBorrow = 30 * time.Minute

// borrowFor is how long a borrow asking for seconds lends the port:
// maxBorrow when it asks for none, or for more.
func borrowFor(seconds int) time.Duration {
	d := time.Duration(seconds) * time.Second
	if d <= 0 || d > maxBorrow {
		return maxBorrow
	}
	return d
}

// lend takes path from the Deck Link manager for another program on this
// computer (`agentctl flash`), for d at most.
func (a *Desk) lend(ctx context.Context, path string, d time.Duration) error {
	if err := a.release(ctx, path); err != nil {
		return err
	}
	a.ports.mu.Lock()
	if a.ports.lent == nil {
		a.ports.lent = map[string]*time.Timer{}
	}
	a.ports.lent[path] = time.AfterFunc(d, func() { a.handBack(path) })
	a.ports.mu.Unlock()
	return nil
}

func (a *Desk) ignored() map[string]bool {
	out := map[string]bool{}
	if l, ok := a.readConfig()["ignoredPorts"].([]any); ok {
		for _, v := range l {
			if s, ok := v.(string); ok {
				out[s] = true
			}
		}
	}
	return out
}

func (a *Desk) setIgnored(path string, on bool) error {
	return a.editConfig(func(cfg map[string]any) error {
		var keep []string
		if l, ok := cfg["ignoredPorts"].([]any); ok {
			for _, v := range l {
				if s, ok := v.(string); ok && s != path {
					keep = append(keep, s)
				}
			}
		}
		if on {
			keep = append(keep, path)
		}
		if len(keep) == 0 {
			delete(cfg, "ignoredPorts")
		} else {
			cfg["ignoredPorts"] = keep
		}
		return nil
	})
}

// portRows lists the serial ports from their USB ids, without opening any,
// merged with the registered ports and the boards on them.
func (a *Desk) portRows() []PortRow {
	var listed []serialports.Info
	if a.p().ListPorts != nil {
		listed, _ = a.p().ListPorts()
	}
	registered := map[string]bool{}
	for _, p := range a.registeredPorts() {
		registered[p.Path] = true
	}
	status := map[string]boardlink.PortStatus{}
	if a.p().PortStatus != nil {
		for _, s := range a.p().PortStatus() {
			status[s.Path] = s
		}
	}
	boards := map[string]string{} // port path → board id
	for _, l := range a.linksNow() {
		if l.Transport == boardlink.OverSerial {
			boards[l.Where] = l.Board
		}
	}
	ignored := a.ignored()
	labels := a.Labels()
	seen := map[string]bool{}
	var out []PortRow
	add := func(i serialports.Info, present bool) {
		seen[i.Path] = true
		row := PortRow{ID: portID(i.Path), Path: i.Path, VID: i.VID, PID: i.PID, Serial: i.Serial, Product: i.Product,
			Likely: i.Likely, LikelyName: serialports.LikelyName(i.Likely), Registered: registered[i.Path]}
		st, hasSt := status[i.Path]
		if hasSt {
			row.Detail = st.State
			if st.Problem != "" {
				row.Detail += ": " + st.Problem
			}
		}
		row.Device = boards[i.Path]
		if row.Device == "" && st.Board != "" {
			row.Device = st.Board
		}
		if row.Device != "" {
			row.Name = labels[row.Device]
			if row.Name == "" {
				row.Name = row.Device
			}
		}
		if j, ok := a.jobs.running(func(j Job) bool { return j.Port == row.ID }); ok {
			row.Job = j.ID
		}
		switch {
		case row.Job != "" || a.held(i.Path):
			row.State = PortFlashing
		case !present:
			row.State = PortUnplugged
		case row.Registered && row.Device != "":
			row.State = PortConnected
		case row.Registered && hasSt && (strings.HasPrefix(st.State, "in use") || st.State == "error"):
			row.State = PortBusy
		case row.Registered:
			row.State = PortRegistered
		case ignored[i.Path]:
			row.State = PortIgnored
		case i.Likely != "":
			row.State = PortNew
		default:
			row.State = PortOther
		}
		out = append(out, row)
	}
	for _, i := range listed {
		if i.VID == "" && !registered[i.Path] {
			continue // not USB (Bluetooth, the debug console): never a board
		}
		add(i, true)
	}
	for _, p := range a.registeredPorts() {
		if !seen[p.Path] {
			_, err := os.Stat(p.Path)
			present := err == nil && a.p().ListPorts == nil
			add(serialports.Info{Path: p.Path}, present)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// PortList answers GET /admin/v1/ports (the portlist query).
func (a *Desk) PortList(context.Context, portlist.PortListQuery) (any, error) {
	rows := a.portRows()
	if rows == nil {
		rows = []PortRow{}
	}
	return map[string]any{"ports": rows}, nil
}

// portByID finds a listed or registered port by its id.
func (a *Desk) portByID(id string) (PortRow, bool) {
	for _, p := range a.portRows() {
		if p.ID == id {
			return p, true
		}
	}
	return PortRow{}, false
}

func (a *Desk) portByPath(path string) (serialports.Info, bool) {
	for _, p := range a.portRows() {
		if p.Path == path {
			return p.info(), true
		}
	}
	return serialports.Info{}, false
}

func (p PortRow) info() serialports.Info {
	return serialports.Info{Path: p.Path, VID: p.VID, PID: p.PID, Serial: p.Serial, Product: p.Product, Likely: p.Likely}
}

// PortChange runs POST /admin/v1/ports/{id}/{register|identify|forget|borrow|return}
// (the portchange command). flash is the portflash command, which the
// management API sends instead (planPortFlash makes its checks).
func (a *Desk) PortChange(ctx context.Context, c portchange.PortChangeCommand) (boards.Answer, error) {
	p, ok := a.portByID(c.Port)
	if !ok {
		return boards.Answer{}, refuse(http.StatusNotFound, "no such port: is the board still plugged in?")
	}
	switch c.Do {
	case "register":
		// "Yes, it's mine": from now on the deck opens it.
		var b struct {
			Baud int `json:"baud"`
		}
		_ = readJSON(c.Body, 1024, &b)
		if b.Baud <= 0 {
			b.Baud = 115200
		}
		err := a.setRegisteredPorts(func(ps []boardlink.PortConfig) []boardlink.PortConfig {
			for i := range ps {
				if ps[i].Path == p.Path {
					return ps
				}
			}
			return append(ps, boardlink.PortConfig{Path: p.Path, Baud: b.Baud, USB: usbKey(p.info())})
		})
		if err == nil {
			err = a.setIgnored(p.Path, false)
		}
		if err != nil {
			return boards.Answer{}, refuse(http.StatusInternalServerError, err.Error())
		}
		p, _ = a.portByID(p.ID)
		return boards.Answer{Status: http.StatusOK, Body: p}, nil
	case "forget":
		// Registered: the deck stops using it. New: "not mine", don't ask again.
		var err error
		if p.Registered {
			err = a.setRegisteredPorts(func(ps []boardlink.PortConfig) []boardlink.PortConfig {
				out := ps[:0]
				for _, q := range ps {
					if q.Path != p.Path {
						out = append(out, q)
					}
				}
				return out
			})
		}
		if err == nil && p.State != PortUnplugged {
			err = a.setIgnored(p.Path, true)
		}
		if err != nil {
			return boards.Answer{}, refuse(http.StatusInternalServerError, err.Error())
		}
		return boards.Answer{Status: http.StatusNoContent}, nil
	case "identify":
		return a.identify(ctx, p)
	case "borrow":
		// Another program on this computer (agentctl flash) opens the port
		// itself: the deck lets go until "return", or until "seconds" pass.
		var b struct {
			Seconds int `json:"seconds"`
		}
		_ = readJSON(c.Body, 1024, &b)
		if err := a.lend(ctx, p.Path, borrowFor(b.Seconds)); err != nil {
			return boards.Answer{}, refuse(http.StatusConflict, err.Error())
		}
		return boards.Answer{Status: http.StatusNoContent}, nil
	case "return":
		a.ports.mu.Lock()
		lent := a.ports.lent[p.Path] != nil
		a.ports.mu.Unlock()
		if lent {
			a.handBack(p.Path)
		}
		return boards.Answer{Status: http.StatusNoContent}, nil
	default:
		return boards.Answer{}, refuse(http.StatusNotFound, "unknown action: register, identify, flash, forget, borrow, return, firmware-file or install-file")
	}
}

// planPortFlash checks POST /admin/v1/ports/{id}/flash. "source": "local"
// writes a build made on this computer (builds.go); without, a release's,
// downloaded and checked.
func (a *Desk) planPortFlash(ctx context.Context, c portflash.PortFlashCommand) (fwsvc.Plan, error) {
	p, ok := a.portByID(c.Port)
	if !ok {
		return fwsvc.Plan{}, refuse(http.StatusNotFound, "no such port: is the board still plugged in?")
	}
	var b struct {
		Board   string `json:"board"`
		Version string `json:"version"`
		Source  string `json:"source"` // release (the default) | local
	}
	if err := readJSON(c.Body, 1024, &b); err != nil || b.Board == "" {
		return fwsvc.Plan{}, refuse(http.StatusBadRequest, `body must be {"board": "<board>", "version": "<version>", "source": "release"|"local"} (version optional: the latest)`)
	}
	if b.Source == SourceLocal {
		return a.portFlashLocal(p, b.Board, b.Version)
	}
	if !p.Registered {
		return fwsvc.Plan{}, refuse(http.StatusForbidden, "register the port first: the service only opens ports you said are yours")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cat, err := a.catalogFor(ctx, b.Version)
	if err != nil {
		return fwsvc.Plan{}, refuse(http.StatusBadGateway, "couldn't read the firmware list: "+err.Error())
	}
	board, ok := cat.Board(b.Board)
	if !ok {
		return fwsvc.Plan{}, refuse(http.StatusNotFound, "release "+cat.Version+" has no firmware for "+b.Board)
	}
	return a.startFlash(p.info(), board, cat.Version, p.Device, "flash")
}

func (a *Desk) catalogFor(ctx context.Context, version string) (firmware.Catalog, error) {
	if c, ok := a.p().Firmware.(interface {
		Catalog(context.Context, string) (firmware.Catalog, error)
	}); ok && version != "" && version != "latest" {
		return c.Catalog(ctx, version)
	}
	return a.loadCatalog(ctx)
}

// Identity is what POST /admin/v1/ports/{id}/identify found.
type Identity struct {
	Source     string           `json:"source"` // session (our firmware said hello) | probe (the bootloader answered)
	Device     *DeviceRow       `json:"device,omitempty"`
	Board      *firmware.Board  `json:"board,omitempty"` // the catalog board, when known
	Chip       string           `json:"chip,omitempty"`
	FlashSize  int64            `json:"flashSize,omitempty"`
	MAC        string           `json:"mac,omitempty"`
	Candidates []firmware.Board `json:"candidates"`
	// Local: builds made on this computer that fit (the newest of each
	// board), installed with flash {"source": "local"}.
	Local      []firmware.Board `json:"local"`
	Latest     string           `json:"latest,omitempty"`
	ReleaseKey bool             `json:"releaseKey"`
	Note       string           `json:"note,omitempty"`
}

// identify answers from the board's Deck Link session when one is live on
// the port; otherwise it borrows the port and asks the ROM bootloader.
func (a *Desk) identify(ctx context.Context, p PortRow) (boards.Answer, error) {
	if !p.Registered {
		return boards.Answer{}, refuse(http.StatusForbidden, "register the port first: the service only opens ports you said are yours")
	}
	if p.Job != "" {
		return boards.Answer{}, refuse(http.StatusConflict, "the service is writing to this board right now")
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	id := Identity{Candidates: []firmware.Board{}, Local: []firmware.Board{}, ReleaseKey: a.releaseKey()}
	cat, catErr := a.loadCatalog(ctx)
	if catErr == nil {
		id.Latest = cat.Version
	} else {
		id.Note = "couldn't read the firmware list: " + catErr.Error()
	}
	if p.Device != "" {
		a.probes.forget(p.Path)
		id.Source = "session"
		for _, d := range a.deviceRows() {
			if d.ID == p.Device {
				d := d
				id.Device = &d
				var board *firmware.Board
				if b, ok := cat.BoardForType(d.Type); ok && catErr == nil {
					id.Board, board = &b, &b
					id.Candidates = append(id.Candidates, b)
				}
				if lb := localFor(a.builds().Latest(), d.Type, board); lb != nil {
					id.Local = append(id.Local, *lb)
				}
			}
		}
		return boards.Answer{Status: http.StatusOK, Body: id}, nil
	}
	if a.p().Flasher == nil {
		return boards.Answer{}, refuse(http.StatusNotImplemented, "this service can't talk to a board's bootloader")
	}
	if err := a.release(ctx, p.Path); err != nil {
		return boards.Answer{}, refuse(http.StatusConflict, err.Error())
	}
	a.probes.forget(p.Path)
	chip, err := a.p().Flasher.Probe(ctx, p.info())
	a.handBack(p.Path)
	if err != nil {
		res := map[string]any{"error": fwsvc.PlainError(err)}
		if errors.Is(err, flasher.ErrNoBootloader) {
			res["bootHelp"] = true
		}
		return boards.Answer{Status: http.StatusBadGateway, Body: res}, nil
	}
	id.Source, id.Chip, id.FlashSize, id.MAC = "probe", chip.Name, chip.FlashSize, chip.MAC
	a.probes.put(p.Path, probed{chip: chip, vid: p.VID, pid: p.PID, serialNum: p.Serial, at: time.Now()})
	id.Local = append(id.Local, a.localCandidates(chip.Name, chip.FlashSize)...)
	if catErr == nil {
		id.Candidates = append(id.Candidates, cat.Candidates(chip.Name, chip.FlashSize)...)
		if len(id.Candidates) == 0 && len(id.Local) == 0 {
			id.Note = fmt.Sprintf("no board in release %s uses an %s", cat.Version, chip.Name)
		}
	}
	return boards.Answer{Status: http.StatusOK, Body: id}, nil
}

// startFlash checks a flash of a release's image for a board: downloaded and
// checked, then written at the manifest's offset, the port borrowed and
// handed back so the board pairs. One at a time per port.
func (a *Desk) startFlash(port serialports.Info, board firmware.Board, version, device, kind string) (fwsvc.Plan, error) {
	if a.p().Flasher == nil || a.p().Firmware == nil {
		return fwsvc.Plan{}, refuse(http.StatusNotImplemented, "this service can't flash boards")
	}
	if !a.releaseKey() {
		return fwsvc.Plan{}, refuse(http.StatusConflict, "this copy of agents deck was built from source, so it can't check firmware downloaded from a release and won't install it. "+
			"Firmware built on this computer installs in one click: put the build there with agentctl firmware add <folder>, or pick a file with Install a firmware file… in Settings, Boards")
	}
	if _, ok := a.jobs.running(func(j Job) bool { return j.Port == portID(port.Path) }); ok {
		return fwsvc.Plan{}, refuse(http.StatusConflict, "this board is being written already")
	}
	if version == "" {
		version = board.Version
	}
	return flashPlan(port, Job{Kind: kind, Device: device, Board: board.Board, Version: version,
		Stage: "download", Message: "Downloading firmware " + version}, board.Offset,
		fwsvc.Image{Board: board.Board, Version: version}), nil
}

func contains(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

func megabytes(n int64) string { return fwsvc.Megabytes(n) }
