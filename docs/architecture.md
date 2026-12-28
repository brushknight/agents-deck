# Backend architecture

This page says how the Go backend (`backend/`, the `agentctl` daemon and CLI) is laid out: four layers,
what may import what, how packages are named, how a request from the dashboard, a board, an agent or
Telegram reaches the code that does the work, and how to add to it.

The API, Deck Link, the files on disk and the security model are in [protocol.md](protocol.md). This
page doesn't change any of them.

## Diagrams

In [architecture/](architecture/), as Mermaid that GitHub draws:

| diagram | shows |
|---|---|
| [c4-context.md](architecture/c4-context.md) | the deck and what it talks to: you, the agents, the browser, the menu bar, the desk panel, the boards, Telegram, other machines |
| [c4-containers.md](architecture/c4-containers.md) | what runs where (`agentctl` and its three listeners, the web dashboard, the Flutter UI, the menu bar app, the firmware, the data folder) and the protocol on each arrow |
| [c4-components.md](architecture/c4-components.md) | inside `agentctl`: transports, the bus, services, read models, ports, the domain, the adapters and the composition root; and the layers of the two UI stacks |
| [layers.md](architecture/layers.md) | the layers and the imports between package groups, generated from the code (`cd backend && go run ./cmd/archdiagram`); a test fails when it is out of date |
| [sequences.md](architecture/sequences.md) | the main flows step by step: a prompt from each surface, queue delivery, crash restore, pairing and certificates, a machine join, the Telegram batch, flashing a board, the clean stop |
| [status-machine.md](architecture/status-machine.md) | the agent's statuses and the events that move them; a test fails when the code and the diagram differ |
| [trust-boundaries.md](architecture/trust-boundaries.md) | the listeners, what crosses each one, who is trusted for what, and where secrets live |

## The four layers

```
backend/
  cmd/agentctl/       the CLI and `serve`; serve reads the flags and config.json, builds the app and runs it
  internal/
    domain/           the rules, in plain Go
    application/      commands, queries, services, ports, read models, the bus
    infrastructure/   adapters: HTTP, Deck Link, MCP, Telegram, files, tmux, the harness apps, the Keychain
    app/              the composition root: builds every adapter and service and wires them
    archtest/         the test that keeps the layers apart
    golden/           black-box tests that pin what callers see (no code of its own)
```

| layer | holds | example |
|---|---|---|
| domain | what may happen: when an agent takes a prompt, what a valid answer is, who may change a link or a rank, when the queue delivers. No files, no network, no clock of its own | `domain/agent`: `CanTakePrompt`, the status machine |
| application | what the deck does, step by step: one service per area, the commands and queries it takes, the ports it needs from the outside | `services/agent`: `Prompt`, `Answer`, `Restart` |
| infrastructure | how it talks to the world: each adapter implements a port or drives the application | `infrastructure/tmux`, `infrastructure/httpserver` |
| app | which adapter goes behind which port, for the real deck and for the demo | `app.New(cfg)`, then `Run` |

What is in each folder:

