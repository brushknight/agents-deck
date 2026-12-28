# C4 level 2: the containers

What runs where, and what each piece speaks. Back to [the system context](c4-context.md); inside
`agentctl`: [components](c4-components.md).

Three views of the same containers: what talks to `agentctl` on this computer, what reaches it from
outside, and which code each piece is built from.

## On this computer

```mermaid
flowchart TB
  tmux["agents in tmux and the harness apps<br/>Claude Code, Codex sessions"]
  cli["agentctl CLI<br/>status, ls, web, hook, mcp, ..."]
  browser["browser"]
  mcpc["MCP client<br/>an orchestrating agent"]
  menubar["menu bar app<br/>clients/macos"]
  subgraph serve["agentctl serve, the daemon"]
    sock["unix socket listener<br/>agentd.sock, 0600<br/>/v1, /local, /admin/v1"]
    dash["dashboard listener<br/>127.0.0.1:7340<br/>/v1, /admin/v1, POST /mcp"]
    web["web dashboard<br/>static ES modules, embedded"]
    core["the deck<br/>services, bus, rules"]
  end
  data[("data folder<br/>config.json, agents.json,<br/>prompt-queue.json, devices.json,<br/>mcp-tokens.json, machines.json,<br/>telegram.json, audit.log, ca.pem")]
  keychain[("Keychain<br/>the CA key,<br/>the Wi-Fi password")]

  tmux -->|"hooks and status line<br/>run agentctl"| cli
  cli -->|"HTTP over the unix socket"| sock
  mcpc -->|"MCP over stdio<br/>(agentctl mcp)"| cli
  menubar -->|"HTTP + SSE over the unix socket"| sock
  browser -->|"HTTP + SSE, login cookie"| dash
  mcpc -->|"MCP, Streamable HTTP + token"| dash
  dash -. serves .-> web
  sock --> core
  dash --> core
  core -. "tmux keys, harness app calls,<br/>reads transcripts" .-> tmux
  core -->|"atomic writes"| data
  core --> keychain
```

## From outside

```mermaid
flowchart LR
  subgraph agentctl["agentctl"]
    net["network listener<br/>:7341, TLS 1.3<br/>/v1, /v1/link, /node/v1"]
    core["the daemon<br/>services, bus, rules"]
    net --> core
  end
  bleh["deck-ble<br/>Bluetooth helper, Swift"]
  panel["desk panel app"]
  board["board firmware<br/>firmware/devices/*"]
  node["another machine's agentctl"]
  tg["Telegram Bot API"]

  panel -->|"HTTPS TLS 1.3 + device certificate,<br/>SSE"| net
  board -->|"Wi-Fi: Deck Link frames in HTTPS,<br/>TLS 1.3 + device certificate"| net
  board <-->|"USB serial: Deck Link<br/>protobuf frames"| core
  board <-->|"Bluetooth LE:<br/>Deck Link frames"| bleh
  bleh <-->|"JSON lines on<br/>stdin and stdout"| core
  node <-->|"HTTPS TLS 1.3 + node certificate,<br/>/node/v1"| net
  core -->|"HTTPS long poll"| tg
```

## Built from

```mermaid
flowchart LR
  subgraph go["backend/ (Go)"]
    agentctl["agentctl"]
    web["web dashboard<br/>httpserver/web/static"]
    web -->|"embedded in"| agentctl
  end
  subgraph flutter["clients/flutter (Dart)"]
    ui["Flutter deck UI<br/>agents_ui"]
  end
  menubar["menu bar app<br/>clients/macos"]
  panel["desk panel app"]
  ui --> menubar
  ui --> panel
  subgraph fw["firmware/ (C)"]
    kit["deck-link kit<br/>framing, handshake, reconnects"]
    pcore["panel-core<br/>the panels' shared screens"]
    devs["devices/*<br/>one folder per board"]
    kit --> devs
    pcore --> devs
  end
  tokens["clients/tokens/tokens.json"] -->|"gentokens"| web
  tokens -->|"gentokens"| ui
```

| container | where | what it does |
|---|---|---|
| `agentctl serve` | `backend/` | the daemon: owns every agent's state, drives tmux and the harness apps, serves the API on three listeners, runs Deck Link sessions, the queue, Telegram and the other machines |
| the three listeners | `backend/internal/infrastructure/httpserver` | the **unix socket** (file `0600`: your user is the check) for the CLI, the hooks and the menu bar; the **dashboard** on `127.0.0.1:7340` only (one-time login code, session cookie, same-origin writes, MCP with a token); the **network listener** on `:7341` (TLS 1.3, a device certificate checked in the handshake; without one, only pairing) |
| `agentctl` CLI | `backend/cmd/agentctl` | the same binary: commands talk to the daemon over the unix socket; `agentctl hook` is what Claude Code's hooks run; `agentctl mcp` is MCP over stdio |
| web dashboard | `backend/internal/infrastructure/httpserver/web/static` | plain ES modules, no build step, embedded in `agentctl` and served by the dashboard listener under a strict CSP. Layers: [frontend.md](../frontend.md) |
| Flutter deck UI | `clients/flutter/agents_ui` | the deck's screens as a Flutter package, used by the desk panel and the menu bar app |
| menu bar app | `clients/macos` | the deck in the macOS menu bar or the Linux tray; a small native shell per platform, the screens from `agents_ui` |
| desk panel | an app on a small computer with a touch screen | the deck on the desk, as a paired device |
| `deck-ble` | `clients/ble/macos` | does the Bluetooth radio work for `agentctl` (which has no cgo), started next to it |
| deck-link kit | `firmware/deck-link` | the C library for Deck Link boards: framing, the handshake, pings, reconnects; with examples |
| panel-core | `firmware/panel-core` | the shared screens of the panel boards: square, big and round layouts |
| devices | `firmware/devices` | one folder per board: its display, touch and backlight drivers, and which layout it uses |
| data folder | `~/.local/share/agents-terminal`, or `$AGENTSTERM_HOME` | the state files, each replaced atomically; the audit log and the log; the deck's CA certificate |
| Keychain | macOS (a `0600` file under `keys/` on Linux and Windows) | the CA's private key and the default Wi-Fi password for boards |

## The protocols

| arrow | protocol | who is let in |
|---|---|---|
| CLI, hooks, menu bar to the daemon | HTTP over the unix socket; SSE for `/v1/events` | your user, by the file's permissions; scope `admin`, surface "this computer" |
| browser to the dashboard | HTTP on `127.0.0.1:7340`; SSE for the event streams | a session per one-time login link: its cookie and its page key; `admin` on this computer |
| MCP client | MCP, Streamable HTTP on `POST /mcp` (dashboard) or stdio through `agentctl mcp` (unix socket) | an MCP token and its scope; never on the network |
| desk panel, phone | HTTPS on `:7341`, TLS 1.3; SSE | a device certificate signed by the deck's CA; scope view, act or admin |
| boards | Deck Link: protobuf frames over USB serial, Bluetooth LE (through `deck-ble`) or Wi-Fi (`GET /v1/link` upgraded on `:7341`) | an approved board; on Wi-Fi its client certificate. See [link/protocol.md](../link/protocol.md) |
| other machines | HTTPS on `:7341`, TLS 1.3, `/node/v1` | a node certificate from the other machine's CA, after a join code |
| Telegram | HTTPS to the Bot API (long poll) | the chats you allowed in Settings |

The API on every listener is the same `/v1`, described in [protocol.md](../protocol.md).
