# Trust boundaries

Back to [architecture.md](../architecture.md). **The security model is in
[protocol.md](../protocol.md#devices-and-security); this page draws it and names where each part is in
the code. Where the two ever differ, protocol.md says what the deck must do.**

Nothing reaches the deck from the network without TLS 1.3 and a certificate the deck's own CA signed,
except the two ways to get one (a pairing code, a machine join code). The web dashboard listens on
`127.0.0.1` only. The unix socket is "this computer": whoever can open it is you.

## The picture

```mermaid
flowchart LR
  subgraph you["this computer, your user"]
    cli["agentctl, hooks,<br/>menu bar app"]
    browser["browser"]
    mcpc["MCP client<br/>(agentctl mcp)"]
    usb["board on USB or Bluetooth"]
    keys[("Keychain: the CA key,<br/>Telegram bot tokens")]
    data[("data folder, 0700:<br/>devices, tokens (hashed),<br/>machines, web sessions (hashed), queue")]
  end

  subgraph deck["agentctl serve"]
    sock["unix socket, 0600<br/>caller: this computer, admin, Local"]
    dash["dashboard, 127.0.0.1 only<br/>host check, session (cookie and page key),<br/>same origin for writes<br/>caller: web, admin, Local"]
    dev["network listener<br/>TLS 1.3, device certificate,<br/>scope view, act or admin, Network"]
    serial["Deck Link on USB serial<br/>and Bluetooth"]
    bus["bus: the scope and surface<br/>of every command"]
  end

  subgraph net["the network"]
    phone["phone, desk panel"]
    wifi["board on Wi-Fi"]
    other["another machine"]
  end

  tg["Telegram Bot API<br/>(outbound HTTPS)"]
  rel["releases<br/>(outbound HTTPS, signed sums)"]

  cli -->|"HTTP over the socket"| sock
  mcpc -->|"/local/mcp + MCP token"| sock
  browser -->|"one-time login code, then the cookie"| dash
  browser -.->|"/mcp + MCP token"| dash
  usb -->|"frames; approve on this computer"| serial
  phone -->|"TLS 1.3 + certificate<br/>(POST /v1/pair with a code: no certificate)"| dev
  wifi -->|"TLS 1.3 + certificate<br/>GET /v1/link"| dev
  other <-->|"TLS 1.3 both ways, each CA pinned<br/>/node/v1 (join with a code)"| dev
  sock --> bus
  dash --> bus
  dev --> bus
  serial --> bus
  deck -->|"long poll"| tg
  deck -->|"download, check"| rel
```

## The listeners

| boundary | who is on the other side | how it is checked | the caller it builds | code |
|---|---|---|---|---|
| unix socket | anyone who can open the file: you (hooks, the CLI, the menu bar app) | the file is `0600` in a folder only you can read | `LocalCaller`: admin, `Local` | `httpserver.ServeUnix`, `restrictSocket` (`infrastructure/httpserver/listen.go`, `socket_unix.go`); routes in `httpserver/local/socket.go` |
| dashboard, `127.0.0.1` | a browser on this computer | the address must be `127.0.0.1:<port>` (`LoopbackOnly`); the `Host` header must be that address (a DNS rebinding guard, else 421); a one-time login code (60 s, from `agentctl web` over the socket) starts a session of its own: an `HttpOnly`, `SameSite=Strict` cookie named for the port, and a page key the dashboard's pages keep in `localStorage`; every `/v1/` and `/admin/` call needs both (a browser sends the cookie to every port of `127.0.0.1`, the key to none); a session ends after 7 days unused, 30 days in all, at a logout or when all are ended; a write needs an `Origin` of the same address, and a read never carries another | `WebCaller`: admin, `Local` | `httpserver.Dashboard` (`dashboard.go`), `Logins` and `Sessions` (`session.go`) |
| network listener | phones, the desk panel, boards on Wi-Fi, other machines | TLS 1.3 only; a client certificate is optional in the handshake, and when given must chain to the deck's CA and belong to an active device (`VerifyConnection`); without one only `POST /v1/pair` and the machine join (`GET /node/v1/ca`, `POST /node/v1/join`) are served; each request's scope is checked against `Need(method, path)` before its body is read; a request under way is checked against the registry again every second, and ends with its connection closed once the device is revoked, removed or holds a lower scope (`watch`) | the device: its name and scope, `Network` | `httpserver.TLSConfig`, `httpserver.Device` (`device.go`), `server.Need` (`httpserver/server/devices.go`) |
| Deck Link, USB and Bluetooth | a board plugged into this computer, or paired with the computer's Bluetooth | a new board is view and not approved until you approve it (or USB auto-approve, act, when the setting is on); Bluetooth boards get view or act, never admin; a certificate for Wi-Fi only over USB or Bluetooth | the board, its own scope, `Network` | `decklink.Session` (`onHello`, `onCertRequest`), `devices.Registry` (`AutoApproveUSB`, `ApproveAs`) |
| node links | another machine of the workspace | each machine signed the other's certificate with its own CA at the join and pins that CA; `/node/v1` past the join needs a device of kind `node`; a forwarded call holds the asker's scope, never more than the machine's, and runs at most once | the asker, with that scope, `Network` | `httpserver/node` (`join.go`, `link.go`, `outbox.go`), `server.ServeNode` (`httpserver/server/nodes.go`), `machine.Service.Admit` |
| MCP | an agent or tool with an MCP token, on the dashboard's `/mcp` or the socket's `/local/mcp` | a bearer token (300 ms on a wrong one); `/mcp` refuses a page from another site by its `Origin` | the token, its own scope, `Network` | `mcp.Server.ServeMCP` (`infrastructure/mcp/mcp.go`) |
| Telegram | the Bot API, outbound only | the bot token; only the paired account in an approved chat is heard; wrong pairing codes raise an alert | `telegram`: act, `Network` | `infrastructure/telegram`, `domain/chat` |

## The scopes, and the second check

Every listener builds the caller it checked; the bus checks it again for every command and query
(`bus.check` in `application/bus/bus.go`):

- **view** reads; **act** also answers, sends and queues prompts, interrupts and moves agents; **admin**
  also dismisses, resumes, hands over, restores, adds live sessions and changes links, ranks and projects
  (the full list is the scopes table in [protocol.md](../protocol.md#devices-and-security)). What each
  route needs is the `Need()` of its command; a path no route serves needs view to read (`GET`) and
  admin for anything else.
- A command marked **`Local`** (the admin page, `/admin/v1`: devices, settings, flashing, updates) runs
  only for a caller that came in on the socket or the dashboard, whatever its scope. A board, a phone, an
  MCP token, Telegram or another machine with admin still can't.
- Approving, revoking and removing devices, making pairing and join codes, and approving a Telegram chat
  happen only on this computer: the socket's `/local` routes, the admin page, or the CLI.

## What crosses each boundary

| boundary | in | out |
|---|---|---|
| unix socket | hook events, CLI starts, the API, the admin API, MCP calls | the API's answers, the login code |
| dashboard | the API and admin API calls of the page, MCP calls | the deck's state and events, the page's files |
| network listener | API calls in the device's scope, Deck Link frames on Wi-Fi, firmware downloads by boards, machine calls | the deck's state and events in the device's scope (a view, as the screen sees it) |
| Deck Link | frames: hello, commands, a CSR | frames: the state, agents, a certificate, the Wi-Fi name and password (only over USB or Bluetooth) |
| node links | calls for this machine's agents, the other machine's agent index | the same, the other way |
| Telegram | messages in approved chats, and their files | status lines (got, queued, failed, typing); never the agent's own answer |
| releases | signed `SHA256SUMS`, images and builds, checked before use | nothing but the request |

## Where secrets live

Paths are relative to the deck's data folder, which the deck creates owner-only (`0700`); every state
file in it is written owner-only (`0600`) through `filestore.Write`.

| secret | where | notes |
|---|---|---|
| the CA's private key | macOS: the login Keychain, service `dev.agents-deck`, item `ca-key` (a data folder other than the usual one adds a suffix of its own). Linux and Windows: `keys/ca-key`, `0600` | `infrastructure/pki`: `keystore_darwin.go`, `keystore_other.go`, `keystore.go`. A copied data folder can't sign certificates on macOS |
| Telegram bot tokens | the same keystore, item `telegram-bot-token-<id>` | never in an answer, an audit line or the log |
| MCP tokens | `mcp-tokens.json`: only a SHA-256 of each | the token itself is shown once, when it is made (`application/devices/tokens.go`) |
| the dashboard's sessions | `web-sessions.json`, `0600`: only a SHA-256 of each session's cookie value and page key | one session per login; the values themselves are only in the browser (`httpserver/session.go`) |
| device keys | on each device; the deck keeps the certificate's serial and fingerprint in `devices.json` | `agentctl pair --bundle` makes a key on this computer to copy to a device |
| machine links | `machines.json`, `0600`: this machine's client certificate and key for each other machine | `httpserver/node` |
| pairing codes, join codes, login codes | in memory only: 2 min, 5 min, 60 s; each works once | |
| the network listener's key | `server-key.pem`, `0600`; `server-cert.pem` and `ca.pem` are public | `pki/ca.go` |
