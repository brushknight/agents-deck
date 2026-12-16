# Backend architecture

This page says how the Go backend (`backend/`, the `agentctl` daemon and CLI) is laid out: four layers,
what may import what, how packages are named, and how a request from the dashboard, a board, an agent or
Telegram reaches the code that does the work.

**This is the target, not today's code.** In 0.8.0 the backend moves here PR by PR, in five lanes that run
side by side (the last section). Until a package has moved, it stays where it is. New code follows this
page from now on, and a test, `internal/archtest`, keeps the import rule from the first PR: it already
holds strictly for the new folders, and it lists what today's packages still do wrong.

Nothing a user sees changes: the API, Deck Link, the files on disk and the security model in
[protocol.md](protocol.md) stay as they are.

## The four layers

```
backend/
  cmd/agentctl/       the CLI and `serve`; serve builds the app and runs it
  internal/
    domain/           the rules, in plain Go
    application/      commands, queries, services, ports, read models, the bus
    infrastructure/   adapters: HTTP, Deck Link, MCP, Telegram, files, tmux, the harness apps, the Keychain
    app/              the composition root: builds every adapter and service and wires them
    archtest/         the test that keeps the layers apart
```

| layer | holds | example |
|---|---|---|
| domain | what may happen: when an agent takes a prompt, what a valid answer is, who may change a link or a rank, when the queue delivers. No files, no network, no clock of its own | `domain/agent`: `CanTakePrompt`, the status machine |
| application | what the deck does, step by step: one service per aggregate, the commands and queries it takes, the ports it needs from the outside | `services/agent`: `Prompt`, `Answer`, `Restart` |
| infrastructure | how it talks to the world: each adapter implements a port or drives the application | `infrastructure/tmux`, `infrastructure/httpserver` |
| app | which adapter goes behind which port, for the real deck and for the demo | `app.New(cfg)`, then `Run` |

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
5. Only the Deck Link adapter imports `linkpb`, the generated protobuf code.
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

Modules other than the standard library (today only `google.golang.org/protobuf`) are for infrastructure.

### How the test enforces it

`go test ./internal/archtest` parses every non-test Go file of the backend and checks each import.

- Every package gets its layer from its folder: `internal/{domain,application,infrastructure,app}`, and
  `cmd` counts as `app`. The rule holds for it with no exception. A package in none of them fails the
  test until it moves into one.
- The transports are `infrastructure/httpserver` (with `admin`, `web`, `node` and `server` under it),
  `infrastructure/mcp`, `infrastructure/decklink` and `infrastructure/telegram`. A transport's own
  packages may import each other; no other infrastructure package imports one, and no transport imports
  another.
- `allowlist.txt` listed the wrong-way imports while packages still stood outside the folders. Since the
  folder moves (I09) every package is in one, so no line can be added and the list is empty; F01
  deletes it. A wrong import fails the test: change the code.

Test files are not checked: a test may import what it needs to set the code up.

## Names

- **Packages are one lowercase word**, Go style, with no underscores: `agentprompt`, `apperrors`,
  `httpserver`, `deckstate`. File names keep an underscore where Go uses one: `agent_service.go`,
  `fakes_test.go`.
- **A command** is a struct in its own package under `application/ports/in/commands/<entity><verb>/`:
  `agentprompt.AgentPromptCommand`. It changes something.
- **A query** is the same under `application/ports/in/queries/`: `deckstate.DeckStateQuery`. It only reads,
  and it never writes, not even a cache file.
- **A service** per aggregate in `application/services/<entity>/<entity>_service.go`, built with
  `NewService(...)`, with short verbs for methods: `agentsvc.Prompt`, `queuesvc.Cancel`. Services return
  domain values; the transport turns them into its own answer.
- **Ports** are interfaces the application needs from outside:
  - repositories in `application/ports/repository/` (`AgentRepository`, `QueueRepository`);
  - everything else in `application/ports/out/<role>/` (`terminal.Terminal`, `audit.Audit`,
    `notifier.Notifier`).
  - Each adapter proves it fits with `var _ repository.AgentRepository = (*Agents)(nil)`.
  - For now, `application/ports/controller` holds what the transports drive agents through
    (`Controller`, `Prompter`, `Starter`, ...): the daemon and the demo implement them, and the server
    keeps their old names as aliases. They go when the agent commands and the queue move to the bus
    (C01, C02). The daemon and the demo prove they fit with `var _ controller.Controller = ...`.
- **Results** are the shapes the API sends, in `application/ports/out/results/`: `StateResult`,
  `AgentResult`. Their JSON stays byte for byte what clients get today.