| folder | packages |
|---|---|
| `domain` | `access` (scope, surface, caller), `agent`, `prompt`, `queue`, `link`, `links`, `agentmap`, `project`, `machine`, `viewpass` (the view password, its proof and its lock), `device`, `chat`, `hats`, `pets`, `limits`, `cpuguard`, `firmware`, `update`, `diagnostics`, `redact`, `pricing`, `traffic`, `header`, `model` (the wire shapes) |
| `application` | `bus`, `apperrors`, `agentlock`; `ports/in` (commands and queries), `ports/out` (one package per role), `ports/repository`, `ports/controller`; `services/<area>`; `readmodel/deck` and `readmodel/agentmap`; `devices`, `store` and `queue` (the device registry, the agents, the queued prompts) |
| `infrastructure` | the transports: `httpserver` (with `handlers`, `httpapi`, `local`, `admin`, `web`, `node`, `server`), `mcp`, `decklink`, `telegram`; the harnesses and sessions: `tmux`, `claude`, `codex`, `orca`, `herdr`, `cmux`, `iterm2`, `daemon`; files and the machine: `filestore`, `configfile`, `paths`, `pki`, `mdns` (LAN discovery), `proc`, `serial`, `flash`, `ble`, `service`, `autostart`, `clilink`, `update`, `firmware`, `logfile`; the books on disk: `hats`, `pets`, `limits`, `cpuguard`, `accounts`, `boarddesk`, `viewstore` (the view password's verifier); the demo: `memory`, `scripted`, `demo`, `sim` |
| `app` | one module per area (`agents.go`, `hats.go`, `web.go`, `queue.go`, `link.go`, `admin.go`, `telegram.go`, `maps.go`, `cpu.go`, `devices.go`, `node.go`), their helpers (`bluetooth.go`, `telegram_bridges.go`, `watchdog.go`), `run.go`, and `listeners` |

### The import rule

Dependencies point inward: infrastructure imports application, application imports domain.

1. **domain** imports the standard library and other domain packages only, and not `os`, `net` or
   `syscall` (or the packages below them): files, the network and the system sit behind ports.
2. **application** imports domain, application and the standard library, but never `net/http`, `os/exec`
   or `database/sql`. Whatever it needs from outside, it declares as a port.
3. **infrastructure** imports domain, application and other infrastructure, but not a transport
   (`httpserver`, `mcp`, `decklink`, `telegram`): transports reach the core through the application,
   never through each other.
4. Only **app** and `cmd/agentctl` import infrastructure from outside it: only `cmd/agentctl` imports
   app, and only app and `cmd/agentctl` import a transport.
5. Only the Deck Link adapter imports `linkpb`, the generated protobuf code. Only tests import the test
   helpers `infrastructure/testkit` and `infrastructure/tmuxtest`.
6. **domain** and `application/services` don't read the clock (`time.Now`, `time.Since`, `time.Until`, or
   a dot import of `time`). They take a clock, `now func() time.Time`, so tests can step it.
7. A state file is replaced only through `infrastructure/filestore`: `filestore.Write` puts the bytes in a
   temporary file of its own, owner-only, flushes it and the folder to disk, and renames it over the old
   one, so a crash leaves the old file or the new one. `filestore.ReadJSON` sets a file it can't parse
   aside as `<name>.bad-<time>` and says so, so the next save can't wipe it. `filestore.WriteMode` is
   the same for a file others may read (a public certificate, a launchd plist), and `filestore.Rename`
   is for plain moves (a finished download, a copy made beside its target, a folder). No other
   package calls `os.Rename`.
8. One action at a time reaches an agent: a prompt, an answer, an interrupt or a restart takes the
   agent's lock (`application/agentlock`) for the check that it can and for the keys that do it,
   whichever surface sent it. The tick and the hooks read transcripts, the turn, subagents, screens
   and `history.json` before or after the store's lock, and hold it only to fold in what was read.
   Some reads still happen under it, each for one agent and from local files:
   - the Stop hook: its transcript's tail, and its subagents (the transcript again, and a stat of each
     subagent file);
   - a catch-up of more than 8 MiB, in the tick or a watcher;
   - `WatchCodex`: its rollout's tail and a stat;
   - the tick's fallback, only for an agent that changed between the read ahead and the lock: its
     turn, its subagents and its screen are read then, under the lock.

   Copies of an entry (`store.Copy`: `Get`, `Entries`, the snapshot) own their question, options,
   activity, error, subagents and question form, and have no usage map.

Modules other than the standard library (only `google.golang.org/protobuf` and `modernc.org/sqlite`) are for
infrastructure: SQLite is reached through `database/sql`, which domain and application never import.

### How the test enforces it

`go test ./internal/archtest` parses every non-test Go file of the backend and checks each import.

- Every package gets its layer from its folder: `internal/{domain,application,infrastructure,app}`, and
  `cmd` counts as `app`. A package in none of them fails the test until it moves into one.
- The transports are `infrastructure/httpserver` (and everything under it), `infrastructure/mcp`,
  `infrastructure/decklink` and `infrastructure/telegram`. A transport's own packages may import each
  other; no other infrastructure package imports one, and no transport imports another.
- There are no exceptions and no allowlist. A wrong import fails the test: change the code.

Test files are not checked: a test may import what it needs to set the code up.

## Names

- **Packages are one lowercase word**, Go style, with no underscores: `agentprompt`, `apperrors`,
  `httpserver`, `deckstate`. File names keep an underscore where Go uses one: `agent_service.go`,
  `fakes_test.go`.
- **A command** is a struct in its own package under `application/ports/in/commands/<entity><verb>/`:
  `agentprompt.AgentPromptCommand`. It changes something.
- **A query** is the same under `application/ports/in/queries/`: `deckstate.DeckStateQuery`. It only reads,
  and it never writes, not even a cache file.
