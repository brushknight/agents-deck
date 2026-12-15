package link

import (
	carrier "github.com/brushknight/agents-deck/backend/internal/infrastructure/ble"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/ble/bletest"
)

// The names these tests had when the carrier and the fake helper lived in
// this package: the tests run on the real helper code (the carrier) with
// the fake helper as its radio.
type (
	Central   = carrier.Central
	fakeBoard = bletest.Board
)

const (
	NotHere   = carrier.NotHere
	EnvHelper = carrier.EnvHelper
	fakeEnv   = bletest.Env
)

func fakeHelper(dir string) { bletest.Helper(dir) }
func Find() string          { return carrier.Find() }
