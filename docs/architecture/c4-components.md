# C4 level 3: inside agentctl, and the two UI stacks

Back to [containers](c4-containers.md). The import rules behind this picture are in
[architecture.md](../architecture.md); what imports what today, generated from the code, is in
[layers.md](layers.md).

## agentctl

Every surface turns what it received into a command or a query, with the caller it checked, and sends
it on one bus. The bus checks the scope, takes the agent's lock, calls the service and writes the
audit line. Services hold the steps, the domain holds the rules, and everything outside (files, tmux,
the harness apps, the Keychain, boards, Telegram) sits behind a port.

```mermaid
flowchart TB
  subgraph root["app: the composition root"]
    appnew["app.New: one module per area,<br/>builds every adapter and service"]
    run["run.go: starts the goroutines,<br/>the listeners last; the clean stop"]
    listeners["app/listeners: the three listeners' handlers"]
    cmd["cmd/agentctl: the CLI and serve"]
  end

  subgraph transports["infrastructure: transports (driving adapters)"]
    subgraph httpserver["httpserver"]
      lis["Socket, Dashboard, Device:<br/>the three listeners, TLS 1.3"]
      handlers["handlers: the /v1 routes, one package per entity"]
      httpapi["httpapi: error to HTTP status"]
      local["local: /local, the socket's own routes"]
      admin["admin: /admin/v1, this computer only"]
      nodeh["node: /node/v1, calls from other machines"]
      webh["web: the embedded dashboard files"]
      server["server: the bus wiring, Need, audit, traffic"]
    end
    mcp["mcp: MCP tools"]
    decklink["decklink: Deck Link sessions<br/>(USB serial, Bluetooth, Wi-Fi)"]
    telegram["telegram: the bridge"]
  end

  subgraph application["application"]
    bus["bus: Send and Ask<br/>scope, surface, lock, audit, traffic"]
    portsin["ports/in: commands and queries"]
    services["services, one per area: agent, queue, link, agentmap,<br/>project, device, machine, chat, settings,<br/>control, update, firmware, boards, diagnostics, cpu"]
    readmodels["read models: the deck snapshot, the agent map"]
    state["state: store (the agents), queue, devices"]
    agentlock["agentlock: one action per agent"]
    apperrors["apperrors: the errors every transport maps"]
    portsout["ports/out, repository, controller:<br/>what the application needs from outside"]
  end

  subgraph domain["domain: the rules"]
    rules["agent (the status machine), prompt, queue,<br/>links, agentmap, project, device, chat, ..."]
    access["access: scope, surface, caller"]
    model["model: the wire shapes"]
  end

  subgraph adapters["infrastructure: driven adapters"]
    harn["harnesses: tmux, claude, codex,<br/>orca, herdr, cmux, iterm2, daemon (the watchers)"]
    files["files: filestore (atomic writes), configfile,<br/>paths, logfile, hats, pets, limits, accounts"]
    machine["this computer: pki (the CA), proc,<br/>service, autostart, clilink"]
    boardsio["boards and releases: serial, flash,<br/>ble, firmware, update"]
    demo["demo: memory, scripted, sim"]
  end

  cmd --> appnew
  appnew --> run
  appnew --> listeners
  listeners --> lis
  lis --> handlers & local & admin & nodeh & webh
  handlers & local & admin & nodeh --> server
  server --> bus
  mcp --> bus
  decklink --> bus
  telegram --> bus
  handlers -.-> httpapi
  bus --> agentlock
  bus --> services
  bus -.-> portsin
  services --> readmodels
  services --> state
  services --> rules
  services --> portsout
  state --> portsout
  rules --> access & model
  services -.-> apperrors
  harn -. implements .-> portsout
  files -. implements .-> portsout
  machine -. implements .-> portsout
  boardsio -. implements .-> portsout
  demo -. implements .-> portsout
  appnew -. wires .-> transports
  appnew -. wires .-> adapters
```

