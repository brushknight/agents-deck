package paths

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/testguard"
)

// TestDeckFile marks a data folder a test made for a deck of its own (the
// end-to-end tests). It holds the value of AGENTSTERM_TEST_GUARD the test
// set.
const TestDeckFile = ".e2e-test-deck"

// TestDeckKeys is the folder where a test deck keeps its keys (the CA's
// key, the Wi-Fi password, bot tokens) in 0600 files instead of the
// login Keychain, or "" for every other deck. All of these must hold: the
// process runs under the test guard with AGENTSTERM_TEST_GUARD set, the
// data folder is separate (not the default one under any name), and the
// folder has TestDeckFile with that same value. A real deck matches none
// of them.
func TestDeckKeys() string {
	v := os.Getenv(testguard.Env)
	if v == "" || !testguard.On() || !Separate() {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(Data(), TestDeckFile))
	if err != nil || strings.TrimSpace(string(b)) != v {
		return ""
	}
	return filepath.Join(Data(), "keys")
}