- **Read models** in `application/readmodel/` build what screens read: the deck snapshot and the agent map.
  The deck's is in: `readmodel/deck` builds the state from the store's agents and one typed source per
  part (hats, accounts, projects, queue counts, pets, background mode, limits, notices, other machines,
  the stuck rule), and shows each caller its view of the magic trick. `GET /v1/state` asks it through
  the `deckstate` query; until the state has its own result type, the query answers `model.State`.
- **Errors** a transport can see are sentinels in `application/apperrors`. The rule errors are declared in
  the domain, beside the rule that returns them, and `apperrors` re-exports them, so a transport imports
  one package. Their sentences stay as they are today. The first are in: `domain/agent` declares the
  prompt and answer errors beside `CanTakePrompt`, `CheckAnswer` and `CanRestart`, and `apperrors`
  re-exports them (`apperrors.ErrAgentBusy`); `server.ErrBusy` and friends stay as aliases until the
  handlers move.
- **Import aliases** name the layer: `agentsvc`, `agenthttp`, `agentfile`.
- **Tests** sit beside the code. Fakes are hand-written, in `fakes_test.go`, named `fake<Role>`; test
  names read `TestService_<Behaviour>`. No mock library.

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
bus.Register(b, agentSvc.Prompt)                       // once, in internal/app
outcome, err := bus.Send(ctx, b, cmd)                  // a command
state, err := bus.Ask(ctx, b, deckstate.DeckStateQuery{...}) // a query
```

- A handler is a service method. There is no handler type per command and no reflection beyond one map.
- `Send` does the same for every transport, in this order: recover from a panic; check the caller's scope
  against `Need()` and the listener against `Surface()`; take the agent's lock when the command names an
  agent, so one action runs per agent at a time; call the handler; write the audit line; record traffic.
- `Ask` checks the scope and calls the handler. No audit, no lock.
- **The scope comes from the command, not from the URL.** A command that doesn't say what it needs doesn't
  compile.
- The bus is also a list: tests walk it to check that every command has its HTTP route, its Deck Link
  frame (or a written exemption) and its row in [protocol.md](protocol.md).

What is in now: the bus, with these on it:

- answer, interrupt, focus, dismiss and resume (`application/services/agent`, which still hands each one
  to the daemon or the demo);
- the deck's own commands (`agent_deck.go`): move, attention, order, hats, pet hatch, the magic trick's
  take and view, adding a session started by hand, restore and hand over, and the hat and session lists.
  A service says a refusal in its own words with `apperrors.With(kind, text)`; the kinds are
  `ErrInvalid` (400), `ErrConflict` (409) and `ErrUnavailable` (501). Each handler still checks the
  shape of its body and keeps its own error text for that.
- a prompt in every mode, taking a queued prompt back, and the list of queued prompts
  (`application/services/queue`). The service also runs the queue's delivery worker: it types each
  queued prompt in under the same agent lock the bus takes, and its marks (sent, held, retry, off the
  deck since) stay in the service. The server keeps only the wiring.
- links, ranks and projects (`application/services/link`): link and unlink two agents, an agent's rank
  and project, the list of links, and the tree below an agent (`hierarchyget`, the MCP tool
  `get_hierarchy`, which has no route: it reads what `GET /v1/state` and `GET /v1/links` give the
  caller, so it needs `view`). The service runs the edit rule from `domain/link`, and a change to
  another machine's agent runs it here before it goes there. A link names two agents, so it writes its
  own audit action (`bus.Acted`) and waits for no agent's lock; ranks and projects are `Unlocked`.
  `ErrMissing` (404) is the kind for something named that isn't there.
- the diagnostics (`application/services/diagnostics`): the report behind Copy a report
  (`diagnosticsget`, `GET /admin/v1/diagnostics`), the tail of the log (`logtail`) and `agentctl doctor`'s
  checks (`doctorcheck`). All three need `admin` and are marked `Local`, so the bus refuses them from the
  network, and a refusal gets one audit line. The service reads the deck through `ports/out/deckfacts`,
  the log through `ports/out/logfile` (`infrastructure/logfile`) and the computer through
  `ports/out/hostcheck`; it opens no file itself. What a report may say is the rule in
  `domain/diagnostics`: keys and tokens go first (`redact.String`, over the whole end of the log, so a
  PEM or PGP private key block, in any case, goes whole, even when its first line is cut off), then
  names. The management API asks as the caller its listener checked (`server.Checked`);
  `agentctl doctor` asks on a bus of its own, as this computer, so it works while the service is down.
- boards over Bluetooth (`application/services/device`, its file `bluetooth.go`): scan (`bluetoothscan`),
  add (`bluetoothadd`) and forget (`bluetoothforget`) need `admin` and are marked `Local`. Add checks the
  scope (view or act, never admin) and that the board is nearby; its `Pairing` runs the pairing in a job.
  What the board becomes (bound to the computer's identifier for it, approved, two audit lines) is the
  service's `AddBluetooth`. The radio is `ports/out/bluetooth`; its adapter is Deck Link's `Uplinks`
  (`infrastructure/decklink/bluetooth.go`), which runs the sessions over the carrier, `infrastructure/ble`: the
  helper and its byte streams, nothing else (`bletest` is its fake helper). Forget has no route: revoking
  or removing a board, or an add that failed, forgets it in the uplinks. The management API sends scan
  and add on its bus; its listener writes their audit line (`server.Audited`), so each keeps one line.

- the settings and the Claude accounts (`application/services/settings`): every setting as one
  document (`settingsget`, `GET /admin/v1/settings`), a change to some of them (`settingspatch`), the
  account new agents start in (`accountdefault`) and an account's colour (`accountcolor`). All four need
  `admin` and are marked `Local`. The service reads and writes `config.json` through its one owner
  (`repository.ConfigRepository`, in one edit per change). Start at login, the tray app and the agentctl
  command are ports: `ports/out/login` (the service manager, `internal/infrastructure/service`), `ports/out/autostart`
  (`infrastructure/autostart`) and `ports/out/clilink` (`infrastructure/clilink`). The rest of the
  computer it reaches (the default Wi-Fi network, the magic trick, the CPU guard, the screens) is its
  `Host`, which the management API gives it for now. A refusal it words with its HTTP status is
  `apperrors.Refusal`, as for the firmware commands.
- the projects (`application/services/project`, `project_book.go` and `project_page.go`): the list as the
  Settings page reads it (`projectlist`, `GET /admin/v1/projects`), one project for its day
  (`projectget`, `GET /admin/v1/projects/{name}/today`), and add, save, remove and start
  (`ProjectCreatePageCommand`, `ProjectUpdatePageCommand`, `ProjectRemovePageCommand` and
  `ProjectStartPageCommand`, beside MCP's commands in `projectcreate`, `projectupdate`, `projectremove`
  and `agentstart`). All six need `admin` and are marked `Local`. The rules (what a valid project is, a
  folder belongs to one project, which project a name or id means) are in `domain/project`; the
  service's `Book` applies them to the page's calls and to MCP's project tools alike, and keeps the list
  through `repository.ProjectRepository`. The management API gives the book its repository
  (`projects.json`, which also refreshes the index of which project each agent is in and tells the
  screens) and what the rules ask of the computer (`project.Machine`: folders and Claude accounts) for
  now.
- the update page (`application/services/update`): what the updater knows (`updateget`,
  `GET /admin/v1/update`), a check now (`updatecheck`) and an install (`updateapply`), which runs as a job
  in the firmware service's job book and downloads and checks the release before it installs it. The
  daily check (`Service.Run`) follows the update mode (`domain/update`, `ModeOf`). Checking, downloading
  and installing are `ports/out/installer` (`internal/infrastructure/update`).
- the deck's own service controls (`application/services/control`): restart (`servicerestart`), only
  through what starts the service at login and only after the answer went out; the agentctl command for
  terminals (`clilinkset`), which never removes a file it didn't make; and the data folder
  (`datafolderopen`).
- the Telegram bridges in Settings (`application/services/chat`, its file `chat_bridges.go`): every bridge
  (`telegramget`) and a change to one (`telegramchange`). The bridges are `ports/out/bridges`, which
  `telegram.Service` answers with the same calls as `/local/telegram` on the unix socket. A bot token
  arrives only in a change's body and never reaches an answer, a refusal, an audit line or the log; only
  a malformed token's bad escape (`invalid URL escape "%zz"`) can show in the refusal, as before.
- the boards and USB ports pages (`application/services/boards`): the USB ports (`portlist`,
  `GET /admin/v1/ports`) and an action on one (`portchange`: register, forget, identify, borrow,
  return), the boards and devices (`devicelist`) and an action on one (`devicechange`: approve, scope,
  rename, revoke, remove, Wi-Fi, uplink), and the builds made on this computer (`buildlist`). Their
  firmware commands are the firmware service's. What each one reads and does, and the checks before a
  firmware job (`services/firmware`'s `Desk` and `Hardware`), are the desk's
  (`infrastructure/boarddesk`). It reads Deck Link through `ports/out/boardlink`, which holds what the
  core knows of a link: the boards connected now, the registered ports and their state, an update over
  Wi-Fi as it goes, and the uplink and image rules; `decklink` keeps those names as aliases.
- the rest of the admin page that has a service of its own: agent restarts (`services/agent`,
  `restart_page.go`: `AgentRestartPageCommand`, `IdleRestartPageCommand` and `restartget`, over
  `controller.RestartLog`); MCP tokens and pairing codes (`services/device`, `page.go`: `mcpget`,
  `tokencreate`, `tokenchange`, `paircode`); the CPU page (`services/cpu`: `cpuget`, `cpurelease` and
  `cpuslow`, over `ports/out/cpumeter`, which `proc` and `infrastructure/cpuguard` answer); the status line
  (`services/diagnostics`, `status.go`: `systemget`, over `deckfacts.StatusSource`); and the jobs
  (`services/firmware`, `jobs_page.go`: `joblist`, `jobget`, and `eventswatch`, which lets the caller of
  `GET /admin/v1/events` in once before the stream starts; the stream asks the status line as that
  caller). All need `admin` and are marked `Local`. A token's secret and a pairing code are in the answer
  that makes them and nowhere else: not in a refusal, an audit line or the log.
- All of these need `admin` and are marked `Local`; the management API sends them as the caller its
  listener checked, and its listener writes their audit line (`server.Audited`), so each keeps one line.
- Each listener builds the caller it checked, with its scope and surface (`Caller.Holding`): the unix
  socket and the dashboard hold `admin` on `Local`; a device, an MCP token, Telegram and another machine
  hold their own scope on `Network`. The bus never reads a scope from a name, and a request no listener
  checked has no scope, so the bus refuses it.
- The bus shares the daemon's agent locks (`controller.Locker`), so a command, a prompt, a queued prompt
  and a restart on one agent take turns. Under the bus, the daemon types a prompt with `PromptHeld`
  (`controller.HeldPrompter`), which leaves the lock to its caller; the queue types into an emptied
  input box with `PromptCleanHeld` (`controller.CleanHeldPrompter`), never with `PromptClean`, which
  locks. On the listeners the wait ends with the request. A command from a Deck Link board, another
  machine, MCP or Telegram has no request to end it, so it waits at most 10 s
  (`bus.WithLockWait`), then gets `apperrors.ErrAgentHeld` (409, audited) and never runs.
  Hand over waits its turn too. `focus`, move, attention, a hat, a pet hatch, taking a queued prompt
  back, a rank and a project are marked `Unlocked`: they type nothing. A restart is `Unlocked` too: it
  answers at once and takes the lock itself when it stops the agent. A queue-mode prompt
  (`bus.LockedIf`) takes the lock only to type in at once (`bus.Lock`, with the same bound); one that
  is only kept goes in the queue straight away.
- A refusal is `apperrors.ErrForbidden` or `apperrors.ErrLocalOnly` (403 on HTTP), and it is audited
  like any other outcome, a refused query too (`bus.Ask` writes a line only for a refusal), in the
  same words as a refusal at a listener: `refused: <scope>, needs <scope>`.
- The HTTP API keeps writing each command's audit line and traffic with its HTTP status, as before; the
  bus writes them only for a command that came another way, so a command has one line either way.
- Starting and restarting agents and changing projects over MCP (the admin page sends its own, marked
  `Local`, above): `agentstart`, `agentrestart` (one agent, or every idle one) in
  `services/agent` (`agent_start.go`), and `projectcreate`, `projectupdate`, `projectremove` in
  `services/project`. They have no route, so each
  is named after its tool's audit action (`mcp start_agent`), and the bus refuses a token without
  `admin` in the same words as before. Their audit lines have always said what happened (`start agent`,
  `claude n3w0n3`; `restart agent <id>`, 202, 409 or 422), so the result words them (`bus.Reported`)
  and the bus writes them in place of its own line; a call stopped at a wrong argument writes none, as
  before. None waits for an agent's lock: a start has no agent yet, and a restart answers at once and
  takes the lock itself when it stops the agent, a second later.
- The unix socket's own writes go on the bus too, as this computer (`admin`, marked `Local`, so the
  network side is refused even with `admin`): a hook's event (`POST /hook`, `sessionevent`) and a start
  from the CLI (`POST /local/agents`, `agentstart.LocalStartCommand`), in `services/agent`
  (`agent_socket.go`), to the controller that socket's handler was built with (each handler keeps its
  own); a start carries the CLI's options whole. Neither names an agent to the bus,
  so a hook never waits for an agent's lock and hooks are folded in the order they come. Neither has
  ever written an audit line, and neither does now (`bus.Reported` with no lines); a start that went
  through is recorded as traffic from this computer to the new agent, as before.
- MCP's tools build their commands and queries and send them on the bus as the token
  (`infrastructure/mcp`, `mcp_calls.go`);
  none goes through the web API's handlers any more. A tool that stands for a route keeps that route's
  ways: the bus checks the token before the tool reads what it was sent (`bus.Check`), the route's
  audit line (its method and path, the HTTP status, the detail) and traffic, the route's body limits,
  and a call for another machine's agent goes there as the API sends it. `get_agent` asks `agentget`,
  which, like `get_hierarchy`, has no route and needs what `GET /v1/state` needs. The agent an MCP call
  names over the unix socket is a label on the line, never a permission. An id the deck doesn't make
  (a `/`, `?`, `#`, `%` or `..` in it) gets the scope the API read from such a path, and never goes to
  another machine (`machine.ShapedPath`, `mcpOddCheck`; `forwardCall` refuses it for the API too). MCP
  doesn't import the HTTP adapter: it reaches the deck through `mcp.Core` (the bus, the read model, the
  API's audit lines, a call sent to another machine) and `mcp.Deps`, which `server.Server` and the
  composition root give it (`internal/app/listeners`), and it keeps its own table from an application
  error to the status its audit line names (`errors.go`), a test holding it to the API's.
