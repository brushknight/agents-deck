// Package control is the service behind the deck's own service controls in
// Settings: restart it, add or remove the agentctl command for terminals,
// and show its data folder. Each command needs admin and works on this
// computer only: the bus refuses it from the network, and the management
// API that sends it is never on the network listener.
//
// Starting at login is ports/out/login (a restart re-registers the service,
// which restarts it); the agentctl command is ports/out/clilink.
package control

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/clilinkset"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/datafolderopen"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/servicerestart"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/clilink"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/login"
)

// Folder is the service's data folder (its log and settings).
type Folder interface {
	// CanOpen: this computer can show a folder in its file manager.
	CanOpen() bool
	// Open shows the data folder in the file manager.
	Open() error
	// Log is where the service's log is.
	Log() string
}

// Deps is what the service works with.
type Deps struct {
	Login  login.Login
	CLI    clilink.Link
	Folder Folder
	// Demo: a demo deck, which is never restarted from here.
	Demo func() bool
}

// Service runs the service-control commands.
type Service struct{ d Deps }

// NewService is the control service over d.
func NewService(d Deps) *Service { return &Service{d: d} }

// Register puts the control commands on b.
func Register(b *bus.Bus, s *Service) {
	bus.Register(b, s.Restart)
	bus.Register(b, s.SetCLI)
	bus.Register(b, s.OpenData)
}

// Restarted is what a restart answers.
const Restarted = "The service restarts now. Agents keep running; boards reconnect in a few seconds."

// Restart restarts the service through what starts it at login, a moment
// after the answer went out. Only a service registered for this agentctl
// can restart itself.
func (s *Service) Restart(context.Context, servicerestart.ServiceRestartCommand) (string, error) {
	if s.d.Demo() {
		return "", apperrors.Refuse(409, "demo mode: the service isn't restarted")
	}
	if !s.d.Login.Available() {
		return "", apperrors.Refuse(501, "this platform has no service manager: stop agentctl serve and start it again")
	}
	if reg := s.d.Login.Registration(); !reg.Registered || reg.Note != "" {
		return "", apperrors.Refuse(409, "the service isn't set to start at login, so it can't restart itself: turn on Start when I log in, or stop agentctl serve and start it again")
	}
	log.Printf("restart asked from Settings")
	s.d.Login.Later(true)
	return Restarted, nil
}

// SetCLI adds or removes the agentctl command's link, as the body says
// ({"installed": true|false}), and answers how it is after.
func (s *Service) SetCLI(_ context.Context, c clilinkset.CLILinkSetCommand) (clilink.State, error) {
	var b struct {
		Installed *bool `json:"installed"`
	}
	if err := readJSON(c.Body, 1024, &b); err != nil || b.Installed == nil {
		return clilink.State{}, apperrors.Refuse(400, `body must be {"installed": true|false}`)
	}
	err := s.d.CLI.Set(*b.Installed)
	var way *clilink.InTheWay
	switch {
	case errors.Is(err, clilink.ErrNotHere):
		return clilink.State{}, apperrors.Refuse(501, err.Error())
	case errors.As(err, &way):
		return clilink.State{}, apperrors.Refuse(409, err.Error())
	case err != nil:
		return clilink.State{}, apperrors.Refuse(500, err.Error())
	}
	return s.d.CLI.State(), nil
}

// OpenData shows the data folder in the file manager on this computer.
func (s *Service) OpenData(context.Context, datafolderopen.DataFolderOpenCommand) (struct{}, error) {
	if !s.d.Folder.CanOpen() {
		return struct{}{}, apperrors.Refuse(501, "can't open folders here: the log is "+s.d.Folder.Log())
	}
	if err := s.d.Folder.Open(); err != nil {
		return struct{}{}, apperrors.Refuse(500, err.Error())
	}
	return struct{}{}, nil
}

// readJSON decodes an optional JSON body of at most max bytes (empty is
// fine), in the words the management API has always used.
func readJSON(body io.Reader, max int64, v any) error {
	if body == nil {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(body, max))
	if err != nil {
		return err
	}
	if len(b) == 0 {
		return nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return errors.New("the body is not valid JSON")
	}
	return nil
}
