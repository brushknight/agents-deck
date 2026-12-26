// A domain package that breaks three rules, for the self-test: it imports
// infrastructure, reads the clock as a value, and imports a module package
// under testdata that the layer test does not read.
package agent

import (
	"example.com/fake/internal/domain/agent/testdata/helper"
	"example.com/fake/internal/infrastructure/tmux"
	clock "time"
)

var since = clock.Since

func Sessions() int { return tmux.Sessions() + helper.N }