- Deck Link boards send commands too. A session builds the command or query from each frame, with the
  board as the caller (its name and the scope the registry gives it), and the deck runs it on the bus
  (`decklink.ServerDeck.Call`, `board_calls.go`) the way the web API's route for it
  did when frames were replayed through the API: the board's scope checked before anything it sent
  is read, the route's audit line and traffic, its body limits and words, a call for another machine's
  agent sent there, and the route's status and JSON body as the answer the session turns into its reply.
  A command whose caller isn't the board is refused. An id the deck doesn't make gets the scope the API
  read from its path and never goes to another machine. `link.Commands` lists what each frame sends;
  the parity test walks it against `link.proto` and [protocol.md](protocol.md), and a test sends every
  frame and checks it. `GET /v1/machines` and `GET /v1/accounts` have no query on the bus yet
  (`link.Reads`): their queries come with the node and the settings.
- Deck Link doesn't import the HTTP server. It defines the port it needs, `decklink.Core` (the read
  model, the device registry and audit log, the bus, the API's audit lines and scopes, a call sent to
  another machine, pairing); `server.Server` implements it and `internal/app` wires it in. It keeps its
  own table from an application error to the status of a board's Result (`board_answers.go`), a test
  holding it to the API's. `agentctl link sim` and `agentctl link check` go through the adapter too
  (`decklink.NewSimBoard`, `decklink.SimCommand`, `decklink.Check`): only `infrastructure/decklink`
  imports `linkpb`.
