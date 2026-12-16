package decklink

import (
	"encoding/hex"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	readdeck "github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/decklink/linkpb"
)

// Core is the port Deck Link needs from the deck: the read model, the
// device registry and audit log, the bus for a board's commands, and
// pairing. The HTTP server implements it (server.Server); the daemon wires
// it in (cmd/agentctl).
type Core interface {
	// DeckModel is the deck's read model: the state and what a board sees.
	DeckModel() *readdeck.Model
	// Changes is the deck's change feed.
	Changes() (<-chan struct{}, func())
	// BoardRegistry is the registry boards register in (nil: none).
	BoardRegistry() *devices.Registry
	// AuditLog appends to the deck's audit log; Touch tells the dashboard
	// something changed.
	AuditLog(e devices.AuditEntry)
	Touch()
	// Commands is the deck's bus, where a board's commands and queries go
	// (board_calls.go); LockWait is how long one waits for an agent another
	// action holds.
	Commands() *bus.Bus
	LockWait() time.Duration
	// Need is the scope the web API reads from a route's method and path.
	Need(method, path string) access.Scope
	// LogCall writes a call's audit line as the API writes it, and
	// AuditRefused the line of one refused for its scope.
	LogCall(who, method, path string, code int, note string)
	AuditRefused(d devices.Device, method, path string, need access.Scope)
	// RemoteAgent: path is a call for another machine's agent; RemoteCall
	// sends it there, with the API's audit lines, and gives the answer.
	RemoteAgent(path string) (id, rest string, ok bool)
	RemoteCall(who devices.Device, method, path, id, rest string, raw []byte) (int, []byte)
	// Machines is GET /v1/machines's answer: the workspace's machines.
	Machines() map[string]any
	// PairBoard issues an approved board its Wi-Fi certificate from a CSR,
	// or an HTTP status and error.
	PairBoard(d devices.Device, csr []byte) (cert []byte, serial string, code int, err error)
	// BoardListener is where a paired board reaches the network listener.
	BoardListener() (hosts []string, port int, fingerprint string, ca []byte)
}

// ServerDeck is the daemon behind a session, through its Core: its store,
// its device registry and its bus (the web API's scopes, audit lines and
// answers).
type ServerDeck struct{ S Core }

func (d ServerDeck) Snapshot() model.State { return d.S.DeckModel().Snapshot() }

// Motion notes whether a board has a motion sensor (from its Hello).
func (d ServerDeck) Motion(name string, on bool) {
	if r := d.S.BoardRegistry(); r != nil {
		r.SetMotion(name, on)
	}
}

// View is the state as this board sees it (without agents another screen
// took: the deck read model's View).
func (d ServerDeck) View(st model.State, viewer string) model.State {
	return d.S.DeckModel().View(st, viewer)
}

func (d ServerDeck) Changes() (<-chan struct{}, func()) { return d.S.Changes() }

func (d ServerDeck) Board(id, typ, fw string) (devices.Device, error) {
	return d.S.BoardRegistry().Board(id, typ, fw)
}

func (d ServerDeck) Device(name string) (devices.Device, bool) { return d.S.BoardRegistry().Get(name) }

// Call runs a board's command or query on the server's bus, as the board.
func (d ServerDeck) Call(dev devices.Device, m bus.Message, body any) (int, []byte) {
	return deckCalls{d.S}.call(dev, m, body)
}

// Read answers a board's read of a route with no query on the bus yet.
func (d ServerDeck) Read(dev devices.Device, route string) (int, []byte) {
	return deckCalls{d.S}.read(dev, route)
}

// Audit appends to the deck's audit log (the firmware download).
func (d ServerDeck) Audit(e devices.AuditEntry) { d.S.AuditLog(e) }

// AutoApprove approves a new board plugged into a registered USB port, when
// the registry's setting allows it, and audits it.
func (d ServerDeck) AutoApprove(dev devices.Device, port string) (devices.Device, bool) {
	nd, ok, err := d.S.BoardRegistry().AutoApproveUSB(dev.Name)
	if err != nil {
		log.Printf("link %s: approving %s automatically: %v", port, dev.Name, err)
		return dev, false
	}
	if !ok {
		return nd, false
	}
	d.S.AuditLog(devices.AuditEntry{Device: nd.Name, Action: "approve", Status: http.StatusOK,
		Detail: "approved automatically over USB on " + port + ", scope " + string(nd.Scope)})
	log.Printf("link %s: %s approved automatically over USB (scope %s)", port, nd.Name, nd.Scope)
	d.S.Touch() // the devices list on the web dashboard
	return nd, true
}

// Pair issues the board's Wi-Fi certificate (Core.PairBoard) and says
// where to use it: the network listener's names and addresses, its port and
// its certificate's fingerprint, and the deck's CA.
func (d ServerDeck) Pair(dev devices.Device, csr []byte) (*linkpb.CertIssued, int, string) {
	cert, serial, code, err := d.S.PairBoard(dev, csr)
	if err != nil {
		return nil, code, err.Error()
	}
	hosts, port, fp, ca := d.S.BoardListener()
	if len(hosts) > limits["CertIssued.hosts"].count {
		hosts = hosts[:limits["CertIssued.hosts"].count]
	}
	return &linkpb.CertIssued{Cert: cert, Ca: ca, Hosts: hosts, Port: uint32(port),
		ServerFingerprint: fingerprintBytes(fp), DeviceName: dev.Name, CertSerial: serial}, http.StatusOK, ""
}

// fingerprintBytes turns "sha256:AB:CD:…" into its 32 bytes (nil if malformed).
func fingerprintBytes(fp string) []byte {
	hexs := strings.ReplaceAll(strings.TrimPrefix(fp, "sha256:"), ":", "")
	b, err := hex.DecodeString(hexs)
	if err != nil || len(b) != 32 {
		return nil
	}
	return b
}
