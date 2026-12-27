package node

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	resultsport "github.com/brushknight/agents-deck/backend/internal/application/ports/out/results"
	"github.com/brushknight/agents-deck/backend/internal/domain/results"
)

// MaxResultsAnswer caps a results answer on the link: a file at
// results.MaxFile as base64, with room for the rest.
const MaxResultsAnswer = results.MaxFile/3*4 + 1<<20

// resultsWait is how long a read of another machine's agent's results may
// take there (git on a big repository, a file over a slow link).
const resultsWait = 60 * time.Second

// ServeResults: POST /node/v1/results from a node: a read of one of this
// machine's agents' results (resultsport.Request), answered now. It is a
// read: no key, no outbox. The machine is looked up again by its
// certificate first, as a call from the outbox is (runOnce).
func (m *Manager) ServeResults(w http.ResponseWriter, r *http.Request, from devices.Device) {
	var req resultsport.Request
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil || req.Agent == "" {
		writeErr(w, http.StatusBadRequest, "bad json")
		return
	}
	if m.Devices != nil {
		d, ok := m.Devices.ByCertSerial(from.CertSerial)
		if !ok || d.Kind != devices.Node || d.Name != from.Name {
			writeErr(w, http.StatusForbidden, m.Name+" no longer has "+from.Name+" in its workspace, or not with this certificate")
			return
		}
		from = d
	}
	if m.ReadResults == nil {
		writeErr(w, http.StatusNotImplemented, "this machine reads no results for others")
		return
	}
	code, body := m.ReadResults(r.Context(), from, req)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write(body)
}

// Read sends a read of one of machine's agents' results there, now (a
// machine out of reach is an error: a read waits for nobody), and gives
// its answer. Its refusals come back with their status
// (*apperrors.Refusal).
func (m *Manager) Read(ctx context.Context, machine string, req resultsport.Request) (resultsport.Answer, error) {
	var ans resultsport.Answer
	if !m.reachable(machine) {
		return ans, apperrors.Refuse(http.StatusServiceUnavailable, machine+" is "+AwayWord+", so its agent's results can't be read now")
	}
	c, x, err := m.linkClient(machine)
	if err != nil {
		return ans, err
	}
	cctx, cancel := context.WithTimeout(ctx, resultsWait)
	defer cancel()
	req.By += "@" + m.Name // who asked, and where
	b, _ := json.Marshal(req)
	hr, _ := http.NewRequestWithContext(cctx, http.MethodPost, "https://"+x.Address+"/node/v1/results", bytes.NewReader(b))
	hr.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(hr)
	if err != nil {
		return ans, apperrors.Refuse(http.StatusServiceUnavailable, machine+" didn't answer: "+briefErr(err).Error())
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxResultsAnswer+1))
	if err != nil {
		return ans, apperrors.Refuse(http.StatusBadGateway, machine+" stopped answering: "+briefErr(err).Error())
	}
	if len(raw) > MaxResultsAnswer {
		return ans, apperrors.Refuse(http.StatusBadGateway, machine+" sent an answer over the limit")
	}
	if resp.StatusCode >= 300 {
		var e struct{ Error string }
		_ = json.Unmarshal(raw, &e)
		if e.Error == "" {
			e.Error = resp.Status
		}
		return ans, apperrors.Refuse(resp.StatusCode, results.Clean(e.Error, 500, false))
	}
	if err := json.Unmarshal(raw, &ans); err != nil {
		return ans, apperrors.Refuse(http.StatusBadGateway, machine+" sent an answer that isn't one")
	}
	return ans, nil
}