- The rules of an agent's life on the deck's own tmux server are in `services/agent` (`Lifecycle`):
  start, restart on its own conversation, restore after the server or the computer went down (by hand,
  or at once with restore `auto`), resume, hand over to another Claude account, and which agents count
  as lost when the deck starts. The daemon builds it over its store and its agent locks, and gives it
  the tmux server, the login shell and Claude's accounts through `ports/out/launcher`. What is left of
  `infrastructure/daemon` is adapters: the watchers, the tick that reads tmux, focus and the hooks. Its
  history, watched and off-deck files go through `statefile.Files`.

- Who may talk to the deck from Telegram is `domain/chat`: only the paired account, only from an
  approved chat, and never a sender that is ignored. `Book.Admit` decides what the bot does with each
  message (ignore it, count a failed try, ask for approval, keep it for the chat's agent); `Book.Failed`
  counts failed tries to get in and opens the intrusion alert; approving and denying a chat are
  `ApproveChat` and `DenyChat`. The Telegram adapter reads messages, keeps `telegram.json` and says what
  the rules decide. A chat's messages go to its agent through `application/services/chat`: the prompt
  command in queue mode from the caller `telegram` (`chat.Caller()`, scope `act`), sent through the bus by
  `Server.Prompt`, which writes the same audit line and traffic as `POST /v1/agents/{id}/prompt`.

- Hats and pets are rules without files. `domain/hats` picks an agent's hat from its folder and checks a
  hat set by hand; `domain/pets` is the game (`Herd`: feeding, hunger, hatching, what a pet looks like),
  with the time and the settings passed in. `infrastructure/hats` keeps the hats set by hand in
  `config.json` through its one owner (`repository.ConfigRepository`, the adapter is `configfile`);
  `infrastructure/pets` keeps `pets.json` through `filestore` and reads the pets' settings. Their books
  are the deck read model's hats and pets sources, and the deck service sets hats through
  `repository.HatRepository`.

- Usage limits and the CPU guard are rules without the machine. `domain/limits` keeps what the tools
  report and says when an agent is out, with the time passed in; `infrastructure/limits` puts it on the
  clock and keeps `limits.json` through `filestore`. `domain/cpuguard` holds the setting and its
  schedule, when the computer is busy and when it is calm again (`Decide`), and which agent to slow and
  which processes to put back (`Pick`, `Resume`, `Recover`; never pid 1 or the deck's own).
  `infrastructure/cpuguard` keeps the state, the clock and `slowed.json`; it reads the processes through
  `proc.Processes` and takes the action through the `cpuguard.Priority` port (`proc.Priority`: background
  mode on macOS).

A command returns a small domain value and an error from `apperrors`, never a wire type.

After a write, a service tells the one in-process notifier (topics `deck`, `map`, `traffic`, `machines`,
`admin`). `/v1/events`, Deck Link sessions, the pets, the queue worker and Telegram listen to it. A message
means "read again"; it never blocks the writer.

## Transports are thin adapters

HTTP (`/v1` on its three listeners, and `/admin/v1`), Deck Link, MCP, Telegram and the unix socket each do
four things and no more:

1. parse their own wire form;
2. build the command or query, with the caller they have checked (a device certificate, a cookie, an MCP
   token, a chat);
3. send it through the bus;
4. turn the answer or the error into their own form, from one small table each: an HTTP status, a Deck
   Link result code, an MCP error text, a CLI line.

No transport calls another one, and none replays an HTTP request inside the process: `Server.Dispatch`
is gone, and a test (`TestTheAPIIsNeverReplayed`) fails if it comes back, or if the deck's own code
imports `net/http/httptest` under any name, has a writer of its own to catch an answer in, or names what
holds the API's routes (`api`, `apiRoutes`, `runMux`, a listener's handler) outside the places that build
and serve them. It reads names, not types, so it can't see a second call run inside one of those places.
None is left: a call another machine sent was the last, and now goes on the bus like the rest
(`runFromMachine`, below). The security model doesn't change: TLS 1.3 and the device
certificate on the network listener, and the dashboard on `127.0.0.1`, stay in `infrastructure/httpserver`
with their tests. A management command is marked `Local`, so the bus refuses it from the network listener
even when it arrives through MCP or a board.

Files, tmux, the harness apps (Orca, herdr, cmux, iTerm2), the Claude and Codex sessions, the Keychain and
the Telegram Bot API sit behind ports. Each port has a real adapter and an in-memory one
(`infrastructure/memory`). The demo deck and the application tests run on the in-memory ones, so the demo
is the real deck with other adapters, not a second copy of the rules.

## The lanes of 0.8.0

The move is cut into small PRs. Each is green on its own, either moves code or fixes something (never
both), and keeps the black-box tests (HTTP, Deck Link frames, MCP, the CLI on a demo deck) untouched. A
lane is a stack of PRs over its own packages; lanes run at the same time. Each section below is owned by
its lane.

### Net: the rules, the goldens, the wiring

This page and `internal/archtest` (A01); golden tests that pin today's state JSON, audit lines, scopes and
error sentences before anything moves (A02); `serve` split into one wiring file per area,
`cmd/agentctl/wire_<area>.go`, so lanes add wiring without editing one function (A03).

### R: reliability, then the rule packages

Fixes first: the queue worker that can spin, a failed tmux listing that marks every agent exited, one
atomic writer for state files (`filestore`), queued prompts that survive a crash, one action per agent at a
time, one owner for `config.json`, a clean stop, deadlines. Then `pets`, `hats`, `limits` and `cpuguard`
move to `domain/` with their files and process readings behind ports.

### K: the core

`domain/agent` (the prompt and answer rules, one status machine), `domain/access` (scope, surface, a typed
caller) and `domain/prompt`; the ports leave the HTTP package; `domain/link` and `domain/queue`. Then the
bus, `services/agent` and the first commands; `agentprompt` and the queue service; links, ranks and
projects as commands; the map read model, which no longer writes on `GET /v1/map`; devices, pairing and
tokens as a service.

Devices are the first service in: `application/services/device` pairs a device with a code or a key made
here, pairs a Deck Link board for Wi-Fi, approves, revokes, repairs and removes a device, sets its scope
and USB auto-approve, and makes and revokes MCP tokens. `POST /v1/pair`, the unix socket's device
commands, Deck Link pairing and the admin page all call it. It signs through `ports/out/certs` (`pki.Issuer`),
writes the audit log through `ports/out/audit`, and `devices.json` and `mcp-tokens.json` go through
`ports/out/statefile` (`filestore.JSON`). The security model in [protocol.md](protocol.md) is unchanged.

### T: transports and Telegram

The parity test sees PUT and DELETE routes; the deck's other commands (move, attention, order, hats, pets,
the magic trick, sessions, handoff); start, restart and projects on the bus; Telegram's Bot API behind a
port and its chat rules as a service. Then MCP, Deck Link and HTTP `/v1` become adapters in
`infrastructure/{mcp,decklink,httpserver}`; `Server.Dispatch` is deleted, and the unix socket's hook
and agent start are commands.

