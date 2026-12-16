package local

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// ConfigEdit is one edit of config.json, as agentctl sends it.
type ConfigEdit struct {
	// Op is set (Key, Value), link-add (Port, Baud), link-rm (Port),
	// account-add (Name, Dir, Color), account-default (Name) or account-rm
	// (Name).
	Op    string `json:"op"`
	Key   string `json:"key,omitempty"`
	Value string `json:"value,omitempty"`
	Port  string `json:"port,omitempty"`
	Baud  int    `json:"baud,omitempty"`
	Name  string `json:"name,omitempty"`
	Dir   string `json:"dir,omitempty"`
	Color string `json:"color,omitempty"`
}

// editConfig is POST /local/config: {"message"}, or 400 with why. Each
// edit, made or refused, gets a line in the audit log, as the socket's
// other writes do.
func editConfig(d Deps, w http.ResponseWriter, r *http.Request) {
	var e ConfigEdit
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&e); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "body must be a config edit")
		return
	}
	msg, err := d.EditConfig(e)
	code := http.StatusOK
	if err != nil {
		code = http.StatusBadRequest
	}
	if d.Audit != nil {
		d.Audit.Log(devices.AuditEntry{Device: "local", Action: "config " + e.Op, Status: code, Detail: e.what(err == nil)})
	}
	if err != nil {
		httpapi.WriteError(w, code, err.Error())
		return
	}
	httpapi.WriteJSON(w, code, map[string]string{"message": msg})
}

// what is the edit's subject, for the audit log: the setting (and its value
// once the edit is made, so a known setting), the port, or the account.
// Never a folder.
func (e ConfigEdit) what(made bool) string {
	switch {
	case e.Key != "" && made:
		return e.Key + " = " + e.Value
	case e.Key != "":
		return e.Key
	case e.Port != "":
		return e.Port
	}
	return e.Name
}
