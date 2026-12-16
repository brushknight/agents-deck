package local

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/device"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// linkRoutes: agentctl link (boards and ports, Wi-Fi, firmware). The Wi-Fi
// routes are on the unix socket only, with no /v1 counterpart: /v1 is
// reachable from the network, and a Wi-Fi password shouldn't travel further
// than this Mac and the board's USB cable.
func linkRoutes(mux *http.ServeMux, deps func() Deps) {
	mux.HandleFunc("POST /local/link/wifi", func(w http.ResponseWriter, r *http.Request) { linkWifi(deps(), w, r) })
	mux.HandleFunc("POST /local/link/wifi-default", func(w http.ResponseWriter, r *http.Request) { linkWifiDefault(deps(), w, r) })
	mux.HandleFunc("/local/link/firmware", func(w http.ResponseWriter, r *http.Request) { linkFirmware(deps(), w, r) })
	mux.HandleFunc("GET /local/link", func(w http.ResponseWriter, r *http.Request) {
		d := deps()
		if d.LinkStatus == nil {
			httpapi.WriteJSON(w, http.StatusOK, map[string]any{"ports": []any{}, "boards": []any{}})
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, d.LinkStatus())
	})
}

// linkWifi: POST /local/link/wifi {"device", "ssid", "password", "forget"}.
// The password goes straight to the board over USB serial and is never
// stored, logged or audited on the Mac.
func linkWifi(d Deps, w http.ResponseWriter, r *http.Request) {
	var b struct {
		Device     string `json:"device"`
		SSID       string `json:"ssid"`
		Password   string `json:"password"`
		Forget     bool   `json:"forget"`
		UseDefault bool   `json:"useDefault"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.Device == "" {
		httpapi.WriteError(w, http.StatusBadRequest, `body must be {"device", "ssid", "password"}, {"device", "forget": true} or {"device", "useDefault": true}`)
		return
	}
	if b.UseDefault {
		linkWifiUseDefault(d, w, b.Device)
		return
	}
	if !b.Forget {
		if err := device.CheckWifi(b.SSID, b.Password); err != nil {
			httpapi.WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if d.LinkWifi == nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "Deck Link is off")
		return
	}
	code, msg := d.LinkWifi(b.Device, b.SSID, b.Password, b.Forget)
	what := "set"
	if b.Forget {
		what = "forget"
	}
	if d.Audit != nil {
		d.Audit.Log(devices.AuditEntry{Device: "local", Action: "wifi " + b.Device, Status: code, Detail: what})
	}
	if code >= 300 {
		httpapi.WriteError(w, code, msg)
		return
	}
	// Its own network (or none): the default network leaves it alone.
	if d.Devices != nil {
		if err := d.Devices.SetWifiOwn(b.Device, true); err != nil {
			log.Printf("wifi %s: %v", b.Device, err)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// linkWifiUseDefault: the board follows the default network again; on USB
// right now, it gets it at once. Answers {"sent", "message"}.
func linkWifiUseDefault(d Deps, w http.ResponseWriter, dev string) {
	if d.Devices == nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "no device registry")
		return
	}
	if err := d.Devices.SetWifiOwn(dev, false); err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, devices.ErrUnknown) {
			code = http.StatusNotFound
		}
		httpapi.WriteError(w, code, err.Error())
		return
	}
	d.Audit.Log(devices.AuditEntry{Device: "local", Action: "wifi " + dev, Status: http.StatusOK, Detail: "use default"})
	sent, msg := false, "it gets the default network next time it is plugged in"
	if d.LinkWifiUseDefault != nil {
		code, m := d.LinkWifiUseDefault(dev)
		switch {
		case code < 300:
			sent, msg = true, "sent the default network: it is testing it"
		case code == http.StatusConflict || code == http.StatusNotFound:
			msg = m
		default:
			httpapi.WriteError(w, code, m)
			return
		}
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"sent": sent, "message": msg})
}

// linkWifiDefault: POST /local/link/wifi-default {"ssid", "password"} or
// {"forget": true}. Like linkWifi, the password goes to the OS secret store
// (the Keychain) and to boards over USB, and is never logged or audited.
func linkWifiDefault(d Deps, w http.ResponseWriter, r *http.Request) {
	var b struct {
		SSID     string `json:"ssid"`
		Password string `json:"password"`
		Forget   bool   `json:"forget"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, `body must be {"ssid", "password"} or {"forget": true}`)
		return
	}
	if !b.Forget {
		if err := device.CheckWifi(b.SSID, b.Password); err != nil {
			httpapi.WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if d.LinkWifiDefault == nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "Deck Link is off")
		return
	}
	what := "wifi default set"
	if b.Forget {
		what = "wifi default cleared"
	}
	if err := d.LinkWifiDefault(b.SSID, b.Password, b.Forget); err != nil {
		d.Audit.Log(devices.AuditEntry{Device: "local", Action: what, Status: http.StatusInternalServerError})
		httpapi.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	d.Audit.Log(devices.AuditEntry{Device: "local", Action: what, Status: http.StatusNoContent})
	w.WriteHeader(http.StatusNoContent)
}

// linkFirmware: POST /local/link/firmware {"device", "board", "version",
// "file"} (`agentctl link update`): offers a board on Wi-Fi an app image
// from a file on this Mac. GET lists every board's firmware and its last
// update. Audited as "firmware <device>".
func linkFirmware(d Deps, w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if d.LinkFirmwareStatus == nil {
			httpapi.WriteJSON(w, http.StatusOK, []any{})
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, d.LinkFirmwareStatus())
		return
	}
	var b struct {
		Device  string `json:"device"`
		Board   string `json:"board"`
		Version string `json:"version"`
		File    string `json:"file"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.Device == "" || b.Board == "" ||
		b.Version == "" || b.File == "" {
		httpapi.WriteError(w, http.StatusBadRequest, `body must be {"device", "board", "version", "file"}`)
		return
	}
	if d.LinkFirmware == nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "Deck Link is off")
		return
	}
	code, msg := d.LinkFirmware(b.Device, b.Board, b.Version, b.File)
	if d.Audit != nil {
		d.Audit.Log(devices.AuditEntry{Device: "local", Action: "firmware " + b.Device, Status: code, Detail: b.Board + " " + b.Version})
	}
	if code >= 300 {
		httpapi.WriteError(w, code, msg)
		return
	}
	httpapi.WriteJSON(w, code, map[string]string{"message": msg})
}