HTTP `/v1` is moving in steps. Its handlers are in `infrastructure/httpserver/handlers/<entity>` (`agent`,
`queue`, `link`, `agentmap`, `deck`, `machine`, `events`, `device`): each reads its request, builds the
command or query with the caller the listener checked, sends it on the bus and writes the answer. The
event stream (`GET /v1/events`) asks the state, the map and the machines on the bus as its caller, each
time the deck's notifier ticks. A call for another machine's agent (`<id>@<tag>`) goes through
`httpserver.Forwarding`, which reads the request and writes the answer; the machine service decides what
may go and the server writes the forward's audit line, for MCP too. `POST /v1/pair` is `device.Pair`. The
unix socket's own routes, `/local` (devices, machines, Deck Link boards, config edits, starting and
resuming agents, the login code), are in `infrastructure/httpserver/local`. What they share is in
`infrastructure/httpserver/httpapi`: the caller and the audit detail on the request, JSON answers, the
words for a body a route can't take, and the error registry, one table from an application error to an
HTTP status (`httpapi.StatusOf`). Another machine's calls read their statuses from that table too;
MCP and Deck Link keep their own. The words are `apperrors`' (`words.go`), so every transport says the same. `httpserver.Routes` puts the `/v1` routes on a mux. The three listeners are in
`infrastructure/httpserver` too, as they were: the unix socket (`httpserver.Socket`, in `local`: `/v1`,
`/admin/v1`, `/local`, MCP over stdio and the hooks; `ServeUnix` makes the socket file `0600`), the
dashboard (`httpserver.Dashboard`: the host check against `127.0.0.1`, the one-time login codes and the
session cookie, same-origin writes; `LoopbackOnly` refuses any other address before the service starts)
and the network listener (`httpserver.Device` and `httpserver.TLSConfig`: TLS 1.3, a device certificate
checked in the handshake, `POST /v1/pair` only without one, the scope check). Each serves the routes as
the caller it checked (`httpserver.Audit`, which writes the audit line of a call that changes something).
The composition root builds their deps from the server's parts (`internal/app/listeners`:
`LocalHandler`, `UnixHandler`, `DeviceHandler`, `TLSConfig`; I07). What was left of the server is
`infrastructure/httpserver/server` (I09): the bus's wiring, audit and traffic, the calls between machines
(`/node/v1`) and `NeedScope`. MCP and Deck Link's commands left it for their own adapters. Goldens
(`internal/golden`: `TestWire`, `TestWireLocal`, `TestWirePair`, `TestWireEvents`;
`infrastructure/httpserver/server`: `TestWireForward`) pin every route
over real HTTP on each listener and scope, headers and audit lines included, so the move can't change
what a caller sees.