- **A service** per area in `application/services/<area>/`, built with `NewService(...)`, with short
  verbs for methods: `agentsvc.Prompt`, `queuesvc.Cancel`. Services return domain values; the transport
  turns them into its own answer.
- **Ports** are interfaces the application needs from outside:
  - repositories in `application/ports/repository/` (`AgentRepository`, `ConfigRepository`,
    `HatRepository`, `ProjectRepository`);
  - everything else in `application/ports/out/<role>/` (`terminal.Terminal`, `audit.Audit`,
    `notifier.Notifier`, `boardlink`, `installer`, ...);
  - what the transports drive an agent through on the live deck and the demo (`Controller`,
    `Prompter`, `Starter`, ...) in `application/ports/controller`.
  - Each adapter proves it fits with `var _ repository.AgentRepository = (*Agents)(nil)`.
  - A port's types are the port's: callers name them there (`boardlink.FirmwareJob`,
    `serialports.Info`), not through the adapter.
- **Read models** in `application/readmodel/` build what screens read: the deck snapshot (`readmodel/deck`,
  from the store's agents and one typed source per part: hats, accounts, projects, queue counts, pets,
  background mode, limits, notices, other machines, the stuck rule) and the agent map.
- **Errors** a transport can see are sentinels in `application/apperrors`. The rule errors are declared in
  the domain, beside the rule that returns them, and `apperrors` re-exports them, so a transport imports
  one package (`apperrors.ErrAgentBusy` is `agent.ErrBusy`). The words a route answers a body it can't
  take with are in `apperrors` too (`words.go`), so every transport says the same.
- **Import aliases** name the layer: `queuesvc`, `projectsvc`, `chatsvc` for a service, or the rule package
  (`updaterule`, `chatrule`, `petsrule`) where the adapter has the same name.
- **Tests** sit beside the code. Fakes are hand-written, in `fakes_test.go`, named `fake<Role>`. No mock
  library.

## Commands, queries and the bus

A command carries what it needs and who sent it. It has no JSON tags: each transport decodes its own wire
form (a JSON body, a protobuf frame, MCP arguments) and builds the command.

```go
type AgentPromptCommand struct {
    AgentID string
    Text    prompt.Text
    Mode    prompt.SendMode
    Caller  access.Caller // set by the transport
}

func (AgentPromptCommand) Name() string            { return "POST /v1/agents/{id}/prompt" } // the audit action
func (AgentPromptCommand) Need() access.Scope      { return access.Act }
func (AgentPromptCommand) Surface() access.Surface { return access.Network }
func (c AgentPromptCommand) By() access.Caller     { return c.Caller }
func (c AgentPromptCommand) Agent() string         { return c.AgentID } // one action per agent at a time
```

Every transport sends its commands and queries through one small dispatcher, `application/bus`, in plain
standard library Go:

```go
bus.Register(b, agentSvc.Prompt)                       // once, at wiring
outcome, err := bus.Send(ctx, b, cmd)                  // a command
state, err := bus.Ask(ctx, b, deckstate.DeckStateQuery{...}) // a query
```

- A handler is a service method. There is no handler type per command and no reflection beyond one map.
- `Send` does the same for every transport, in this order: recover from a panic; check the caller's scope
  against `Need()` and the listener against `Surface()`; take the agent's lock when the command names an
  agent, so one action runs per agent at a time; call the handler; write the audit line; record traffic.
- `Ask` checks the scope and calls the handler. No audit and no lock; a refused query gets one audit line.
- A refusal is `apperrors.ErrForbidden` or `apperrors.ErrLocalOnly` (403 on HTTP), in the same words as a
  refusal at a listener: `refused: <scope>, needs <scope>`.
- The bus is also a list (`Messages`): tests walk it to check that every command has its HTTP route, its
  Deck Link frame (or a written exemption) and its row in [protocol.md](protocol.md).

### Scopes

**The scope comes from the command.** A command that doesn't say what it needs doesn't compile. Each
listener builds the caller it checked, with its scope and surface (`Caller.Holding`): the unix socket and
the dashboard hold `admin` on `Local`; a device, an MCP token, Telegram and another machine hold their
own scope on `Network`. The bus never reads a scope from a name, and a request no listener checked has
no scope, so the bus refuses it.

