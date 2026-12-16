package boarddesk

import (
	"errors"
	"io"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
)

// Each board's uplinks on the boards page, and its uplink preference.

// UplinkRow is one way a board reaches this computer right now.
type UplinkRow struct {
	Via    string `json:"via"`              // usb | wifi | bluetooth
	State  string `json:"state"`            // in use | standing by | connecting | not used | off
	Detail string `json:"detail,omitempty"` // the port, the address, or why it stands by
}

// deviceUplink: {"uplink": "auto" | "wifi" | "ble"}.
func (a *Desk) deviceUplink(body io.Reader, d devices.Device) error {
	var b struct {
		Uplink string `json:"uplink"`
	}
	if err := readJSON(body, 1024, &b); err != nil {
		return err
	}
	pref := strings.TrimSpace(b.Uplink)
	if pref == "" || !boardlink.ValidUplink(pref) {
		return errors.New("the uplink is auto, wifi or ble")
	}
	if pref == boardlink.UplinkBLE && d.BLE == "" {
		return errors.New(d.Name + " isn't added over Bluetooth on this computer: add it first (agentctl bluetooth add)")
	}
	return a.p().Devices.SetUplink(d.Name, pref)
}

// uplinkRows fills a board's uplinks: in use, standing by, connecting.
func (a *Desk) uplinkRows(row *DeviceRow, d devices.Device, links []boardlink.LinkInfo) {
	row.UplinkPref = d.Uplink
	if row.UplinkPref == "" {
		row.UplinkPref = boardlink.UplinkAuto
	}
	row.Bluetooth = d.BLE != ""
	row.HasBluetooth = row.Bluetooth || (row.BLEState != "" && row.BLEState != "not supported")
	have := map[string]bool{}
	for _, l := range links {
		via := map[string]string{boardlink.OverSerial: "usb", boardlink.OverWifi: "wifi", boardlink.OverBLE: "bluetooth"}[l.Transport]
		if via == "" || have[via] {
			continue
		}
		have[via] = true
		row.Uplinks = append(row.Uplinks, UplinkRow{Via: via, State: "in use", Detail: l.Where})
	}
	if d.BLE != "" && !have["bluetooth"] && a.p().Bluetooth != nil {
		ls := a.p().Bluetooth.State(d)
		r := UplinkRow{Via: "bluetooth", State: ls.State}
		switch ls.State {
		case "standing by":
			r.Detail = "it uses " + map[string]string{boardlink.OverSerial: "USB", boardlink.OverWifi: "Wi-Fi"}[ls.Uses]
		case "connecting":
			r.Detail = "waiting for it to come in range"
		case "not used":
			r.Detail = "its uplink preference is " + row.UplinkPref
		case "off":
			r.Detail = a.p().Bluetooth.Status().Why
		}
		if ls.Problem != "" && r.State != "standing by" && r.State != "not used" {
			r.Detail = ls.Problem
		}
		if r.State != "" && r.State != "connected" {
			row.Uplinks = append(row.Uplinks, r)
		}
	}
	// Wi-Fi, for a board paired for it but not on it now.
	if d.CertSerial != "" && !have["wifi"] {
		r := UplinkRow{Via: "wifi", State: "not connected", Detail: "it isn't on the network now"}
		switch {
		case !boardlink.UplinkAllowed(d, boardlink.OverWifi):
			r.State, r.Detail = "not used", "its uplink preference is "+row.UplinkPref
		case have["usb"]:
			r.State, r.Detail = "standing by", "it uses USB"
		}
		row.Uplinks = append(row.Uplinks, r)
	}
}
