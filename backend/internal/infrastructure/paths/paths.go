// Package paths locates the daemon's private files. Everything lives in one
// 0700 directory; secrets inside it are 0600.
//
// On Windows those modes mean little (Go only maps them to the read-only
// flag). The folder is %LOCALAPPDATA%\agents-deck, under the user's own
// profile, which Windows already keeps private to that user (and to
// administrators): we rely on that and set no ACLs of our own.
package paths

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Data is the folder of the daemon's files: $AGENTSTERM_HOME when set, else
// the platform's default (see defaultData).
func Data() string {
	if d := os.Getenv("AGENTSTERM_HOME"); d != "" {
		return d
	}
	return defaultData()
}

func Ensure() error { return os.MkdirAll(Data(), 0o700) }

// Separate: this is a test deck, with a data folder of its own
// ($AGENTSTERM_HOME, other than the default). A test deck never watches or
// lists other apps' sessions (Orca, cmux, herdr, Codex, Claude started
// elsewhere), so it can never type into a real one.
//
// A folder that is the default one under another name (a symlink to it,
// or the same path in another case on a case-insensitive disk) is not
// separate.
func Separate() bool {
	d := os.Getenv("AGENTSTERM_HOME")
	return d != "" && !SameDir(d, defaultData())
}

// SameDir says whether a and b name the same folder: the same path, the
// same folder on disk (os.SameFile, through symlinks and case), or, while
// neither exists yet, the same path once symlinks above them are resolved
// (in any case on macOS and Windows, whose disks usually ignore it).
func SameDir(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if a == b {
		return true
	}
	fa, ea := os.Stat(a)
	fb, eb := os.Stat(b)
	switch {
	case ea == nil && eb == nil:
		return os.SameFile(fa, fb)
	case ea == nil || eb == nil:
		return false // one is there and the other isn't: two folders
	}
	ra, rb := resolved(a), resolved(b)
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.EqualFold(ra, rb)
	}
	return ra == rb
}

// resolved is p with the symlinks of its nearest existing parent resolved.
func resolved(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	parent := filepath.Dir(p)
	if parent == p {
		return p
	}
	return filepath.Join(resolved(parent), filepath.Base(p))
}

// Socket is the daemon's unix socket. macOS caps socket paths at 104 bytes
// (Linux and Windows at 108), so a deep data dir falls back to a folder
// only this user can use (socketDir: $TMPDIR on macOS, $XDG_RUNTIME_DIR or
// a 0700 folder of its own on Linux, %TEMP% under the profile on Windows).
// With none, it stays in Data() and the daemon refuses to start, with a
// reason, instead of using a shared folder. Windows 10 (1803) and later
// have unix sockets; Go uses them the same way.
func Socket() string {
	p := filepath.Join(Data(), "agentd.sock")
	if len(p) < SocketMax {
		return p
	}
	dir := socketDir()
	if dir == "" {
		return p
	}
	return filepath.Join(dir, socketName())
}

// socketName is the socket's name outside Data(): one per data folder.
func socketName() string {
	sum := sha256.Sum256([]byte(Data()))
	return "agentsterm-" + hex.EncodeToString(sum[:4]) + ".sock"
}

// FindSocket is where a client looks for the service: Socket(), unless no
// socket is there, Data()'s path is too long for one, and the service put
// it in another folder only this user can use. The service may have run
// with another environment ($XDG_RUNTIME_DIR set by a login session, not by
// su, cron or ssh without one), so those folders are looked in too.
func FindSocket() string {
	s := Socket()
	if len(filepath.Join(Data(), "agentd.sock")) < SocketMax || isOwnSocket(s) {
		return s
	}
	for _, d := range socketLookupDirs() {
		if p := filepath.Join(d, socketName()); isOwnSocket(p) {
			return p
		}
	}
	return s
}

// SocketMax: a socket path this long or longer doesn't fit everywhere.
const SocketMax = 100

func Agents() string          { return filepath.Join(Data(), "agents.json") }
func Config() string          { return filepath.Join(Data(), "config.json") }
func Links() string           { return filepath.Join(Data(), "links.json") }           // links between agents (the agent map)
func Positions() string       { return filepath.Join(Data(), "positions.json") }       // where tiles sit on the agent map
func MapViews() string        { return filepath.Join(Data(), "map-views.json") }       // the map's older positions, read once
func MapView() string         { return filepath.Join(Data(), "map-view.json") }        // where this machine's map opens (zoom, centre), beside the shared feed
func Projects() string        { return filepath.Join(Data(), "projects.json") }        // projects, before the shared feed (kept as it was)
func FeedImport() string      { return filepath.Join(Data(), "feed-import.json") }     // when the files above went onto the shared feed
func MachineName() string     { return filepath.Join(Data(), "machine.json") }         // this machine's name, kept from the first start with the shared feed
func PlacementTrust() string  { return filepath.Join(Data(), "placement-trust.json") } // the placement rules this machine trusts (never on the feed)
func WebToken() string        { return filepath.Join(Data(), "web-session") }          // the one shared dashboard secret of older versions: removed at start
func WebSessions() string     { return filepath.Join(Data(), "web-sessions.json") }    // the dashboard's sessions, as hashes
func CACert() string          { return filepath.Join(Data(), "ca.pem") }               // the deck's CA (public)
func ServerCert() string      { return filepath.Join(Data(), "server-cert.pem") }      // network listener, signed by the CA
func ServerKey() string       { return filepath.Join(Data(), "server-key.pem") }
func Devices() string         { return filepath.Join(Data(), "devices.json") }       // paired devices
func MCPTokens() string       { return filepath.Join(Data(), "mcp-tokens.json") }    // MCP tokens (hashes only)
func Machines() string        { return filepath.Join(Data(), "machines.json") }      // other machines of the workspace (multi-node), 0600
func ViewPassword() string    { return filepath.Join(Data(), "view-password.json") } // the verifier of this machine's view password (never the password), 0600
func ViewAttempts() string    { return filepath.Join(Data(), "view-attempts.json") } // wrong view passwords, by viewing machine
func Audit() string           { return filepath.Join(Data(), "audit.log") }          // one line per action, by device
func Pets() string            { return filepath.Join(Data(), "pets.json") }          // agent pets (Settings > General)
func PromptQueue() string     { return filepath.Join(Data(), "prompt-queue.json") }  // prompts waiting for a busy agent
func Slowed() string          { return filepath.Join(Data(), "slowed.json") }        // processes the CPU guard put in background mode
func Limits() string          { return filepath.Join(Data(), "limits.json") }        // usage limits, as last reported
func StatusLineSaved() string { return filepath.Join(Data(), "statusline-saved") }   // status lines the deck's replaced in accounts' settings
func HooksFile() string       { return filepath.Join(Data(), "claude-hooks.json") }
func Log() string             { return filepath.Join(Data(), "agentd.log") }
func PID() string             { return filepath.Join(Data(), "agentd.pid") } // the running service's process id
func Telegram() string        { return filepath.Join(Data(), "telegram") }   // the Telegram bridge's files (its inboxes)
