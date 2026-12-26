package boarddesk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/buildadd"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/buildremove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/buildlist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/serialports"
	fwsvc "github.com/brushknight/agents-deck/backend/internal/application/services/firmware"
	rule "github.com/brushknight/agents-deck/backend/internal/domain/firmware"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/firmware"
)

// Firmware built on this computer (firmware.Builds, the firmware-builds
// folder in the data folder): a second catalog next to the releases, which
// installs with one click on a board that runs an older version, also in a
// copy without a release key. It never comes from the network: `agentctl
// firmware add` puts a build there through POST /admin/v1/firmware/builds,
// which only the management API takes (the unix socket and the loopback
// dashboard behind its login). Every install checks the files again
// (firmware.Builds.Open), and installs go through the same jobs as a
// release (services/firmware): a flash over USB, runOTA over Wi-Fi.

// buildsMu keeps adding and removing builds one at a time.
var buildsMu sync.Mutex

func (a *Desk) builds() firmware.Builds {
	if a.p().DataDir == "" {
		return firmware.Builds{}
	}
	return firmware.Builds{Dir: filepath.Join(a.p().DataDir, firmware.LocalDir)}
}

// localFor is the newest build made here for a board whose firmware says
// Hello as helloType (board: that board in the release, when it is there).
func localFor(cat rule.Catalog, helloType string, board *rule.Board) *rule.Board {
	if board != nil {
		if b, ok := cat.Board(board.Board); ok {
			return &b
		}
	}
	if helloType == "" {
		return nil
	}
	if b, ok := cat.BoardForType(helloType); ok {
		return &b
	}
	if b, ok := cat.Board(boardlink.BoardOfType(helloType)); ok {
		return &b
	}
	return nil
}

// deviceRow is one board's row now.
func (a *Desk) deviceRow(id string) (DeviceRow, bool) {
	for _, row := range a.deviceRows() {
		if row.ID == id {
			return row, true
		}
	}
	return DeviceRow{}, false
}

// BuildList is GET /admin/v1/firmware/builds.
type BuildList struct {
	Dir     string                `json:"dir"`
	Builds  []firmware.LocalBuild `json:"builds"`
	Skipped []string              `json:"skipped,omitempty"`
}

// BuildList answers GET /admin/v1/firmware/builds (the buildlist query).
func (a *Desk) BuildList(context.Context, buildlist.BuildListQuery) (any, error) {
	b := a.builds()
	if b.Dir == "" {
		return nil, refuse(http.StatusServiceUnavailable, "this service keeps no firmware builds")
	}
	list, skipped := b.List()
	if list == nil {
		list = []firmware.LocalBuild{}
	}
	return BuildList{Dir: b.Dir, Builds: list, Skipped: skipped}, nil
}

// takeBuild checks and files a build (POST /admin/v1/firmware/builds, the
// buildadd command): multipart/form-data with the parts manifest (the
// board's .manifest.json), full (the .bin) and, for a board with Wi-Fi, app
// (the .app.bin).
func (a *Desk) takeBuild(c buildadd.BuildAddCommand) (any, error) {
	b := a.builds()
	if b.Dir == "" {
		return nil, refuse(http.StatusServiceUnavailable, "this service keeps no firmware builds")
	}
	mt, params, err := mime.ParseMediaType(c.ContentType)
	if err != nil || mt != "multipart/form-data" || params["boundary"] == "" {
		return nil, refuse(http.StatusBadRequest, "send the build as multipart/form-data: manifest, full and app")
	}
	if c.Size > MaxBuildUpload {
		return nil, refuse(http.StatusRequestEntityTooLarge, firmware.ErrTooBig.Error())
	}
	mr := multipart.NewReader(c.Parts, params["boundary"])
	if err := os.MkdirAll(b.Dir, 0o700); err != nil {
		return nil, refuse(http.StatusInternalServerError, err.Error())
	}
	var manifest []byte
	files := map[string]string{}
	defer func() {
		for _, p := range files {
			os.Remove(p) // what Add didn't move into the folder
		}
	}()
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return nil, refuse(http.StatusRequestEntityTooLarge, firmware.ErrTooBig.Error())
		}
		if err != nil {
			return nil, refuse(http.StatusBadRequest, "couldn't read the upload: "+err.Error())
		}
		name := part.FormName()
		switch name {
		case "manifest":
			if manifest != nil {
				return nil, refuse(http.StatusBadRequest, "one manifest per build")
			}
			manifest, err = io.ReadAll(io.LimitReader(part, 1<<20+1))
			if err == nil && len(manifest) > 1<<20 {
				err = errors.New("the manifest is too big")
			}
		case "full", "app":
			if files[name] != "" {
				return nil, refuse(http.StatusBadRequest, "one "+name+" image per build")
			}
			files[name], err = receivePart(b.Dir, part)
		default:
			err = fmt.Errorf("unknown part %q: manifest, full and app", name)
		}
		part.Close()
		if errors.As(err, &tooBig) || errors.Is(err, firmware.ErrTooBig) {
			return nil, refuse(http.StatusRequestEntityTooLarge, firmware.ErrTooBig.Error())
		}
		if err != nil {
			return nil, refuse(http.StatusBadRequest, err.Error())
		}
	}
	if manifest == nil || files["full"] == "" {
		return nil, refuse(http.StatusBadRequest, "a build needs its manifest and its full image (.bin)")
	}
	lb, err := func() (firmware.LocalBuild, error) {
		buildsMu.Lock()
		defer buildsMu.Unlock() // a panic in Add, recovered by the bus, leaves the lock free
		return b.Add(manifest, files["full"], files["app"])
	}()
	if err != nil {
		return nil, refuse(http.StatusBadRequest, err.Error())
	}
	if a.p().Store != nil {
		a.p().Store.Touch()
	}
	return lb, nil
}