Links, ranks, projects and map positions stay web-only in 0.8.0: they have no Deck Link command, the
parity test and [protocol.md](protocol.md) say so, and `link.proto` is not touched.

### I: infrastructure behind ports

Contract tests for tmux and the harness apps first; the `Terminal` port; `AgentRepository`, with harness
bookkeeping moved out of the agent; the deck read model with typed sources; Claude, Codex and the app
watchers as session sources; what is left of the daemon moves into services and adapters; the demo
deck runs on the in-memory adapters, with a scripted session source (`infrastructure/scripted`) that plays
its fleet.

### H: management, hardware, updates, machines

Flashing and serial ports behind ports; updates split into rules and adapters; tests for `node` first.
Then firmware jobs, Bluetooth, settings and accounts, diagnostics and the rest of the admin page as
commands and queries marked `Local`; `node` behind the bus.

Flashing and serial are the first ports in: `application/ports/out/flasher` and
`application/ports/out/serialports` hold the interfaces and their types, `flash` and `serial` are the
adapters, and each adapter carries its demo fake (`flash.Demo`, `serial.DemoList`). The admin handlers
see the ports only.

Updates follow: the rules (what a version is and which is newer, how a copy was installed, what the deck
offers for a release) are in `domain/update`; reading releases is `ports/out/releases` and checking,
downloading and installing is `ports/out/installer`, with `internal/infrastructure/update` as the adapter for both and
`update.Demo` as the demo's.