The network listener checks a request's scope before it reads the body, and Deck Link and MCP check a
call before they read what it sent. All three ask `server.Need(method, path)`, which is the `Need()` of
the command or query on the bus whose route serves that path. A path no route serves needs `view` to
read and `admin` to change, so an id with a `/` in it, or a new path with no command, asks for `admin`.
`routeNeeds` in `httpserver/server/commands_test.go` is the table of every route's scope, and
`internal/golden` (`scopes-http.txt`) pins what each scope gets on the network listener.

A management command (the admin page, `/admin/v1`) needs `admin` and is marked `Local`, so the bus refuses
it from the network listener even when it arrives through MCP or a board.

### Locks

The bus shares the daemon's agent locks (`controller.Locker`), so a command, a prompt, a queued prompt
and a restart on one agent take turns. A prompt is the one command the bus leaves the lock to: the queue
service first waits, with no lock held, for a Claude agent that has just started to draw its input box
(`controller.Settler`), then takes the lock as the bus would and types with `PromptHeld`; the queue worker
skips such an agent until a later pass, and types into an emptied input box with `PromptCleanHeld`. On the
listeners the wait ends with the request. A command from a Deck Link board, another machine, MCP or
Telegram has no request to end it, so it waits at most 10 s (`bus.WithLockWait`), then gets
`apperrors.ErrAgentHeld` (409, audited) and never runs. Commands that type nothing (`focus`, move,
attention, a hat, a pet hatch, taking a queued prompt back, a rank, a project) are marked `Unlocked`. A
restart is `Unlocked` too: it answers at once and takes the lock itself when it stops the agent. A
queue-mode prompt (`bus.LockedIf`) takes the lock only to type in at once.

### The services

| service | what it does |
|---|---|
| `services/agent` | answer, interrupt, focus, dismiss, resume, prompt; the deck's own commands (move, attention, order, hats, pet hatch, the magic trick, adding a session started by hand, restore, hand over); start and restart over MCP and the admin page; the unix socket's hook events and CLI starts; the rules of an agent's life on the deck's tmux server (`Lifecycle`) |
| `services/queue` | a prompt in every mode, taking a queued prompt back, the list; the delivery worker, which types each queued prompt in under the agent's lock |
| `services/link` | links, ranks and projects of agents, the list of links, the tree below an agent (`get_hierarchy`) |
| `services/agentmap`, `readmodel/agentmap` | the agent map and its positions; reading the map writes nothing |
| `services/project` | the projects list, one project's day, add, save, remove, start |
| `services/device` | pairing, approving, revoking and removing devices, scopes, MCP tokens and pairing codes, boards over Bluetooth |
| `services/machine` | other machines: the list, a call sent to another machine's agent (`Forward`), a call another machine sent (`Admit`) |
| `services/chat` | Telegram: a chat's messages to its agent, the bridges in Settings |
| `services/settings`, `services/control` | the settings and Claude accounts; restarting the service, the agentctl command for terminals, the data folder |
| `services/update`, `services/firmware`, `services/boards` | the update page and the daily check; firmware jobs; the USB ports and boards pages |
| `services/diagnostics`, `services/cpu` | the report, the log tail, `agentctl doctor`'s checks, the status line; the CPU page |

A service says a refusal in its own words with `apperrors.With(kind, text)`; the kinds are `ErrInvalid`
(400), `ErrConflict` (409), `ErrUnavailable` (501) and `ErrMissing` (404). A command that names more than
one agent writes its own audit action (`bus.Acted`); one whose audit line has always said what happened
(`start agent`) words it in its result (`bus.Reported`). A token's secret and a pairing code are in the
answer that makes them and nowhere else: not in a refusal, an audit line or the log. A bot token never
reaches an answer, a refusal, an audit line or the log.

After a write, a service tells the one in-process notifier (topics `deck`, `map`, `traffic`, `machines`,
`admin`). `/v1/events`, Deck Link sessions, the pets, the queue worker and Telegram listen to it. A message
means "read again"; it never blocks the writer.

## Transports

HTTP (`/v1` on its three listeners, and `/admin/v1`), Deck Link, MCP, Telegram and the unix socket each do
four things and no more:

1. parse their own wire form;
2. build the command or query, with the caller they have checked (a device certificate, a cookie, an MCP
   token, a chat);
3. send it through the bus;
4. turn the answer or the error into their own form, from **one small table each**: an HTTP status
   (`httpapi.StatusOf`, `httpserver/httpapi/errors.go`), an MCP error (`mcp/errors.go`), a Deck Link
   result (`decklink/board_answers.go`). A test holds MCP's and Deck Link's tables to the HTTP one for
   every `apperrors` error, and fails when `apperrors` gains one.

