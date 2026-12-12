package server

import (
	"encoding/json"
	"io"
	"net/http"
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

// editConfig is POST /local/config: {"message"}, or 400 with why.
func (s *Server) editConfig(w http.ResponseWriter, r *http.Request) {
	var e ConfigEdit
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&e); err != nil {
		writeErr(w, http.StatusBadRequest, "body must be a config edit")
		return
	}
	msg, err := s.EditConfig(e)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": msg})
}
