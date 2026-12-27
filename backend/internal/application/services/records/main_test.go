package records_test

import (
	"os"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
)

// The records' tests write every key the records use: one on neither of
// replica's lists of who may write what fails them (feed.StrictKeys).
func TestMain(m *testing.M) {
	feed.StrictKeys.Store(true)
	os.Exit(m.Run())
}