// MaxBuildUpload is the most a build's upload holds: two images and a manifest.
const MaxBuildUpload = 2*firmware.MaxFileImage + 2<<20

// receivePart writes an uploaded image to a temporary file in dir.
func receivePart(dir string, part io.Reader) (string, error) {
	f, err := os.CreateTemp(dir, ".incoming-*.bin")
	if err != nil {
		return "", err
	}
	n, err := io.Copy(f, io.LimitReader(part, firmware.MaxFileImage+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > firmware.MaxFileImage {
		err = firmware.ErrTooBig
	}
	if err == nil && n == 0 {
		err = errors.New("an image is empty")
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// dropBuild removes builds (DELETE /admin/v1/firmware/builds/{board}/{version},
// the buildremove command); version "all" removes every build of the board.
func (a *Desk) dropBuild(c buildremove.BuildRemoveCommand) ([]string, error) {
	b := a.builds()
	if b.Dir == "" {
		return nil, refuse(http.StatusServiceUnavailable, "this service keeps no firmware builds")
	}
	version := c.Version
	if version == "all" {
		version = ""
	}
	removed, err := func() ([]string, error) {
		buildsMu.Lock()
		defer buildsMu.Unlock()
		return b.Remove(c.Board, version)
	}()
	if err != nil {
		code := http.StatusNotFound
		if len(removed) > 0 {
			code = http.StatusInternalServerError
		}
		return nil, refuse(code, err.Error())
	}
	if a.p().Store != nil {
		a.p().Store.Touch()
	}
	return removed, nil
}

// openLocal finds and checks a build made here for board (version "" the
// newest), answering an HTTP status with the error.
func (a *Desk) openLocal(board, version string) (firmware.Verified, int, error) {
	b := a.builds()
	if version == "" {
		lb, ok := b.Latest().Board(board)
		if !ok {
			return firmware.Verified{}, http.StatusNotFound, fmt.Errorf("no build of %s on this computer: agentctl firmware add <folder> puts one here", board)
		}
		version = lb.Version
	}
	v, err := b.Open(board, version)
	if err != nil {
		return v, http.StatusConflict, err
	}
	return v, 0, nil
}

// usedLocal is the job's first step in words.
func usedLocal(v firmware.Verified, file string, size int64) []string {
	return []string{fmt.Sprintf("Using %s, built on this computer (%s, checked against its manifest; not a release)", file, megabytes(size))}
}

// deviceInstallLocal checks an install of the build made here on a board
// of yours: over its USB cable when it is plugged in (the full image at
// 0x0), else over Wi-Fi (the app image), as the board's status said.
func (a *Desk) deviceInstallLocal(d devices.Device, version string) (fwsvc.Plan, error) {
	row, ok := a.deviceRow(d.Name)
	if !ok || row.State != "active" {
		return fwsvc.Plan{}, refuse(http.StatusConflict, "approve the board first")
	}
	// The same match as the board's line (deviceRows): its board in the
	// release, else the Hello types the build's manifest lists.
	board := ""
	if lb := localFor(a.builds().Latest(), d.Type, &rule.Board{Board: row.Board}); lb != nil {
		board = lb.Board
	}
	if board == "" {
		return fwsvc.Plan{}, refuse(http.StatusNotFound, "no build on this computer is for "+row.Name+" ("+d.Type+")")
	}
	v, code, err := a.openLocal(board, version)
	if err != nil {
		return fwsvc.Plan{}, refuse(code, err.Error())
	}
	if row.Chip != "" && !rule.SameChip(row.Chip, v.Chip) {
		return fwsvc.Plan{}, refuse(http.StatusConflict, fmt.Sprintf("the build of %s on this computer is for an %s, and %s is an %s", board, v.Chip, row.Name, row.Chip))
	}
	if j, ok := a.jobs.running(func(j fwsvc.Job) bool { return j.Device == d.Name || (row.Port != "" && j.Port == row.Port) }); ok {
		return fwsvc.Plan{}, apperrors.InTheWay(http.StatusConflict, row.Name+" is already updating", j.ID)
	}
	usbPath, wifi, ble := a.boardLinks(d.Name)
	switch {
	case usbPath != "" && a.p().Flasher != nil:
		if !a.registered(usbPath) {
			return fwsvc.Plan{}, refuse(http.StatusConflict, "its USB port isn't registered: register it in Boards first")
		}
		info, ok := a.portByPath(usbPath)
		if !ok {
			return fwsvc.Plan{}, refuse(http.StatusConflict, "the board's port isn't there any more")
		}
		return a.localFlash(info, fwsvc.Job{Kind: "board-update", Device: d.Name}, v), nil
	case wifi:
		switch {
		case a.p().OTA == nil || a.p().Local == nil:
			return fwsvc.Plan{}, refuse(http.StatusConflict, "this copy can't send firmware over Wi-Fi: plug the board in with a USB cable")
		case v.AppPath == "":
			return fwsvc.Plan{}, refuse(http.StatusConflict, "this build has no app image for Wi-Fi (.app.bin): plug the board in with a USB cable")
		case v.App.Size > boardlink.MaxAppImage:
			return fwsvc.Plan{}, refuse(http.StatusConflict, fmt.Sprintf("this build's app image is %s: an app slot holds %s", megabytes(v.App.Size), megabytes(boardlink.MaxAppImage)))
		}
		if _, err := a.p().Local.AddLocalImage(v.Board.Board, v.Version, v.AppPath); err != nil {
			return fwsvc.Plan{}, refuse(http.StatusBadRequest, err.Error())
		}
		return otaPlan(fwsvc.Job{Kind: "board-update", Device: d.Name, Board: v.Board.Board, Version: v.Version, Source: SourceLocal,
			Stage: "offered", Message: "Offering " + v.Version + ", built on this computer, to the board over Wi-Fi"},
			d.Name, v.Board.Board, v.Version, usedLocal(v, v.OTA.File, v.App.Size)...), nil
	case ble:
		return fwsvc.Plan{}, refuse(http.StatusConflict, boardlink.ErrOnBluetooth.Error())
	default:
		return fwsvc.Plan{}, refuse(http.StatusConflict, "the board isn't connected: plug it in with a USB cable to install it")
	}
}

// localFlash writes a checked build's full image over USB as a job.
func (a *Desk) localFlash(port serialports.Info, base fwsvc.Job, v firmware.Verified) fwsvc.Plan {
	base.Board, base.Version, base.Source = v.Board.Board, v.Version, SourceLocal
	return flashPlan(port, base, v.Offset, fwsvc.Image{Path: v.FullPath, Steps: usedLocal(v, v.File, v.Full.Size)})
}

func (a *Desk) registered(path string) bool {
	for _, p := range a.registeredPorts() {
		if p.Path == path {
			return true
		}
	}
	return false
}

// portFlashLocal checks POST /admin/v1/ports/{id}/flash {"board",
// "version", "source": "local"}: a build made here, its full image at 0x0.
// The board's chip must be known: from identify (the bootloader answered),
// or from the agents deck firmware on it.
func (a *Desk) portFlashLocal(p PortRow, board, version string) (fwsvc.Plan, error) {
	switch {
	case !p.Registered:
		return fwsvc.Plan{}, refuse(http.StatusForbidden, "register the port first: the service only opens ports you said are yours")
	case a.p().Flasher == nil:
		return fwsvc.Plan{}, refuse(http.StatusNotImplemented, "this service can't flash boards")
	case p.Job != "" || a.held(p.Path):
		return fwsvc.Plan{}, apperrors.InTheWay(http.StatusConflict, "the service is writing to this board right now", p.Job)
	case p.State == PortUnplugged:
		return fwsvc.Plan{}, refuse(http.StatusConflict, "the board isn't plugged in")
	}
	v, code, err := a.openLocal(board, version)
	if err != nil {
		return fwsvc.Plan{}, refuse(code, err.Error())
	}
	if p.Device != "" {
		row, ok := a.deviceRow(p.Device)
		if ok && row.Chip != "" && !rule.SameChip(row.Chip, v.Chip) {
			return fwsvc.Plan{}, refuse(http.StatusConflict, fmt.Sprintf("the build of %s is for an %s, and %s is an %s", board, v.Chip, row.Name, row.Chip))
		}
		if !ok || row.Chip == "" {
			return fwsvc.Plan{}, refuse(http.StatusConflict, "agents deck doesn't know this board's chip: look at it again (identify)")
		}
	} else {
		chip, ok := a.chipOn(p)
		if !ok {
			return fwsvc.Plan{}, refuse(http.StatusConflict, "look at the board first (identify), so agents deck knows its chip")
		}
		if err := blankFit(v.Full, chip); err != nil {
			return fwsvc.Plan{}, refuse(http.StatusConflict, err.Error())
		}
	}
	return a.localFlash(p.info(), fwsvc.Job{Kind: "flash", Device: p.Device}, v), nil
}

// localCandidates: the newest builds made here that fit a chip with this
// much flash.
func (a *Desk) localCandidates(chip string, flashSize int64) []rule.Board {
	return a.builds().Latest().Candidates(chip, flashSize)
}