| transport | where | notes |
|---|---|---|
| HTTP `/v1` | `httpserver/handlers/<entity>`, `httpserver.Routes` | the three listeners are in `httpserver`: the unix socket (`Socket`, file `0600`), the dashboard (`Dashboard`, `127.0.0.1` only, one-time login codes, a session per login (a cookie and a page key), same-origin writes) and the network listener (`Device`, `TLSConfig`: TLS 1.3, a device certificate checked in the handshake, `POST /v1/pair` only without one) |
| `/local` | `httpserver/local` | the unix socket's own routes: devices, machines, boards, config edits, starts, the login code |
| `/admin/v1` | `httpserver/admin` | the management API; every call is a command or query marked `Local` |
| another machine | `httpserver/node`, `httpserver.AgentCalls` | `/node/v1`; a call runs at most once and holds the asker's scope |
| MCP | `mcp` | reaches the deck through `mcp.Core` and `mcp.Deps`; a tool that stands for a route keeps its audit line, body limits and scope |
| Deck Link | `decklink` | a board's frames become commands with the board as the caller; `decklink.Core` is its port; `link.Commands` is checked against `link.proto` and protocol.md |
| Telegram | `telegram` | the Bot API behind `ports/out/botapi`; who may talk is `domain/chat` |

No transport calls another one, and none replays an HTTP request inside the process: a test
(`TestTheAPIIsNeverReplayed`) fails if the deck's own code imports `net/http/httptest`, keeps a writer of
its own to catch an answer in, or names what holds the API's routes outside the places that build and
serve them.

`httpserver/server` is what the transports share: the bus's wiring, its audit and traffic, `Need`, and
calls between machines. MCP and Deck Link reach it through their own ports, never by import.

## Ports and adapters

Files, tmux, the harness apps (Orca, herdr, cmux, iTerm2), the Claude and Codex sessions, the Keychain,
the serial ports, the flasher, Bluetooth, releases and the Telegram Bot API sit behind ports. The demo deck
(`serve --demo`) is the real deck with other adapters: in-memory ones (`infrastructure/memory`), a
scripted session source (`infrastructure/scripted`) and the demo's boards and releases. It is not a second
copy of the rules.

## The composition root

`agentctl serve` reads its flags and `config.json` into an `app.Config`. `app.New` builds the deck one
module per area, each with its `XxxDeps`, `XxxModule` and `NewXxxModule`. `Run` starts their goroutines
(`run.go`, the one place that may) and the listeners last, and on a stop ends them, runs the modules'
stops and saves the state last. `internal/app/listeners` builds the three listeners' handlers from the
server's parts, in a package of its own so the server's tests can build the same ones.

## Adding code

- **A command or query.** Make a package under `application/ports/in/commands/` or `.../queries/` with
  the struct and its `Name`, `Need`, `Surface` (and `By`, `Agent` when it names one). Add the method to
  the service and register it where the service is wired (`httpserver/server/commands.go` for the API's
  bus, the module in `internal/app` for the rest). Then give it its route, its Deck Link frame or a
  written exemption, its row in [protocol.md](protocol.md) and its row in `routeNeeds`; the tests that
  walk the bus say what is missing. A new endpoint needs its `link.proto` counterpart in the same PR.
- **A rule.** Put it in `domain/<area>`, with the time and the settings passed in, and its error beside
  it, re-exported from `apperrors` when a transport can see it.
- **A port and an adapter.** Declare the interface in `application/ports/out/<role>` (or
  `ports/repository`), write the adapter in `infrastructure/<name>` with a `var _` line, and wire it in
  `internal/app`. Give the demo an adapter too.
- **A transport.** Put it in `infrastructure/<name>`, add it to `transports` in
  `internal/archtest/layers.go`, build commands with the caller it checked, send them on the bus,
  and keep one table from an `apperrors` error to its own answer, with a test that holds it to
  `httpapi.StatusOf`. Never weaken the security model in [protocol.md](protocol.md).
- **A harness.** Follow [harnesses.md](harnesses.md): a client package under `infrastructure/<name>`, a
  watcher in `infrastructure/daemon`, and its cases in `infrastructure/daemon/harness.go`.
- **Any package** goes into one of the four folders and follows this page. If `internal/archtest` fails
  on an import, change the code.
