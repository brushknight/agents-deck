// A domain package that breaks two rules, for the self-test.
package agent

import (
	"example.com/fake/internal/infrastructure/tmux"
	clock "time"
)

func Started() int64 { return clock.Now().Unix() + int64(tmux.Sessions()) }