The rest of the admin page then sends commands and asks queries. The update page, the service controls
and the Telegram bridges went first (M04a), then the USB ports and boards pages with their firmware
checks, which no longer read Deck Link's package (M04b), then agent restarts, MCP tokens, pairing, the CPU
page, the status line and the jobs (M04c). Still calling packages from the admin API (`infrastructure/httpserver/admin`), and why:

- the Bluetooth page's lists and its add job (`ble.go`): scan and add are commands already, the list of
  boards nearby and the job around a pairing are next;
- the firmware catalogue (`GET /admin/v1/firmware`) and the agents and accounts list (`agents.go`),
  which have no query yet;
- the adapters the services read through (`deckFacts`, `statusFacts`, `cpuMeter`, `devicePage`,
  `projectFile`, the settings `Host`), the service controls' (`adminLogin`, `adminCLI`, `adminFolder`,
  `adminTray`) and the boards desk's `Host` (`boardHost`): they read the deck's fields and other
  packages, so they go with the composition root. The status line and the report read the desk's rows
  through one-line forwarders (`deviceRows`, `portRows`);
- the demo wiring of `serve --demo` (`demo.go`, `demoble.go`): its made-up boards, ports, flasher,
  release and Bluetooth, wiring too, until the composition root.

Machines (multi-node) are behind the bus too. `application/services/machine` answers `machinelist`
(`GET /v1/machines`), sends a call for another machine's agent there (`Forward`), and checks a call
another machine sent before it runs here (`Admit`). Both sides read a call with one rule,
`domain/machine`: an agent id the deck makes and one of the API's calls for an agent, nothing else. A
call carries the scope of the caller who asked, and the receiving machine checks the command it stands
for against that scope, never against its trust in the machine. The other machines are
`ports/out/machines`, with `node.Manager` as the adapter; its link tells the deck's `Notifier` (the
machines topic), its files go through `filestore`, and a call from another machine runs at most once
(its key is kept before it runs). Once `Admit` lets a call in, it names the command the call stands for
(by its route), the agent and a queued prompt's id; the receiver reads the body with the same code as
that route on the listeners (`httpserver.AgentCalls`, one handler per call for an agent) and sends the
command on the bus as the machine, holding the asker's scope. The answer, the audit lines and the
traffic are the ones the route gives, byte for byte, so a 0.7 machine reads them as before.

