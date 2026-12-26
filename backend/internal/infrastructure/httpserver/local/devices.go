package local

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// Bundle is what a provisioned device needs to connect: where, whom to trust,
// and its own certificate and key.
type Bundle struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	CA          string `json:"ca"`          // PEM: the deck's CA
	Fingerprint string `json:"fingerprint"` // the listener's certificate, for hosts its names don't cover
	Cert        string `json:"cert"`        // PEM: the device's certificate
	Key         string `json:"key"`         // PEM: the device's private key
}

// devicesRoutes: agentctl devices and pair.
func devicesRoutes(mux *http.ServeMux, deps func() Deps) {
	ready := func(w http.ResponseWriter, d Deps) bool {
		if d.Devices == nil || d.CA == nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "the network listener is off (deviceAddr in config.json)")
			return false
		}
		return true
	}
	mux.HandleFunc("GET /local/devices", func(w http.ResponseWriter, r *http.Request) {
		d := deps()
		if !ready(w, d) {
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"devices": d.Devices.List(), "ca": d.CA.Fingerprint(), "url": d.DeviceURL,
			"autoApprove": d.Devices.Settings().AutoApprove})
	})
	// Approving boards plugged in over USB by themselves: on or off, and the scope they get.
	mux.HandleFunc("POST /local/devices/auto-approve", func(w http.ResponseWriter, r *http.Request) {
		d := deps()
		if d.Devices == nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "no device registry")
			return
		}
		var b struct {
			USB   *bool  `json:"usb"`
			Scope string `json:"scope"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&b); err != nil || b.USB == nil {
			httpapi.WriteError(w, http.StatusBadRequest, `body must be {"usb": true|false, "scope": "view"|"act"}`)
			return
		}
		aa, err := d.DeviceService().SetAutoApprove("local", *b.USB, b.Scope)
		if err != nil {
			httpapi.WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, aa)
	})
	type nameScope struct {
		Name  string `json:"name"`
		Scope string `json:"scope"`
	}
	read := func(w http.ResponseWriter, r *http.Request) (string, access.Scope, bool) {
		var b nameScope
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil {
			httpapi.WriteError(w, http.StatusBadRequest, "bad json")
			return "", "", false
		}
		if b.Scope == "" {
			b.Scope = string(access.Act)
		}
		sc, err := access.ParseScope(b.Scope)
		if err == nil {
			err = devices.ValidName(b.Name)
		}
		if err != nil {
			httpapi.WriteError(w, http.StatusBadRequest, err.Error())
			return "", "", false
		}
		return b.Name, sc, true
	}
	// A one-time code for a device that makes its own key (POST /v1/pair).
	mux.HandleFunc("POST /local/devices/code", func(w http.ResponseWriter, r *http.Request) {
		d := deps()
		if !ready(w, d) {
			return
		}
		name, sc, ok := read(w, r)
		if !ok {
			return
		}
		code, expires, err := d.DeviceService().Code(name, sc)
		if err != nil {
			httpapi.WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]string{"code": code, "url": d.DeviceURL, "ca": d.CA.Fingerprint(),
			"expires": expires.UTC().Format(time.RFC3339)})
	})
	// A key and certificate made here, for a device you set up over SSH.
	mux.HandleFunc("POST /local/devices/provision", func(w http.ResponseWriter, r *http.Request) {
		d := deps()
		if !ready(w, d) {
			return
		}
		name, sc, ok := read(w, r)
		if !ok {
			return
		}
		cert, keyPEM, err := d.DeviceService().Provision(name, sc)
		if err != nil {
			httpapi.WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, Bundle{Name: name, URL: d.DeviceURL, CA: string(d.CA.PEM), Fingerprint: d.ServerFingerprint,
			Cert: string(cert.PEM), Key: string(keyPEM)})
	})
	mux.HandleFunc("POST /local/devices/{name}/{action}", func(w http.ResponseWriter, r *http.Request) {
		d := deps()
		if !ready(w, d) {
			return
		}
		name, svc := r.PathValue("name"), d.DeviceService()
		var err error
		switch r.PathValue("action") {
		case "revoke":
			err = svc.Revoke(name)
		case "approve":
			err = svc.Approve(name)
		case "repair": // a board pairs again over USB (a new key and certificate)
			err = svc.Repair(name)
		case "remove":
			err = svc.Remove(name)
		case "scope":
			var b nameScope
			_ = json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&b)
			err = svc.SetScope(name, b.Scope)
		default:
			httpapi.WriteError(w, http.StatusNotFound, "unknown action")
			return
		}
		switch {
		case errors.Is(err, devices.ErrUnknown):
			httpapi.WriteError(w, http.StatusNotFound, err.Error())
		case err != nil:
			httpapi.WriteError(w, http.StatusBadRequest, err.Error())
		default:
			d.Audit.Log(devices.AuditEntry{Device: "local", Action: r.PathValue("action") + " " + name, Status: http.StatusNoContent})
			w.WriteHeader(http.StatusNoContent)
		}
	})
}
