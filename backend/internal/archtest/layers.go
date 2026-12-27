package archtest

// The layers, from the inside out. See docs/architecture.md.
type layer int

const (
	domain layer = iota + 1
	application
	infrastructure
	app
)

func (l layer) String() string {
	switch l {
	case domain:
		return "domain"
	case application:
		return "application"
	case infrastructure:
		return "infrastructure"
	case app:
		return "app"
	}
	return "no layer"
}

// folders are the layout. A package gets its layer from the folder it is
// in, and the rules hold for it. A package in none of them has no layer,
// and the test fails.
var folders = []struct {
	prefix string
	layer  layer
}{
	{"internal/domain", domain},
	{"internal/application", application},
	{"internal/infrastructure", infrastructure},
	{"internal/app", app},
	{"cmd", app}, // the CLI, and serve, which hands the flags to internal/app
}

// transports are the driving adapters. No other infrastructure package may
// import one: they all reach the core through the application.
var transports = []string{
	"internal/infrastructure/httpserver",
	"internal/infrastructure/mcp",
	"internal/infrastructure/decklink",
	"internal/infrastructure/telegram",
}

// linkpb is the generated Deck Link code. Only the Deck Link adapter imports it.
var linkpb = []string{"internal/infrastructure/decklink/linkpb"}
var linkpbUsers = []string{"internal/infrastructure/decklink"}

// testOnly are helpers for tests: no non-test file imports them.
var testOnly = []string{"internal/infrastructure/testkit", "internal/infrastructure/tmuxtest"}

// banned are standard library packages that domain and application never import.
var banned = []string{"net/http", "os/exec", "database/sql"}

// domainBanned are standard library packages, with the ones below them, that
// domain never imports: files, the network and the system sit behind ports.
var domainBanned = []string{"os", "net", "syscall"}

// renamers may call os.Rename: the one atomic writer. Anywhere else state
// files go through filestore.
var renamers = []string{"internal/infrastructure/filestore"}

// skipped have no layer: this package, the test and what it shares with cmd/archdiagram.
var skipped = []string{"internal/archtest"}
