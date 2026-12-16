// Package firmware holds the release catalogue of board firmware: which
// boards a release has firmware for, where each image is written, and which
// board fits a chip or a USB id. Plain Go: no network, no files. The adapter
// that reads firmware-manifest.json and downloads the images is
// internal/infrastructure/firmware.
package firmware

import (
	"sort"
	"strings"
)

// USBID is a USB vendor and product id, lower-case hex.
type USBID struct {
	VID string `json:"vid"`
	PID string `json:"pid"`
}

// OTA is a board's over-the-air image: the app alone, for its second slot.
type OTA struct {
	File   string `json:"file"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Board is one board's firmware in a release.
type Board struct {
	Board     string   `json:"board"`           // folder under firmware/devices
	Name      string   `json:"name"`            // as people know it
	Chip      string   `json:"chip"`            // "ESP32-S3"
	Types     []string `json:"types,omitempty"` // every Hello.type its firmware reports
	USB       []USBID  `json:"usb,omitempty"`
	File      string   `json:"file"` // the full image
	Offset    uint32   `json:"offset"`
	Size      int64    `json:"size"`
	SHA256    string   `json:"sha256"`
	FlashSize int64    `json:"flash_size,omitempty"` // bytes; 0 when the release doesn't say
	OTA       *OTA     `json:"ota,omitempty"`
	Picture   string   `json:"picture,omitempty"` // a path in the repository
	Wifi      bool     `json:"wifi"`
	Version   string   `json:"version"`
}

// Catalog is a release's boards.
type Catalog struct {
	Version string  `json:"version"`
	Boards  []Board `json:"boards"`
}

// Board finds a board by its id.
func (c Catalog) Board(id string) (Board, bool) {
	for _, b := range c.Boards {
		if b.Board == id {
			return b, true
		}
	}
	return Board{}, false
}

// BoardForType is the board whose firmware reports this Hello type. Releases
// from before boards listed their types match only the board id itself.
func (c Catalog) BoardForType(helloType string) (Board, bool) {
	for _, b := range c.Boards {
		for _, t := range b.Types {
			if t == helloType {
				return b, true
			}
		}
	}
	return c.Board(helloType)
}

// Candidates are the boards whose firmware fits a chip (as the bootloader
// names it, "ESP32-S3") with this much flash (0: unknown), the ones made for
// exactly that flash size first.
func (c Catalog) Candidates(chip string, flashSize int64) []Board {
	want := normChip(chip)
	var out []Board
	for _, b := range c.Boards {
		if normChip(b.Chip) != want {
			continue
		}
		if flashSize > 0 {
			need := b.FlashSize
			if need == 0 {
				need = b.Size
			}
			if need > flashSize {
				continue
			}
		}
		out = append(out, b)
	}
	sort.SliceStable(out, func(i, j int) bool {
		ei, ej := out[i].FlashSize == flashSize, out[j].FlashSize == flashSize
		if ei != ej {
			return ei
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// ForUSB are the boards that use this USB id (lower-case hex).
func (c Catalog) ForUSB(vid, pid string) []Board {
	var out []Board
	for _, b := range c.Boards {
		for _, u := range b.USB {
			if strings.EqualFold(u.VID, vid) && strings.EqualFold(u.PID, pid) {
				out = append(out, b)
				break
			}
		}
	}
	return out
}

func normChip(s string) string {
	return strings.NewReplacer("-", "", "_", "", " ", "").Replace(strings.ToLower(s))
}

// SameChip: two chip names ("ESP32-S3", "esp32s3") are the same chip.
func SameChip(a, b string) bool { return normChip(a) == normChip(b) }
