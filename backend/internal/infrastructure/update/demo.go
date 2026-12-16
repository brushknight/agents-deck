package update

import (
	"context"
	"errors"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/installer"
	updaterule "github.com/brushknight/agents-deck/backend/internal/domain/update"
)

// Demo is the installer of serve --demo: 0.2.1 is downloaded and ready, and
// installing it says it's a demo. It never touches the network.
type Demo struct{ Current string }

var _ installer.Installer = (*Demo)(nil)

func (u *Demo) State() installer.State {
	return installer.State{State: updaterule.StateReady, Current: u.Current, Version: "0.2.1", Install: "app",
		Notes: "Boards on Wi-Fi reconnect faster after sleep\nFix: the status line showed a removed board\nNew board: Waveshare 3.49″ strip"}
}
func (u *Demo) Check(context.Context) (installer.State, error)    { return u.State(), nil }
func (u *Demo) Download(context.Context) (installer.State, error) { return u.State(), nil }
func (u *Demo) Apply(context.Context) error {
	return errors.New("demo mode: nothing is installed")
}
