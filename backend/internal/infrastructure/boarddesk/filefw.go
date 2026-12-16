package boarddesk

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/boardfile"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/boardinstall"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	fwsvc "github.com/brushknight/agents-deck/backend/internal/application/services/firmware"
	rule "github.com/brushknight/agents-deck/backend/internal/domain/firmware"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/firmware"
)

// Installing a firmware file picked on this computer (a build of your own),
// the same as `agentctl link update --image` (over Wi-Fi) and `agentctl
// flash <port> <image.bin>` (over USB) do. Two calls: the page uploads the
// file (POST /admin/v1/devices/{id}/firmware-file), which is read and
// refused right there when it is the wrong kind or for another chip; then,
// after the person confirmed, POST /admin/v1/devices/{id}/install-file
// installs it. Only the management API takes these, so only this computer
// does (the unix socket and the loopback dashboard behind its login); they
// are the boardfile and boardinstall commands, marked Local.
//
// A file picked here is the owner's explicit choice and isn't checked
// against a release signature; the board checks what it always checks (its
// board name in the offer, the image's SHA-256, the bootloader's checks).

// LocalFirmware takes an app image from a file for an update over Wi-Fi
// (the Deck Link hub's AddLocalImage): the next offer of board's version serves it.
type LocalFirmware interface {
	AddLocalImage(board, version, path string) (int64, error)
}

// fileTTL is how long an uploaded file waits for its install; fileKeep how
// long the file stays on disk (a board on Wi-Fi may resume its download).
const (
	fileTTL  = time.Hour
	fileKeep = 24 * time.Hour
)

// FileUpload is what POST /admin/v1/devices/{id}/firmware-file answers.
type FileUpload struct {
	File    string `json:"file"` // the id to install it with
	Name    string `json:"name"` // the file's name as picked
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
	Kind    string `json:"kind"`              // app | full
	Chip    string `json:"chip"`              // from the image header
	Version string `json:"version,omitempty"` // from the image, when it says one
	Project string `json:"project,omitempty"`
	Via     string `json:"via"`             // wifi | usb: how it would be installed
	Board   string `json:"board,omitempty"` // the board name the offer carries (wifi)
	// ChipChecked: the board's chip is known and matched the image's.
	ChipChecked bool   `json:"chipChecked"`
	Device      string `json:"device"`
	// Port: the USB port of a board with no agents deck firmware yet, which
	// the file was picked for (POST /admin/v1/ports/{id}/firmware-file).
	Port string `json:"port,omitempty"`
	path string
	at   time.Time
}

type fileBook struct {
	mu    sync.Mutex
	files map[string]FileUpload
}

