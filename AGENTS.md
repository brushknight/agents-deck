# Notes for coding agents

agents deck shows coding agents (Claude Code, Codex) running on a Mac on a 4×4 deck: in the browser, in
the menu bar, on a desk panel, and on small boards over USB serial.

## Layout

| path | what |
|---|---|
| `backend/` | `agentctl`, the Go daemon and CLI. Go standard library plus `google.golang.org/protobuf` and `modernc.org/sqlite` (pure Go SQLite, for the shared feed; no cgo, so every target still builds with `CGO_ENABLED=0`). Ask before adding another module. |
| `backend/internal/{domain,application,infrastructure,app}` | the backend's four layers; every package is in one, and new code follows [docs/architecture.md](docs/architecture.md) |
| `backend/internal/archtest` | the test that keeps the layers apart; a package's layer is its folder, and the rules have no exceptions. It also draws `docs/architecture/layers.md` (`cd backend && go run ./cmd/archdiagram`) and fails when that page is out of date |
| `backend/internal/app` | the composition root: `agentctl serve` hands it the flags and `config.json`; one module per area, and the listeners' handlers (`listeners`) |
| `backend/internal/infrastructure/httpserver` | the HTTP adapter: the three listeners, `/v1` (`handlers`), `/admin/v1` (`admin`), the dashboard (`web`), machine-to-machine calls (`node`), and `server`, the core they reach: the bus's wiring and audit, the scope each route needs (`Need`, from its command on the bus, `devices.go`) and the calls between machines |
| `backend/internal/infrastructure/mcp` | the MCP server: the tools, over the HTTP server's core |
| `backend/internal/infrastructure/decklink` | Deck Link, the serial protocol for boards, and its commands; `linkpb` is the generated code |
| `proto/agentsdeck/link/v1` | `link.proto` and `link.options`: the Deck Link contract |
| `clients/flutter/agents_ui` | the deck UI as a Flutter package (desk panel, menu bar app) |
| `clients/tokens` | `tokens.json`, the design tokens for both stacks; `cd backend && go run ./cmd/gentokens` writes them out |
| `clients/flutter/agents_ui/test/architecture_test.dart` | the test that keeps the UI layers apart and each UI concept in one place (the menu bar app has the same) |
| `clients/web` | the web dashboard's screenshot tests (Playwright, dev only) against the demo deck; the dashboard itself is `backend/internal/infrastructure/httpserver/web/static` |
| `clients/macos` | the menu bar app: `macos/` (Swift shell), and `linux/` (the Linux tray app, a GTK shell) |
| `firmware/deck-link` | the C firmware kit for Deck Link boards, with examples |
| `firmware/devices` | firmware for specific devices |
| `docs/architecture/` | new here? start with these diagrams: the system and what it talks to, what runs where, the parts of `agentctl`, the layers as the code has them, the main flows step by step, the agent status machine and the trust boundaries |
| `docs/` | `architecture.md` (the backend's layers and names), `frontend.md` (the UI layers, names and proof rules), `ui-concepts.md` (one component per UI concept), `protocol.md` (the API and security), `link/` (Deck Link), `features.md`, `harnesses.md` (adding a harness) |

## Before you open a PR

- `cd backend && go vet ./... && go test ./...`
  (this runs `internal/archtest`: fix a wrong-way import; there is no list of exceptions)
- `flutter analyze && flutter test` in `clients/flutter/agents_ui` and in `clients/macos` if you touched Flutter
  (this runs `test/architecture_test.dart`: fix the code, never add to `test/architecture_allowlist.txt`)
- If you touched the web dashboard, the `web` job in CI compares its screenshots with the baselines; they
  are made on Linux, so make new ones there (see "Web screenshots" in [docs/frontend.md](docs/frontend.md))
- `clients/macos/linux/test/smoke.sh` (on Linux, after `flutter build linux`) if you touched `clients/macos/linux`
- `make -C firmware/deck-link/test/host test` and the PlatformIO builds if you touched firmware
- Keep `docs/` in step with the code: the API table in `docs/protocol.md` is checked against Deck Link
  by a test, and so are `link.options` and the Go limits.

## Rules

- No secrets, host names, IP addresses, user names or personal paths in code, tests, fixtures or docs.
  Tests use `192.0.2.x` (documentation range) and made-up names.
- The web API and Deck Link stay at parity: a new endpoint or Agent field needs its `link.proto`
  counterpart in the same PR (`go test ./internal/infrastructure/decklink` fails otherwise). An endpoint that is meant to stay web
  only gets a `webOnly` entry with a reason (`backend/internal/infrastructure/decklink/parity_test.go`) and "Web
  only" in its row of `docs/protocol.md`. Changing `link.proto` means
  regenerating both sides: `protoc` for Go (see `backend/internal/infrastructure/decklink/generate.go`) and
  `firmware/deck-link/tools/generate.sh` for nanopb.
- Never weaken the security model in `docs/protocol.md`: nothing on the network without TLS 1.3 and a
  device certificate; the web dashboard stays on `127.0.0.1`.
- Write plainly in docs and UI text: say what something does, from the user's side.
- A new command or query: see "Adding code" in [docs/architecture.md](docs/architecture.md).
- UI code follows [docs/frontend.md](docs/frontend.md): one component per concept, named in
  [docs/ui-concepts.md](docs/ui-concepts.md). A PR either moves code (goldens unchanged) or changes what
  you see; a visible change shows the board, before and after side by side in the PR description.

## Adding a harness

Follow [docs/harnesses.md](docs/harnesses.md): a client package under `backend/internal/infrastructure/<name>`, a
watcher in `backend/internal/infrastructure/daemon`, and a case in `appOf` (`harness.go`).

## Adding a Deck Link device

Follow [docs/link/new-device.md](docs/link/new-device.md). Device PRs add a folder under
`firmware/devices/` and don't touch `proto/`.