### Tail: the composition root and the folder moves

`internal/app` (I07) is the composition root: `agentctl serve` reads its flags and `config.json` into an
`app.Config`; `app.New` wires the deck one module per area (`agents.go`, `hats.go`, `web.go`, `queue.go`,
`link.go`, `admin.go`, `telegram.go`, `maps.go`, `cpu.go`, `devices.go`, `node.go`, each with its
`XxxDeps`, `XxxModule` and `NewXxxModule`), in the order the A03 wiring files had; `Run` starts their
goroutines (`run.go`, the one place that may) and the listeners last, and on a stop ends them, runs the
modules' stops and saves the state last. `internal/app/listeners` builds the three listeners' handlers
from the server's parts, in a package of its own so the tests of the packages app wires can build the
same ones. Then every package moved into the four folders with `git mv` (I08: the harness, hardware
and tool adapters; I09: the rest, see below). Last, the aliases kept during the move and the allowlist
go (F01); after that this page describes what is.

Where the packages that stood outside the folders went (I09):

| was | is |
|---|---|
| `model`, `header`, `links`, `agentmap`, `pricing`, `redact`, `traffic` | `domain/<name>` |
| `devices`, `store`, `queue` | `application/<name>` (the queue reads and writes its file through `statefile`) |
| `accounts`, `daemon`, `demo`, `sim`, `telegram` | `infrastructure/<name>` |
| `web`, `node`, `admin`, `server` | `infrastructure/httpserver/<name>` |
| `link` (with `linkpb`) | `infrastructure/decklink` |
| MCP (`server/mcp*.go`, `sender.go`) | `infrastructure/mcp` |
| Deck Link's commands (`server/board_calls.go`) | `infrastructure/decklink` |

## Adding code during 0.8.0

- The backend is feature-frozen until 0.8.0 RC1: bug fixes go in as their own PRs, features wait.
- New packages go into the four folders and follow this page. The test holds there from day one.
- If the test fails on an import, change the code.