// versionName: a version as Hello carries it (23 bytes) and as it goes into
// the download's path (build_info.py's rule).
var versionName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,22}$`)

// boardLinks: how a board is connected now.
func (a *Desk) boardLinks(name string) (usbPath string, wifi, ble bool) {
	for _, l := range a.linksNow() {
		if l.Board != name {
			continue
		}
		switch l.Transport {
		case boardlink.OverSerial:
			usbPath = l.Where
		case boardlink.OverWifi:
			wifi = true
		case boardlink.OverBLE:
			ble = true
		}
	}
	return
}

// fileWays: how a firmware file would reach a board row now, or why it can't.
func (a *Desk) fileWays(row DeviceRow) ([]string, string) {
	if row.State != "active" {
		return nil, "approve the board first"
	}
	usbPath, wifi, ble := a.boardLinks(row.ID)
	var ways []string
	if usbPath != "" && a.p().Flasher != nil {
		ways = append(ways, "usb")
	}
	if wifi && a.p().OTA != nil && a.p().Local != nil {
		ways = append(ways, "wifi")
	}
	switch {
	case len(ways) > 0:
		return ways, ""
	case wifi:
		return nil, "this build can't send a file over Wi-Fi: plug the board in with a USB cable"
	case ble:
		return nil, boardlink.ErrOnBluetooth.Error()
	}
	return nil, "connect it over USB or Wi-Fi first"
}

// takeFirmwareFile checks a file picked for a board (POST
// /admin/v1/devices/{id}/firmware-file, the boardfile command) and keeps it.
func (a *Desk) takeFirmwareFile(c boardfile.BoardFileCommand) (any, error) {
	d, row, err := a.fileDevice(c.Device)
	if err != nil {
		return nil, err
	}
	if len(row.FileVia) == 0 {
		return nil, refuse(http.StatusConflict, row.Name+": "+row.FileNote)
	}
	up, info, err := a.receiveFile(c.File, c.Size, c.FileName)
	if err != nil {
		return nil, err
	}
	defer os.Remove(up.path) // the upload, unless it was kept under its id
	up.Device = d.Name
	if row.Chip != "" {
		if !rule.SameChip(row.Chip, info.Chip) {
			return nil, refuse(http.StatusBadRequest, fmt.Sprintf("this file is for an %s, and %s is an %s: pick the firmware built for this board", info.Chip, row.Name, row.Chip))
		}
		up.ChipChecked = true
	}
	via, err := fileVia(info, row)
	if err != nil {
		return nil, refuse(http.StatusBadRequest, err.Error())
	}
	up.Via = via
	if via == "wifi" {
		up.Board = otaBoard(row, d)
	}
	return a.keepFile(up)
}

// receiveFile reads the uploaded file (body, its length as the request
// said it, and the name it was picked under) into the files folder and
// reads its headers. It answers the upload so far, its file at up.path (a
// temporary name the caller removes unless keepFile kept it), or the
// refusal.
func (a *Desk) receiveFile(body io.Reader, length int64, picked string) (FileUpload, firmware.ImageInfo, error) {
	if length > firmware.MaxFileImage {
		return FileUpload{}, firmware.ImageInfo{}, refuse(http.StatusRequestEntityTooLarge, firmware.ErrTooBig.Error())
	}
	name := cleanFileName(picked)
	dir := filepath.Join(a.p().DataDir, "firmware-files")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return FileUpload{}, firmware.ImageInfo{}, refuse(http.StatusInternalServerError, err.Error())
	}
	a.pruneFiles(dir)
	tmp, err := os.CreateTemp(dir, "upload-*.bin")
	if err != nil {
		return FileUpload{}, firmware.ImageInfo{}, refuse(http.StatusInternalServerError, err.Error())
	}
	defer tmp.Close()
	fail := func(code int, msg string) (FileUpload, firmware.ImageInfo, error) {
		tmp.Close()
		os.Remove(tmp.Name())
		return FileUpload{}, firmware.ImageInfo{}, refuse(code, msg)
	}
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(tmp, hash), body)
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		return fail(http.StatusRequestEntityTooLarge, firmware.ErrTooBig.Error())
	case err != nil:
		return fail(http.StatusBadRequest, "couldn't read the file: "+err.Error())
	case size == 0:
		return fail(http.StatusBadRequest, "the file is empty")
	}
	info, err := firmware.InspectImage(tmp, size)
	if err != nil {
		return fail(http.StatusBadRequest, err.Error())
	}
	return FileUpload{Name: name, Size: size, SHA256: hex.EncodeToString(hash.Sum(nil)), Kind: info.Kind, Chip: info.Chip,
		Version: info.Version, Project: info.Project, path: tmp.Name()}, info, nil
}

// keepFile files an upload that passed its checks under its id, for the
// install, and answers it.
func (a *Desk) keepFile(up FileUpload) (FileUpload, error) {
	up.File = up.SHA256[:16]
	dst := filepath.Join(filepath.Dir(up.path), up.File+".bin")
	if err := filestore.Rename(up.path, dst); err != nil {
		return FileUpload{}, refuse(http.StatusInternalServerError, err.Error())
	}
	up.path, up.at = dst, time.Now()
	a.files.mu.Lock()
	if a.files.files == nil {
		a.files.files = map[string]FileUpload{}
	}
	a.files.files[up.File] = up
	a.files.mu.Unlock()
	return up, nil
}

// upload is a kept file while it is still here, when ok says it is the
// one (picked for this device or port).
func (a *Desk) upload(id string, ok func(FileUpload) bool) (FileUpload, bool) {
	a.files.mu.Lock()
	up, found := a.files.files[id]
	a.files.mu.Unlock()
	if !found || !ok(up) || time.Since(up.at) > fileTTL {
		return FileUpload{}, false
	}
	if _, err := os.Stat(up.path); err != nil {
		return FileUpload{}, false
	}
	return up, true
}

// fileVia picks how a file reaches the board: an app image over Wi-Fi, a
// full image over USB.
func fileVia(info firmware.ImageInfo, row DeviceRow) (string, error) {
	has := func(w string) bool { return contains(row.FileVia, w) }
	switch info.Kind {
	case firmware.ImageApp:
		if !has("wifi") {
			return "", errors.New("this is an app image, which goes over Wi-Fi, and " + row.Name + " isn't on Wi-Fi now. Over USB, pick the full image (the release's agents-deck-<board>-<version>.bin, or a merged image written at 0x0)")
		}
		if info.Size > boardlink.MaxAppImage {
			return "", fmt.Errorf("this app image is %s: an app slot holds %s", megabytes(info.Size), megabytes(boardlink.MaxAppImage))
		}
		return "wifi", nil
	case firmware.ImageFull:
		if !has("usb") {
			return "", errors.New("this is a full image, which is written over USB, and " + row.Name + " isn't plugged in. Plug it in, or pick the app image (.app.bin, or .pio/build/<env>/firmware.bin) to send it over Wi-Fi")
		}
		return "usb", nil
	}
	return "", errors.New("an image of a kind agents deck doesn't install")
}

// otaBoard is the board name an offer carries: its firmware/devices folder,
// which the board compares with its own before it takes the update.
func otaBoard(row DeviceRow, d devices.Device) string {
	if row.Board != "" {
		return row.Board
	}
	return boardlink.BoardOfType(d.Type)
}

// planInstallFile checks POST /admin/v1/devices/{id}/install-file {"file",
// "version"} (the boardinstall command).
func (a *Desk) planInstallFile(c boardinstall.BoardInstallCommand) (fwsvc.Plan, error) {
	d, row, err := a.fileDevice(c.Device)
	if err != nil {
		return fwsvc.Plan{}, err
	}
	var b struct {
		File    string `json:"file"`
		Version string `json:"version"`
	}
	if err := readJSON(c.Body, 1024, &b); err != nil {
		return fwsvc.Plan{}, refuse(http.StatusBadRequest, err.Error())
	}
	up, ok := a.upload(b.File, func(up FileUpload) bool { return up.Device == d.Name })
	if !ok {
		return fwsvc.Plan{}, refuse(http.StatusNotFound, "that file isn't here any more: pick it again")
	}
	if j, ok := a.jobs.running(func(j fwsvc.Job) bool { return j.Device == d.Name || (row.Port != "" && j.Port == row.Port) }); ok {
		return fwsvc.Plan{}, apperrors.InTheWay(http.StatusConflict, row.Name+" is already updating", j.ID)
	}
	if !contains(row.FileVia, up.Via) {
		where := map[string]string{"wifi": "on Wi-Fi", "usb": "plugged in"}[up.Via]
		return fwsvc.Plan{}, refuse(http.StatusConflict, row.Name+" isn't "+where+" any more")
	}
	switch up.Via {
	case "wifi":
		version := strings.TrimSpace(b.Version)
		if version == "" {
			version = up.Version
		}
		if !versionName.MatchString(version) {
			return fwsvc.Plan{}, refuse(http.StatusBadRequest, "give the version the firmware reports (at most 23 letters, digits, dots, dashes, plus signs or underscores, like 0.2.0-dev.5)")
		}
		if _, err := a.p().Local.AddLocalImage(up.Board, version, up.path); err != nil {
			return fwsvc.Plan{}, refuse(http.StatusBadRequest, err.Error())
		}
		return otaPlan(fwsvc.Job{Kind: "board-update", Device: d.Name, Board: up.Board, Version: version, File: up.Name,
			Stage: "offered", Message: "Offering " + up.Name + " to the board over Wi-Fi"}, d.Name, up.Board, version), nil
	case "usb":
		usbPath, _, _ := a.boardLinks(d.Name)
		info, ok := a.portByPath(usbPath)
		if !ok {
			return fwsvc.Plan{}, refuse(http.StatusConflict, "the board's port isn't there any more")
		}
		return flashPlan(info, fwsvc.Job{Kind: "board-update", Device: d.Name, Board: row.Board, Version: up.Version, File: up.Name},
			0, fwsvc.Image{Path: up.path, Steps: []string{fmt.Sprintf("Using %s (%s, not checked against a release)", up.Name, megabytes(up.Size))}}), nil
	default:
		return fwsvc.Plan{}, refuse(http.StatusBadRequest, "that file can't be installed")
	}
}

// fileDevice: the board both calls are about, with its row now.
func (a *Desk) fileDevice(id string) (devices.Device, DeviceRow, error) {
	if a.p().Devices == nil {
		return devices.Device{}, DeviceRow{}, refuse(http.StatusServiceUnavailable, "this service keeps no devices")
	}
	d, ok := a.p().Devices.Get(id)
	if !ok {
		return d, DeviceRow{}, refuse(http.StatusNotFound, "no device called "+id)
	}
	if d.Kind != devices.Serial || d.Revoked {
		return d, DeviceRow{}, refuse(http.StatusBadRequest, id+" isn't a board that takes firmware")
	}
	for _, row := range a.deviceRows() {
		if row.ID == id {
			return d, row, nil
		}
	}
	return d, DeviceRow{}, refuse(http.StatusNotFound, "no device called "+id)
}

// cleanFileName keeps a file's base name in printable characters, for
// showing. The page sends it percent-encoded (a header carries no Unicode).
func cleanFileName(s string) string {
	if u, err := url.PathUnescape(s); err == nil {
		s = u
	}
	s = filepath.Base(strings.ReplaceAll(s, `\`, "/"))
	var b strings.Builder
	for _, c := range s {
		if c >= 0x20 && c != 0x7f && b.Len() < 120 {
			b.WriteRune(c)
		}
	}
	if out := b.String(); out != "" && out != "." && out != "/" {
		return out
	}
	return "firmware.bin"
}

// pruneFiles forgets uploads past their time and removes old files.
func (a *Desk) pruneFiles(dir string) {
	a.files.mu.Lock()
	for id, f := range a.files.files {
		if time.Since(f.at) > fileTTL {
			delete(a.files.files, id)
		}
	}
	a.files.mu.Unlock()
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > fileKeep {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}
