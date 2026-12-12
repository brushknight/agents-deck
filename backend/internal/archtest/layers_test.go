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

// folders are the target layout. A package under one of these folders gets
// its layer from the folder, and the rules hold for it strictly: no allowlist
// entry may name it as the importer.
var folders = []struct {
	prefix string
	layer  layer
}{
	{"internal/domain", domain},
	{"internal/application", application},
	{"internal/infrastructure", infrastructure},
	{"internal/app", app},
}

// standing gives today's packages the layer they belong to where they stand,
// before they move into the folders above. Their wrong-way imports are on
// allowlist.txt. A row goes when its package moves into a folder (I08, I09);
// a new package outside the folders needs a row here.
var standing = map[string]layer{
	"cmd/agentctl": app, // the CLI and serve, the composition root until I07

	// domain: rules, no outside world
	"internal/agentmap": domain,
	"internal/cpuguard": domain,
	"internal/hats":     domain,
	"internal/header":   domain,
	"internal/limits":   domain,
	"internal/links":    domain,
	"internal/model":    domain, // its JSON shapes become application results
	"internal/pets":     domain,
	"internal/pricing":  domain,
	"internal/redact":   domain,
	"internal/traffic":  domain,

	// application: use cases and state
	"internal/daemon":  application,
	"internal/devices": application,
	"internal/queue":   application,
	"internal/store":   application,

	// infrastructure: adapters
	"internal/accounts":          infrastructure,
	"internal/admin":             infrastructure,
	"internal/ble":               infrastructure,
	"internal/claude":            infrastructure,
	"internal/cmux":              infrastructure,
	"internal/codex":             infrastructure,
	"internal/demo":              infrastructure,
	"internal/firmware":          infrastructure,
	"internal/flash":             infrastructure,
	"internal/herdr":             infrastructure,
	"internal/iterm2":            infrastructure,
	"internal/link":              infrastructure,
	"internal/link/linkpb":       infrastructure,
	"internal/node":              infrastructure,
	"internal/orca":              infrastructure,
	"internal/paths":             infrastructure,
	"internal/pki":               infrastructure,
	"internal/proc":              infrastructure,
	"internal/serial":            infrastructure,
	"internal/server":            infrastructure,
	"internal/service":           infrastructure,
	"internal/sim":               infrastructure,
	"internal/telegram":          infrastructure,
	"internal/term":              infrastructure,
	"internal/tmux":              infrastructure,
	"internal/tmux/tmuxtest":     infrastructure,
	"internal/update":            infrastructure,
	"internal/update/updatetest": infrastructure,
	"internal/web":               infrastructure,
}

// transports are the driving adapters. No other infrastructure package may
// import one: they all reach the core through the application.
var transports = []string{
	"internal/infrastructure/httpserver",
	"internal/infrastructure/mcp",
	"internal/infrastructure/decklink",
	"internal/infrastructure/telegram",
	// where they stand today
	"internal/server",
	"internal/admin",
	"internal/link",
	"internal/telegram",
}

// linkpb is the generated Deck Link code. Only the Deck Link adapter imports it.
var linkpb = []string{"internal/link/linkpb", "internal/infrastructure/decklink/linkpb"}
var linkpbUsers = []string{"internal/link", "internal/infrastructure/decklink"}

// banned are standard library packages that domain and application never import.
var banned = []string{"net/http", "os/exec", "database/sql"}

// domainBanned are standard library packages, with the ones below them, that
// domain never imports: files, the network and the system sit behind ports.
var domainBanned = []string{"os", "net", "syscall"}

// renamers may call os.Rename: the one atomic writer. Anywhere else a rename
// is on the allowlist until its files go through filestore.
var renamers = []string{"internal/infrastructure/filestore"}

// skipped have no layer: this test itself.
var skipped = []string{"internal/archtest"}
