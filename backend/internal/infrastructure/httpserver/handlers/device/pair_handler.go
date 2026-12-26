// Package device holds the API's route for a new device: POST /v1/pair,
// the one route the network listener serves without a certificate.
package device

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	devicesvc "github.com/brushknight/agents-deck/backend/internal/application/services/device"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// Pairing is what pairing needs from the deck, asked on every request.
type Pairing struct {
	// Pair redeems the code for the request's key (devicesvc.Service.Pair).
	Pair func(code, csrPEM string) (devicesvc.Paired, error)
	// CA is the deck's CA certificate (PEM), which the device trusts from now on.
	CA func() []byte
}

// Pair serves POST /v1/pair {"code", "csr"} → {"name", "cert", "ca"}. The
// code (from `agentctl pair <name>`, 2 minutes, single use) names the
// device and its scope; the request's key becomes the device's. A wrong
// code is answered slowly, as probing is.
func Pair(p Pairing) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Code string `json:"code"`
			CSR  string `json:"csr"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16384)).Decode(&body); err != nil {
			httpapi.WriteError(w, http.StatusBadRequest, "bad json")
			return
		}
		paired, err := p.Pair(body.Code, body.CSR)
		switch {
		case errors.Is(err, apperrors.ErrBadPairingCode):
			time.Sleep(300 * time.Millisecond)
			httpapi.WriteError(w, http.StatusUnauthorized, err.Error())
			return
		case err != nil:
			httpapi.WriteError(w, httpapi.DeviceStatusOf(err), err.Error())
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]string{"name": paired.Name, "cert": string(paired.Cert.PEM), "ca": string(p.CA())})
	}
}