| component | where | what it does |
|---|---|---|
| composition root | `internal/app`, `cmd/agentctl` | `serve` reads the flags and `config.json`; `app.New` builds every module (agents, hats, web, queue, link, admin, telegram, maps, cpu, devices, node) with the real adapters or the demo's; `Run` starts them and stops them cleanly |
| listeners | `internal/app/listeners`, `httpserver` | the unix socket, the dashboard on `127.0.0.1` and the network listener (TLS 1.3, device certificates); each builds the caller it checked |
| HTTP handlers | `httpserver/handlers/<entity>`, `local`, `admin`, `node` | parse a request, build the command, send it on the bus, turn the answer into JSON and a status (`httpapi.StatusOf`) |
| server | `httpserver/server` | what the transports share: the bus's wiring, `Need(method, path)` for the scope check before a body is read, the audit log and traffic |
| MCP | `infrastructure/mcp` | the MCP tools; each tool that stands for a route keeps its scope, audit line and limits |
| Deck Link | `infrastructure/decklink` | a board's protobuf frames become commands with the board as the caller; state goes back as frames |
| Telegram | `infrastructure/telegram` | a chat's messages become prompts to its agent; the agent's replies go back to the chat |
| bus | `application/bus` | the one dispatcher every transport uses: recover, check scope and surface, take the agent's lock, call the service, audit, record traffic |
| commands and queries | `application/ports/in` | one struct per write or read, each saying the scope it needs and the surface it may come from |
| services | `application/services/<area>` | the steps of each area: a prompt, an answer, the queue's delivery, pairing, a node call, a Telegram chat |
| read models | `application/readmodel` | what screens read: the deck snapshot and the agent map; reading writes nothing |
| state | `application/store`, `queue`, `devices` | the agents, the queued prompts and the device registry, saved through ports |
| apperrors | `application/apperrors` | the errors a transport can see; HTTP, MCP and Deck Link each map them with one table |
| ports | `application/ports/out`, `repository`, `controller` | the interfaces the application needs: terminal, audit, notifier, board link, releases, sessions, ... |
| domain | `internal/domain` | the rules in plain Go: when an agent can take a prompt, the status machine, who may change a link, when the queue delivers; no files, network or clock of its own |
| harnesses | `tmux`, `claude`, `codex`, `orca`, `herdr`, `cmux`, `iterm2`, `daemon` | start and find sessions, type keys, read transcripts and screens, watch Codex rollouts. Adding one: [harnesses.md](../harnesses.md) |
| files | `filestore`, `configfile`, `paths`, ... | every state file is replaced atomically through `filestore`; `config.json` has one writer |
| this computer | `pki`, `proc`, `service`, `autostart`, `clilink` | the CA and certificates (key in the Keychain), the launchd or systemd service, the terminal command |
| boards and releases | `serial`, `flash`, `ble`, `firmware`, `update` | serial ports, flashing an ESP32 through its ROM bootloader, the Bluetooth helper, firmware and app updates |
| demo | `memory`, `scripted`, `demo`, `sim` | `serve --demo`: the same deck with in-memory and scripted adapters |

## The UI stacks

Both stacks have the same layers, from the bottom up; the rules and the guards that hold them are in
[frontend.md](../frontend.md).

```mermaid
flowchart BT
  tokens["tokens<br/>colours, type, spacing"]
  art["art<br/>critter, hats, pets"]
  data["data<br/>model, queries, commands, events"]
  rules["rules<br/>status words, needs you, looks"]
  atoms["atoms<br/>one visual thing"]
  molecules["molecules<br/>a few atoms, one job"]
  organisms["organisms<br/>a section with behaviour"]
  templates["templates<br/>layouts with slots"]
  pages["pages<br/>one per screen: reads queries"]
  api[["agentctl /v1"]]
  art --> tokens
  rules --> tokens
  rules -. the model .-> data
  atoms --> art & rules
  molecules --> atoms
  organisms --> molecules
  organisms -. commands .-> data
  templates --> organisms
  pages --> templates
  pages -. queries .-> data
  data -->|"HTTP + SSE"| api
```

| stack | where | how it gets the deck | layers |
|---|---|---|---|
| web dashboard | `backend/internal/infrastructure/httpserver/web/static` | `data/client.js` (the one fetch) and `data/events.js` (`/v1/events`, `/admin/v1/events`) on the dashboard listener | `tokens/`, `lib/deck` (the art), `data/`, `rules/`, `atoms/` to `pages/`; plain ES modules, no build step |
| Flutter deck UI | `clients/flutter/agents_ui/lib/src` | `data/http` (HTTPS with a device certificate on the desk panel; the unix socket in the menu bar app), or the fake for tests and the demo | `tokens/`, `art/`, `data/`, `rules/`, `atoms/` to `pages/` |
| menu bar app | `clients/macos/lib` | `data/service.dart` over the unix socket; the deck's screens from `agents_ui` | `data/`, `rules/`, `atoms/`, `organisms/`, `pages/` |

The colours and type come from one file, `clients/tokens/tokens.json`, generated into both stacks by
`gentokens` ([frontend.md](../frontend.md#design-tokens)).
