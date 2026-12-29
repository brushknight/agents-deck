# agents deck protocol v1

One Go daemon (`agentctl serve`) owns all agent state. Clients:

| client | transport | auth |
|---|---|---|
| desk panel (Flutter, 720×720), later a phone app | HTTPS on the network, `:7341`, **TLS 1.3 only** | a **client certificate per device**, signed by the deck's CA; scope view, act or admin |
| web UI (served by the daemon) | HTTP on `127.0.0.1:7340` only | a session per login, started by a one-time login URL from `agentctl web`: an HttpOnly SameSite=Strict cookie plus a page key only the dashboard's own pages can read ([The dashboard's session](#the-dashboards-session)) |
| menu bar app, Claude Code hooks, `agentctl` CLI | unix socket `~/.local/share/agents-terminal/agentd.sock` (0600); on Windows `%LOCALAPPDATA%\agents-deck\agentd.sock` (Windows 10 1803 and later have unix sockets) | filesystem permissions: your user (on Windows, the folder under your profile is private to you). When that path is too long for a socket (over 100 bytes), it goes in a folder only you can use: `$TMPDIR` on macOS, `$XDG_RUNTIME_DIR` or a 0700 `agents-deck-<uid>` folder in the temp folder on Linux; never in a shared `/tmp`. With no such folder, or a socket folder that others can write to, the service doesn't start and says why. Since the service may have started with another environment than your shell (`$XDG_RUNTIME_DIR` is set by a login session, not by `su`, cron or ssh without one), `agentctl` looks in each of those folders, and `/run/user/<uid>`, before it says the service isn't running; it takes only a socket of yours there |
| MCP clients (an orchestrating agent such as Claude Code), [mcp.md](mcp.md) | `POST /mcp` on `127.0.0.1:7340` (Streamable HTTP), or `agentctl mcp` (stdio) through the unix socket (`POST /local/mcp`) | an **MCP token** (`Authorization: Bearer adk_…`) on both: made in Settings, MCP, kept only as a SHA-256 hash; scope view, act or admin |
| ESP32 boards (Deck Link) | USB serial, see [link/protocol.md](link/protocol.md) | approved once per board (at once when plugged into a registered USB port, unless turned off); scope view, act or admin |
| ESP32 boards over Bluetooth | Bluetooth LE: the same Deck Link frames as a byte stream through the Deck Link GATT service, run by a small helper next to `agentctl` (`deck-ble` on macOS, [clients/ble](../clients/ble/README.md)) | added by you (`agentctl bluetooth add`), paired with the 6-digit passkey shown on the board's own screen and bonded; then the same device, scope and audit log as on USB |
| ESP32 boards on Wi-Fi | `GET /v1/link` with `Upgrade: deck-link` on the network listener (`:7341`, TLS 1.3): the connection becomes a Deck Link stream ([pairing and Wi-Fi](link/protocol.md#pairing-and-wi-fi)) | the board's client certificate, issued over USB to an approved board; the same device, scope and audit log as on USB |

Bluetooth is a third way for a board to reach the deck, beside USB and Wi-Fi, with the same device,
scope, audit and revocation model: a board on it is a device you approved, never one approved on
sight ([Boards over Bluetooth](#devices-and-security)).

Every listener serves the same `/v1` API. Nothing listens on the network without TLS and a device certificate.
The MCP endpoint is served only on the loopback dashboard (`POST /mcp`) and the unix socket (`POST
/local/mcp`), never on the network, and needs an MCP token on both: each tool call runs the `/v1` API
through the same scope check and audit log as a paired device, as `mcp:<token name>` ([mcp.md](mcp.md)).
The management API (`/admin/v1`, [below](#management-api-adminv1)) is served only on the unix socket and the
loopback dashboard, never on the network.
The loopback listener rejects any `Host` other than `127.0.0.1:7340`/`localhost:7340`, any
mutating request whose `Origin` is not that host, and any read that names another `Origin`.

### The dashboard's session

A browser sends a cookie for `127.0.0.1` to every port of `127.0.0.1`, whatever its name or flags. So
another program listening on this computer (a dev server, a container's forwarded port) sees the
dashboard's cookie as soon as the browser opens a page of it, and could send it back with any `Host`
and `Origin` it likes. The cookie alone therefore opens nothing. A session has two halves, made by
one login:

- **the cookie**, `agentsterm_session_<port>` (`agentsterm_session_7340`): `HttpOnly`,
  `SameSite=Strict`, `Path=/`, no `Domain`. The port in the name keeps two decks on one computer
  apart. It isn't a `__Host-` cookie: those must be `Secure`, which Safari (and so the macOS app's
  Settings window) doesn't keep from plain HTTP, and the prefix doesn't separate ports either.
- **the page key**, which the login page keeps in `localStorage` and the dashboard's scripts send in
  the `X-Deck-Key` header with every `/v1` and `/admin/v1` request. `localStorage` belongs to one
  origin, port included, so no other port's page or server ever gets it.

Another port can't read the cookie's value out of a page, but it can set a cookie of the same name
for `127.0.0.1`, with a longer `Path` so that the browser sends it first. Such a cookie opens nothing
and locks nobody out: the service looks at every cookie of that name a request carries and takes the
one that opens a live session.

Both are random (256 bits each), and the service keeps only their SHA-256 hashes, in
`web-sessions.json` in the data folder (0600), so a restart doesn't log you out. A file that can't
be read ends every session.

| Method | Path | Body | What it does |
|---|---|---|---|
| GET | `/login?code=&next=` | – | the login page. It sets nothing itself: its script sends the code on |
| POST | `/session` | `{"code", "next"}` | a login: trades the one-time code (60 seconds, `POST /local/login-code` on the unix socket) for a new session. The cookie is in the answer's headers, the rest in its body: `{"key", "next"}`, `next` always a path on the dashboard. The session the browser had before ends. `401` with `{"error", "next"}` for a code that is used, old or wrong |
| POST | `/session/ticket` | – | `{"ticket"}`: a one-time pass, good for 30 seconds, for one `GET` of this session without the header. The event streams use it (`/v1/events?ticket=` and `/admin/v1/events?ticket=`, these two paths only), as a browser opens an `EventSource` without the page's headers |
| POST | `/session/logout` | – | ends this session and takes the cookie away; `204` |
| POST | `/session/end-all` | – | ends every session, this one too; `{"ended": n}` |

These routes are the dashboard's own: they aren't part of `/v1`, and no other listener has them. Each
is a `POST` from the dashboard's own `Origin`; all but the login need the session (cookie and key).
`agentctl web --end-sessions` ends every session from a terminal (`POST /local/web-sessions/end` on
the unix socket, `{"ended": n}`).

**How long a session lasts.** It ends 7 days after its last request, and 30 days after its login
whatever its use. Each request moves the 7 days on; the cookie is sent again once a day so it lasts
as long. Each login is a session of its own, with new values (`agentctl web` and the app's Settings window
make one each time they open), and it takes the place of the one that browser had. At most 20 are
kept: one more ends the one used longest ago. The one
secret that every browser shared in earlier versions (`web-session` in the data folder) is deleted
at start and opens nothing.

**What this doesn't cover.** A program that runs as you can read the unix socket and ask for a login
code; it doesn't need the browser's session. The session keeps out other users' programs, containers
and pages of other local servers, which can listen on `127.0.0.1` but can't read your files.
Every answer on the unix socket carries the service's version in an `Agents-Deck-Version` header.
`agentctl` compares it with its own and, once per command, says on stderr when they differ and which
side to update (not for `hook`, `statusline`, `mcp` and completion, which other programs run).

**`config.json` has one writer.** While the service runs, it alone writes `config.json`: the settings
page, hats, accounts, ports and the CPU guard edit it under one lock, each on the file as it is at that
moment. Top-level keys it doesn't know are kept (by value: the keys come back sorted, and numbers
above 2^53 lose precision); an unknown field inside a section it knows, such as an account or a port,
is dropped when that section is edited. `agentctl set`, `agentctl link add` and `rm`, and
`agentctl account add`, `default` and `rm` send their edit to the service on the unix socket
(`POST /local/config` with `{"op", …}`, answered `{"message"}` or `400`). Each edit, made or refused,
gets a line in the audit log as `config <op>` (`config set`, `config link-add`, `config account-rm`
and so on), with the port, the account name, or the setting (and its value, once the edit is made);
never an account's folder. A body that isn't JSON is refused (`400`) without a line. Only while the
service is stopped, or older than this route, does the CLI write the file itself. A demo deck
(`agentctl serve --demo`) refuses these edits (`400`): it never writes the data folder's
`config.json`. A broken `config.json` (see "A broken `config.json` never opens more" below) is never
written over: every edit is refused until you fix the file and restart.

## Endpoints

| method | path | body | result |
|---|---|---|---|
| GET | `/v1/state` | – | `State` |
| GET | `/v1/events` | – | Server-Sent Events, see below |
| POST | `/v1/agents/{id}/answer` | `{"promptId": "...", "key": "1"}` | `204`; `409` if `promptId` is no longer the agent's current prompt, or another action (a prompt being typed, a restart) held the agent until the wait gave up (10 s from a board, Telegram, another machine or MCP); `400` if `key` is not one of its options |
| POST | `/v1/agents/{id}/prompt` | `{"text": "fix the failing test", "mode": "now"}`; `mode` `now` (default), `interrupt`, `queue` or `type`; with `queue`, `"position": "back"` (default) or `"front"` | `204`: types the text into the agent's session and presses Enter, as if you typed it there. Text: 1 to 4000 bytes of UTF-8, newlines and tabs but no other control characters; it goes in as one paste (bracketed, when the program asks for that), so its newlines don't submit it early. Works for agents the deck started (tmux) and agents in herdr, cmux or Orca. `now`: `409` while the agent works on a turn, waits on a question (answer it instead), is still starting or has exited, and while a prompt sent to it just before (`now` or `queue`) is still waiting to start its turn (send with `queue` to have yours go after it). `interrupt` (or the older `"interrupt": true`): a working or asking agent gets Esc first; text typed ahead with `type` that Claude Code hasn't read yet still goes first (Claude Code sends it as the next turn, and this prompt waits for that turn). `queue`: `200` `{"status": "sent"}` when the agent is idle, nothing is queued for it and no prompt sent to it just before is still waiting to start its turn (typed in at once), else `202` `{"status": "queued", "id": "q3k9x2a", "position": 2}`: kept (also when typing it in at once fails, because tmux doesn't answer, say: the queue tries again after 30 s), and typed in once the agent's turn ends (status `idle`), one queued prompt per turn, next first (after a prompt that started no turn in a Claude agent, or in a tool whose turns the deck can't see, the next one goes after 1 minute); `front` puts it before the prompts queued earlier. An agent waiting on a question or permission holds its queue: nothing is answered for you, and the queue goes on after the turn your answer finishes. While the computer is busy, the CPU guard holds every queue (`cpu` in `GET /admin/v1/system`); a prompt to an idle agent with nothing queued still goes in at once, unless it comes from an MCP client (`mcp:<token>`): that one waits in the queue too. At most 20 queued per agent (`409` beyond); kept across restarts (`prompt-queue.json`); `409` for an agent that has exited. `type`: `204`, typed in now even while the agent works, so the tool's own queue holds it, as when you type ahead in its chat (Claude Code reads it at its next step, during the current turn); the deck's queue doesn't list it. `409` while the agent waits on a question (the text would answer it), is starting or has exited. Agents the deck can't see the status of (Codex, Gemini or a shell started here) take it at any time, in every mode. `422` for a session started by hand in another terminal or in the Codex app: nothing can type into another app's terminal. `409` when another action held the agent past the wait (10 s from a board, Telegram, another machine or MCP), in every mode but `queue`, where only a prompt that would go in at once waits for the agent: one that is kept is queued at once, whatever holds the agent. `404` unknown agent |
| GET | `/v1/agents/{id}/queue` | – | `200` `{"queue": [{"id", "text", "by", "queuedAt"}]}`: the prompts queued for the agent, next first; `by` is who queued it (`mcp:<token>`, or `mcp:<token>/<agent id>` when the deck could tell which agent sent it over `agentctl mcp` ([mcp.md](mcp.md#which-agent-sent-a-call)), a device's name, `web` or `local`). `404` unknown agent |
| GET | `/v1/agents/{id}/result` | – | `200` `{"agent", "machine", "folder", "git", "branch", "head", "changed": [{"path", "status"}], "more", "answer", "answerAt", "links"}`: what the agent left, read on the machine it runs on: its folder's branch, last commit and the files changed against it (paths inside its folder; `status` is `modified`, `added`, `deleted`, `renamed` or `untracked`; at most 200, `more` counts the rest), and its last answer with the links in it. `git` false: the folder isn't in a git repository. `404` unknown agent or its folder is gone. View scope. See [An agent's results](#an-agents-results). Web only: boards show how many links there are (`results`) |
| GET | `/v1/agents/{id}/result/diff` | – | `200` `{"diff", "cut"}`: the folder's changes against its last commit (`git diff HEAD`, inside its folder only; new files that were never added aren't in it), cut at 1 MB (`cut` true). `409` the folder isn't in a git repository. Act scope: a diff holds the code itself. Web only: boards can't show a diff |
| GET | `/v1/agents/{id}/result/file` | `?path=docs/report.html` | `200` `{"path", "size", "data"}`: one file from the agent's folder, `data` in base64, at most 8 MB, to copy to the machine you are on. `path` is relative to the folder; `..`, an absolute path, a link that leads out of the folder and files that may hold secrets (`.env`, keys, `.git/`, `.ssh/`) are refused with `400`. `404` no such file, `409` over 8 MB. Act scope. Web only: boards can't keep a file |
| POST | `/v1/agents/{id}/queue/{qid}/cancel` | – | `204`: takes a queued prompt back before it is typed in. `404` when it was sent or cancelled already |
| POST | `/v1/agents/{id}/focus` | – | `204` — brings the agent's terminal to the front on the Mac (iTerm tab / overlay) |
| POST | `/v1/agents/{id}/interrupt` | – | `204` — sends Esc to the agent (stops the current turn); `409` when another action (a prompt being typed, a restart) held the agent until the wait gave up (10 s from a board, Telegram, another machine or MCP) |
| POST | `/v1/agents/{id}/dismiss` | – | `204` — stops the agent if still running and removes it from the fleet; `409` when another action held the agent past the wait (10 s from a board, Telegram, another machine or MCP) |
| POST | `/v1/agents/{id}/move` | `{"slot": 9}` | `204` — puts the agent at board position 0..255; free positions are fine (the board can have gaps), and an agent already there swaps into the mover's old position. Used by drag-and-drop on the web and the panel |
| POST | `/v1/agents/{id}/attention` | `{"slot": 3}` | `204`: moves the agent to spot 1..16 of the ["Needs you" grid](#the-needs-you-grid); an agent already there swaps into the mover's old spot (or waits for a spot, when the mover had none). The new spot is also the one it gets back when it returns. `409` when the agent isn't on the grid. Used by drag-and-drop on the web's "Needs you" screen |
| GET | `/v1/live` | – | `200` `{"sessions": [{"sessionId", "title", "cwd", "folder", "started", "onBoard", "background"}]}` — active Claude sessions on this machine that agentctl didn't start: in terminals, or in the background (`claude --bg`, the Claude desktop app) |
| POST | `/v1/agents/{id}/hat` | `{"shape": "cap", "color": "teal"}` (`color` optional), `{"shape": "none"}`, or `{"auto": true}` | `204` — picks the hat of the agent's working folder (every agent working there wears it), or back to the automatic one; stored in `config.json` `"hats"` |
| GET | `/v1/hats` | – | `200` `{"shapes": […], "colors": […], "overrides": {"<folder>": {"shape", "color"}}}` |
| POST | `/v1/hats` | `{"folder": "/Users/sam/dev/app", "shape", "color"}` or `{"folder", "auto": true}` | `204` — the same, by folder |
| POST | `/v1/live/{session}/add` | `{"slot": 9}` (optional) | `204` — puts that session on the deck, watched (`external: true`, `tool: "claude"`): status, context, cost and subagents from its transcript; answer, interrupt and resume return an error; dismiss takes it off the deck. It stays added: it comes back whenever it runs |
| POST | `/v1/restore` | `{"ids": ["k3f9a2"]}` (optional) | `200` `{"results": [{"id", "title", "action": "resumed\|relaunched\|removed\|failed", "error"}]}`: brings back the listed agents with `lost: true`, or every one of this machine's when `ids` is missing or empty: Claude agents on their own conversation, other tools fresh in their folder, each in its old slot. A listed id that isn't lost comes back `failed` with the reason. Another machine's agent (`<id>@<tag>`) is brought back there, by that machine (see [Machines](#machines-multi-node)); while it is out of reach the agent comes back `failed`, saying so, and nothing is kept for later. A body over 16 KB is refused with `400` and restores nothing, from a board too |
| POST | `/v1/agents` | `{"folder": "/work/shop"}` or `{"project": "harbor"}`; optional `"folder"` (with a project: one of its folders), `"tool"` (`claude`, `codex` or `shell`), `"account"`, `"title"`, `"prompt"`, `"machine"` | `202` `{"id", "tool", "folder", "project", "prompted", "machine", "why"}`: starts an agent, in a folder (a full path on the machine it runs on) or in a project's folder with the project's tool and account unless the body picks others, and sends `prompt` once it is ready (`prompted`: one will be sent; as a project start from Home sends it: kept in the agent's queue meanwhile, so a deck restart doesn't lose it). `machine` (a machine's name or its agents' tag) starts it on another machine of the workspace. Without it, a project's agent starts where the workspace's placement rules say (see "Where new agents start"), and `why` says why in a sentence ("tag ios of harbor goes to the laptop"). An agent on another machine: the answer names the machine, and `id` is `<id>@<tag>`. `400` for no folder or project, a folder that isn't a full path, a bad tool or prompt, and a project with no folder on the machine asked for (naming the machines that have one); `404` for a machine the workspace doesn't have; `503` while the machine is out of reach (also when every machine with the project's folder is), saying since when: a start never waits for a machine, nothing is kept for later; `501` where agents can't be started (demo). Admin scope. A body over 16 KB is refused with `400` |
| POST | `/v1/stash` | `{"all": true}`, `{"ids": ["k3f9a2", …]}` or `{"ids": []}` | `204`: the magic trick ([features](features.md#magic-trick)), from its receiver: take the agents the giver shows (`all`, at most 16) or these, or give them back (`[]`; this computer, on the unix socket, may give them back too, whatever a device is called). While taken, the giver leaves them out of its state; every other screen is unchanged. Given back by itself 30 s after the receiver goes quiet (it repeats itself every 5 s). `409` when the trick is off, `403` from a device that isn't its receiver |
| POST | `/v1/magic/view` | `{"ids": ["k3f9a2", …]}` | `204`: from the magic trick's giver, the agents it shows now, in order (at most 16): what the next take takes. From anyone else it is ignored |
| POST | `/v1/order` | `{"ids": ["k3f9a2", "h0m3l4", …]}` | `204` — compacts: puts those agents in slots 0..n-1 in that order (others keep their order after them) |
| POST | `/v1/agents/{id}/resume` | – | `204` — restarts an exited Claude agent (`resumable: true`) on its previous conversation, same slot; `409` when another action held the agent past the wait (10 s from a board, Telegram, another machine or MCP) |
| POST | `/v1/agents/{id}/pet/hatch` | – | `204`: hatches the agent's pet egg that is ready (`pet.ready`), once someone has seen it: the web does this when you open the agent or its pet. It gets its name, level and mystery hat, and every screen sees it. `409` when the egg isn't ready, has hatched already, or Agent pets is off; `404` unknown agent |
| GET | `/v1/accounts` | – | `200` `{"accounts": [{"name": "work", "color": "yellow", "default": true}]}` — the Claude accounts agents can run in (`config.json` `"accounts"`); empty while only one is set up |
| GET | `/v1/machines` | – | `200` `{"machines": [{"name": "attic", "reachable": true, "rttMs": 38, "version": "0.6.0", "waiting": 0, "color": 0}]}`: the other machines of a multi-node workspace ([Machines](#machines-multi-node)); `color` is the machine's colour, 0 to 7 (see "Colours" under Machines); one that can't be reached has `"reachable": false` and `"awaySince"` (and `"oneWay": true` when it reaches this machine but this machine can't reach it), and screens call it "out of reach". `waiting` is how many calls wait in this machine's outbox for it. Empty without a workspace. `/v1/events` sends `event: machines` with the same body when one changes |
| GET | `/v1/links` | – | `200` `{"links": [["k3f9a2", "m7q2xd"]]}`: the links between agents, the agent map's lines ([Links between agents](#links-between-agents)). A link is a pair of ids, the smaller first, with no direction: the map draws it from the tile higher on the map. Empty when there are none |
| PUT | `/v1/links/{a}/{b}` | – | `204`: links agents `a` and `b` (either order; `204` too when they were linked already). `400` for the same id twice or an id that isn't shaped like one, `404` when either isn't on the deck, `403` when the caller may not ([who may change what](#links-between-agents)), `409` at 2000 links. Admin scope. Web only: boards read the links (`GetLinks`) and don't change them |
| DELETE | `/v1/links/{a}/{b}` | – | `204`: removes the link. `404` when they aren't linked, `403` when the caller may not. Admin scope. Web only |
| GET | `/v1/map` | – | `200` `{"zoom": 1, "center": {"x", "y"}, "nodes": [{"id", "x", "y"}], "lines": [["k3f9a2", "m7q2xd"]], "traffic": [{"from", "to", "count1h", "last"}]}`: the [agent map](#the-agent-map) of the agents the caller sees: each tile's top-left corner in map units (a tile is 120 square), a line per link between two of them, and the traffic pairs. A read never changes anything: an agent gets its spot when it joins the deck, and one that just joined shows where it will go. Web only: boards don't draw the map |
| PUT | `/v1/map/positions` | `{"nodes": {"k3f9a2": {"x": 228, "y": -36}}}`, `{"zoom": 0.8, "center": {"x", "y"}}`, `{"arrange": true}` or `{"arrange": true, "all": true}`, any of them together | `204`: tiles dragged to new spots (on the grid, kept where you put them), where the map opens, or Tidy up (`arrange`: every tile nobody dragged goes back in order by project; with `all`, every tile). `400` for a spot more than 1,000,000 from the centre, a zoom outside 0.125 to 8 or more than 1000 tiles at once. Act scope. Web only |
| PUT | `/v1/agents/{id}/rank` | `{"rank": 70}` | `204`: sets the agent's rank, 0 to 100. It stays while the agent is stopped and goes when it is removed. `400` out of range, `403` when the caller may not, `404` unknown agent. Admin scope. Web only: boards show each agent's rank and don't change it |
| PUT | `/v1/agents/{id}/project` | `{"project": "checkout"}` | `204`: sets the agent's project (its id or name, any case), whatever its folder; `""` is no project, `null` goes back to the project of its folder. `400` for an unknown project, `403` when the caller may not, `404` unknown agent. Admin scope. Web only: boards show each agent's project and don't change it |
| POST | `/v1/agents/{id}/handoff` | `{"account": "personal"}` | `200` `{"id": "k3f9a2"}` — continues a Claude session in another account, for when one runs out of usage: its transcript is copied into that account's folder and Claude resumes it there. An agent the deck started stops and comes back in the same slot (same `id`); a watched session keeps running in its own terminal and the copy starts as a new agent (its `id`) |
| GET | `/v1/firmware/{board}/{version}` | – | `200` the app image (`application/octet-stream`, `ETag` and `X-Firmware-SHA256` its SHA-256); `206` for a `Range` request. **Network listener only, Deck Link boards only**: the board's certificate must belong to a board whose type runs that board's firmware (`403` otherwise), `503` while the service has no firmware catalog, `404` for a version it doesn't have. Every request is audited. A board fetches it after the deck's `FirmwareOffer` ([link/protocol.md](link/protocol.md#firmware-updates-over-wi-fi)); it is board management, not a command, so it has no Deck Link command of its own |

Every row has a Deck Link command ([link/protocol.md](link/protocol.md)), except the rows marked
**Web only**: links, ranks, projects and the agent map are changed on the web API (and the MCP
tools, which call it) only. Boards read the links and each agent's rank and project, and don't draw
the map. `GET /v1/events` is Deck Link's `Subscribe`, and a board gets its firmware file after the
deck's `FirmwareOffer`. A test checks this table against Deck Link, for every method.

Errors are `{"error": "message"}` with a 4xx/5xx status.

### `/v1/events`

`text/event-stream`. On connect the server sends one `state` event, then another `state`
event after every change (debounced ~150 ms), and a `: ping` comment every 15 s.
It also sends `event: machines` when a machine's state changes (multi-node),
`event: traffic` for each call aimed at an agent (see [Traffic](#traffic)), and `event: map` with
the body of `GET /v1/map` when the links or the map's positions change (an agent that joins the
deck gets its spot then).

```
event: traffic
data: {"from": "m7q2xd", "to": "p4n8sa", "at": "2026-12-04T10:02:11Z"}

```

Clients reconnect with backoff (1 s → 10 s) and treat >40 s without bytes as dead.

```
event: state
data: {...State...}

```

The full state is small (≤ a few KB per agent), so there are no deltas.

### Traffic

The deck keeps who sent a call to which agent, for the agent map's comets. It never keeps the text
of anything: no prompt, answer, message or tool argument, only the two ends and the time.

- **What counts:** a prompt (`/v1/agents/{id}/prompt`, queued or not), an answer, an interrupt, a
  queued prompt taken back, a start (MCP `start_agent`, `agentctl new`) and a restart (MCP
  `restart_agent`, `/admin/v1/agents/{id}/restart`). Only calls that succeed count; reads never do.
- **Messages between Claude sessions** (Claude Code's own messages from one session to another)
  count too. They travel over the sessions' own sockets, so the deck reads them from the receiving
  agent's transcript: who sent it and when, never what it said. The sender is the agent whose Claude
  process has the socket's number, else the only agent titled exactly as the sending session, else
  `unknown`. The deck counts each message once, by its id, and only messages written while the
  service runs (re-reading a transcript counts nothing again). It reads only Claude Code's exact
  format: a message it can't read is not counted. `countMessages` in `/admin/v1/settings` turns this
  off (default on).
- **Sender** (`from`): the agent that sent it (an MCP call over `agentctl mcp`, matched by the agent's
  id or its Claude session, see [mcp.md](mcp.md#which-agent-sent-a-call)), `unknown` for an MCP call
  neither matches (and every call over the HTTP transport), a device's name, `web` or `local`. A call another machine forwarded is counted there, not again here.
- **Live:** `event: traffic` on `/v1/events`, `{"from", "to", "at"}`.
- **In memory only:** per pair, the count of the last hour (at most 500) and the latest time, for 24
  hours after the pair's latest call; at most 2000 pairs, and past that the pair heard from longest
  ago goes. Nothing about traffic is written to disk, messages between sessions included (the ids of
  messages already counted are kept in memory too), and a restart starts it empty.

### Links between agents

The agent map draws a line for each link between two agents. A link has no direction and no type:
the page draws it from the tile higher on the map down to the other (side to side for two level
tiles), whatever the ranks. Rank orders the hierarchy (`get_hierarchy`) and who may change what.

- **Stored** on the workspace's shared feed (`feed.db`, see [Machines](#machines-multi-node), "The
  shared feed"), so every machine of a workspace has the same links, and two machines changing them
  at once keep both changes. Each link once, the smaller id first, at most 2000, never an agent with
  itself. Removing an agent removes its links; a stopped agent keeps them. Demo mode keeps them in
  memory; a deck whose feed can't be opened keeps them in `links.json` in the data folder (mode
  0600): `{"version": 1, "links": [["k3f9a2", "m7q2xd"]]}`.
- **Rank** is on each agent, 0 to 100; every agent is 50 until it is set.
- **Who may change what** (links, ranks and projects; admin scope on every transport):
  - the dashboard, `agentctl` and devices change anything;
  - an agent calling over MCP changes the links, rank and project of agents ranked below it, and
    ranks them below itself. For itself, it may lower its own rank, set its own project and link
    itself with any agent;
  - an MCP call the deck can't match to an agent ([mcp.md](mcp.md#which-agent-sent-a-call)) changes
    nothing: `403`.
  - These limits bind MCP calls only. `agentctl` run from a shell edits like the dashboard.
  - The rule is advisory: it keeps agents from tripping over each other, and is not a security check.
    The sender is what the call says ([mcp.md](mcp.md#which-agent-sent-a-call)), so a process holding
    a token can name another agent. The token's scope is the boundary.
- **Deck Link:** boards read the links (`GetLinks`, the first 16) and each agent's rank; changing
  them is on the web API only. An agent on another machine comes with its id and its machine tag
  apart (`a` and `a_tag`), as in `Agent`.

### An agent's results

What an agent left can be read from any machine of the workspace, and from the CLI
(`agentctl result`), MCP (`get_result`) and the API above:

- **Links.** The https links in an agent's last answer (a report, a page it published) are its
  `results` (at most 4), on its tile everywhere, other machines' agents included. A link with a user
  or password in it, or one a redaction would change, is left out.
- **Summary.** Its folder's branch, last commit and changed files, with its last answer.
- **Diff.** The folder's changes against its last commit, cut at 1 MB.
- **A file.** One file from its folder, copied to the machine you are on, at most 8 MB.

Moving the work itself between machines is git's job: push the branch on the agent's machine and
pull it on yours. The diff and files are for reading and quick copies.

Each read runs on the agent's own machine, over the machines' TLS link (POST `/node/v1/results`),
never through the outbox: a machine out of reach answers `503`. That machine:

- gives who asked no more than their scope where they asked and no more than it lets the asking
  machine do (the lower of the two), and checks it like any other caller's: the summary needs
  view, the diff and a file need act;
- reads only inside the agent's folder: a path with `..` or one that starts with `/` is refused, a
  link is followed only while it stays inside the folder, only regular files are read, and files
  that may hold secrets are refused, links to them too, in any case (`.GIT/config` too):
  anything in `.git`, `.ssh`, `.gnupg` or `.aws`, names starting with `.env`, `.netrc`, `.npmrc`,
  `.pypirc`, SSH keys, and `.pem`, `.key`, `.p12`, `.pfx`, `.keystore` and `.jks` files;
- reads no files and no diff when the agent's folder is your home folder, a folder above it, or
  the disk's root (`409`);
- runs git on a private git folder of its own, made for each read and removed after it: a config
  with only a few plain keys copied from the repository's (its format, file mode, symlinks, case,
  line endings), the repository's objects read where they are (they must be inside its folder; a
  repository with alternates of its own answers `409`), a copy of its index, and HEAD as the commit
  id it named. So no filter, diff driver, fsmonitor, hook, pager, helper, remote or include of the
  repository's is there to run, even if the repository changes its `.git` during the read. git
  runs with no system or global config, an empty home, no lazy fetch and no protocol allowed, and
  takes no attributes from the folder (`--attr-source` with the empty tree). That needs git 2.44
  or later; with an older git the summary and diff answer `409`. A repository whose index or diff
  names a path outside its folder (a `..`, `.` or `.git` part, an absolute path or drive letter, and on Windows a
  backslash; elsewhere a backslash is part of a name) answers
  `409` too, saying the repository lists a file outside its folder. Only the diff's file headers are
  read for that, with names as git writes them (quoted or not); a changed line that looks like a
  header, such as a removed `-- comment`, is content. Submodules are left out and no
  lock is taken, so a read runs nothing of the repository's and changes nothing;
- leaves files that may hold secrets out of the diff, and replaces any part of it that still
  names one with "not shown: may hold a secret";
- never sends the read on to a third machine;
- writes each diff and file read, and each summary another machine asked for, to its audit log,
  with who asked.

The machine that asked takes out control characters from everything it shows, so text from another
machine can't drive a terminal, and caps each part again.

### The agent map

The map tab shows every agent as a tile on one canvas, with a line for each link and a comet for
each message between two agents. The server keeps where the tiles sit; the page draws the lines.

- **Stored** on the workspace's shared feed, a spot per tile (`{"x", "y", "hand", "laid", "project"}`),
  so every machine of a workspace draws the same tiles; the same tile dragged on two machines ends
  where the later drag put it. `hand`: you dragged it there. `laid`: Tidy up laid it out. `project`:
  the agent's project (lower case) when its tile was placed. A spot the map placed by itself never
  replaces one dragged or laid out, on any machine and whenever it was placed; between two the map
  placed, the agent's own machine wins. Where the map opens (`{"zoom", "center"}`) is each
  machine's own, in `map-view.json` in its data folder. Demo mode keeps them in
  memory; a deck whose feed can't be opened keeps them in `positions.json` in the data folder (mode
  0600, `{"version": 1, "zoom", "center", "agents": {"k3f9a2": {…}}}`; a broken file is kept as
  `positions.json.bad-<unix time>` and the map starts again).
- **The first time**, every agent is laid out by project: a cluster per project, up to four
  columns, in project name order, then the agents with no project.
- **After that, the deck only adds**: an agent that joins the deck gets the free cell nearest its
  project's tiles (past the right end of the map for the first of its project), saved then, and
  open maps get `event: map`. A tile moves by itself only when its agent's project changes: it goes
  next to its new project. A tile you dragged never moves by itself: only another drag (or Re-arrange
  all) moves it. One laid out by Tidy up stays where it is while its agent shows no project (at
  start, before the project list is read, or after its project was removed). The map starts placing
  once the shared feed's projects are read. When a deck brings its old `positions.json` onto the feed,
  it brings only its own agents' tiles: each machine brings in its own. A start after a build that
  replaced dragged tiles puts them back from `positions.json` once, for this machine's agents the
  file has dragged: a tile the feed has with no project and not by hand, written after the import,
  where the file has it in a project (a build placed the map before it read the projects), and a
  tile another machine wrote, not by hand and not laid out, whatever its project (before tiles were
  ranked, another machine's map placing them later replaced them everywhere). A tile removed, dragged
  or laid out since stays as it is (`handRestored` and `handRepaired` in `feed-import.json`). Reading the map (`GET /v1/map`) never writes
  anything. An agent's spot goes when the agent is removed from the deck. Links and ranks
  never move a tile.
- **Tidy up** puts every tile you didn't drag back in order; **Re-arrange all** moves every tile.
  Both move only the tiles of the agents the deck lists: a tile of another machine's agent this deck
  doesn't list yet stays where it is, and only an agent's own machine removes its tile.
- **From the older map** (a deck without the shared feed): when `positions.json` doesn't exist yet, the `Desk` view of
  `map-views.json` comes in once, every tile where it was, and each takes its agent's project then.
  `map-views.json` itself is left as it is.

## Types

```jsonc
// State
{
  "server": { "name": "workstation", "version": "0.1.0", "time": "2026-10-08T01:02:03Z" },
  "agents": [ /* Agent, ordered by slot */ ],
  "limits": [ /* Limits, see "Usage limits"; omitted until a tool has reported */ ],
  "notices": [ /* Notice, see "Notices"; omitted when nothing needs you */ ]
}

// Agent
{
  "id": "k3f9a2",                 // stable, [a-z0-9]{6}
  "slot": 0,                      // 0-based board position, stable for the agent's life; gaps allowed
  "attentionSlot": 3,             // its spot on the "Needs you" grid, 1..16 (4×4, by rows); 0 when it isn't there
  "title": "checkout-api",          // user-facing name (folder name by default)
  "aiTitle": "Fix refresh token race", // Claude's own session title, may be ""
  "tool": "claude",               // claude | codex | gemini | shell
  "status": "running",            // starting | running | waiting | idle | error | exited
  "statusSince": "2026-10-08T00:51:00Z",
  "cwd": "/Users/x/dev/checkout-api",
  "folder": "checkout-api",
  "branch": "main",               // may be ""
  "model": "claude-opus-5-5",     // may be ""
  "modelLabel": "opus 5.5",       // short display form
  "activity": { "tool": "Edit", "detail": "src/auth/session.ts" }, // or null; only while running. Besides
                                  // Claude's tools: "Compact" while compacting, "Task" for subagents at work
  "lastPrompt": "fix the refresh-token race in session.ts …",      // truncated to 1000 chars (boards: 160);
                                  // secrets redacted (see "Secrets in prompts"); a Telegram prompt
                                  // ("[Telegram] …") names its files only by name here ("file: payments-1105.log"),
                                  // never the local path the agent itself was given
  "lastAnswer": "Fixed the race: the token check now runs after login …", // its reply that ended its latest
                                  // finished turn, as plain text (Markdown marks taken out, one line), truncated to
                                  // 1000 chars (boards: 160); "" until it has finished a turn with text. Claude: the
                                  // text after the turn's last tool call in its transcript; Codex: the turn's final
                                  // message. An interrupted turn keeps the answer before it. Clients show it in place
                                  // of lastPrompt once the agent is idle or has exited
  "lastAnswerAt": "2026-10-08T00:48:10Z", // omitted until there is an answer: when it gave it
  "results": ["https://example.com/report"], // omitted when none: the https links that answer gave (a report,
                                  // a page it published), at most 4, each at most 512 bytes; a link with a
                                  // user or password, or one a redaction would change, is left out. Boards
                                  // get how many. See "An agent's results"
  "machine": "studio",            // multi-node: the machine it runs on; omitted without other machines
  "machineTag": "s",              // another machine's agent only: its id here is "k3f9a2@s" (see Machines)
  "reachable": true,              // false: its machine is out of reach, this is its last known state (show it grey);
                                  // always true for this machine's own agents
  "machineColor": 1,              // multi-node: its machine's colour, 0 to 7 (see "Colours" under Machines);
                                  // omitted when 0, and always without other machines
  "stuck": false,                 // working or waiting with no status change for "stuck after" (30 min by
                                  // default; stuckAfterMinutes in /admin/v1/settings). Never for a tool whose
                                  // turns the deck can't see (Codex or a shell it started in tmux: "running"
                                  // until it exits). Another machine's agent comes with its own machine's answer
  "rank": 50,                     // 0 to 100, 50 until it is set (PUT /v1/agents/{id}/rank): the hierarchy
                                  // and who may change what; see Links between agents
  "waiting": null,                // Prompt, only when status == "waiting"
  "error": null,                  // { "message": "api 529 overloaded" } only when status == "error"
  "tokens": { "input": 1200, "output": 84000, "cacheRead": 3100000, "cacheWrite": 210000 },
  "context": { "used": 410000, "window": 1000000 }, // used = last request's prompt size
  "costUsd": 4.12,                // estimate from public list prices
  "turns": 27,                    // user prompts in this session
  "focused": false,               // true when its terminal is the front iTerm tab on the Mac
  "attached": true,               // a terminal is currently showing it
  "resumable": false,             // exited Claude agent that /resume can bring back
  "lost": false,                  // omitted when false: ended with the tmux server (crash, reboot), not by itself; POST /v1/restore brings it back
  "unseen": false,                // finished a turn nobody has looked at yet ("hungry"); cleared when its terminal is focused or it gets a new prompt
  "external": false,              // mirrored from another app (a Codex app thread): focus opens it there, dismiss hides it; answer/interrupt/resume return an error
  "app": "orca",                  // omitted for agentctl's own: the app an external agent runs in: "orca" (the Orca app), "herdr" or "cmux";
                                  // focus switches to its terminal there, answer and interrupt work; dismiss hides it until it's active
  "hat": { "shape": "propeller", "color": "blue", "auto": true }, // omitted when none: the pixel hat for its working folder;
                                  // shape: hard hat, cap, beanie, helmet, wizard, beret, chef, crown, headphones,
                                  // propeller, top hat, cowboy, bandana · color: teal, blue, yellow, green, purple,
                                  // pink, sky, ink · auto: picked by FNV-1a of the folder (shape = h mod 13,
                                  // colour = (h >> 8) mod 8), false when chosen by hand
  "account": { "name": "work", "color": "yellow" }, // omitted while only one Claude account is set up:
                                  // the account (Claude config folder) the session runs in; color is a hat colour
  "project": { "id": "p3f9a2c1d", "name": "checkout" }, // omitted when none: the project whose folder holds
                                  // its working folder (the folder itself or anything inside it, a worktree
                                  // too, by whole path segments); when folders of several projects hold it,
                                  // the deepest wins (~/dev/app/ios beats ~/dev/app). See /admin/v1/projects.
                                  // Once set with PUT /v1/agents/{id}/project, that project (or none), whatever
                                  // the folder; projectFolder is omitted then
  "projectFolder": "/Users/x/dev/checkout-api", // omitted when none: the project folder it matched, in full
  "queued": 0,                    // prompts waiting to be typed in once its turn ends (POST /v1/agents/{id}/prompt, "mode": "queue")
  "slowed": false,                // in background mode while the computer is busy (the CPU guard, macOS only):
                                  // efficiency cores and slower disk; Full speed undoes it (/admin/v1/cpu/full-speed/{id})
  "slowedByYou": false,           // slowed with Slow it (/admin/v1/cpu/slow/{id}), not by the guard's own pick
  "cpu": 34.5,                    // omitted unless the computer is busy: percent of the whole computer (100: every core)
                                  // used by every process on its terminal, from the guard's last look (every 30 s).
                                  // Only agents whose terminal the deck knows (see /admin/v1/cpu)
  "pet": {                        // omitted while Agent pets is off (it is on by default; Settings > General): the agent's pet
    "name": "Nib",                // made up when it hatches; "" while an egg
    "stage": "kid",               // egg | baby | kid | grown | strong | mighty | legend, from the level
    "level": 6,                   // 0 while an egg; never goes down
    "ate": 160000,                // tokens eaten, all time: input + output, not cache reads or writes
    "levelFrom": 152588,          // ate where the current level started (0 for an egg): with nextAt, a progress bar
    "nextAt": 190735,             // ate that reaches the next level (for an egg: that makes it ready)
    "hearts": 3,                  // 0..4
    "mood": "fed",                // fed | hungry | weak | asleep (hibernating)
    "ready": false,               // an egg that has eaten enough: it hatches when someone sees it (POST …/pet/hatch)
    "hat": { "shape": "devil horns", "color": "teal" }, // its mystery hat, rolled when it hatched: a hat shape
                                  // or "devil horns" (pets only); omitted until it is a kid (level 5)
    "hatchedAt": "2026-10-07T18:20:00Z" // omitted while an egg
  },
  "subagents": [                  // omitted when none: subagents (and workflow runs, type "workflow") still
                                  // working, oldest first. While only they work (Claude's turn is over) the
                                  // agent is "running" with activity {"tool": "Task", "detail": "2 subagents working"}
    { "id": "a1f3c9", "title": "map the payment retry paths", "type": "Explore", "tool": "Grep" }
  ],
  "startedAt": "2026-10-08T00:13:00Z",
  "updatedAt": "2026-10-08T00:51:02Z",   // any change to this record
  "lastActive": "2026-10-08T00:50:41Z"   // omitted until known: its latest message sent to it or received from it.
                                  // Claude: the newest user or assistant line of its transcript (prompts, replies,
                                  // tool calls and results; not titles, summaries, hook or system notes, isMeta
                                  // text or subagents). Codex: the same from its rollout, and Codex's own thread
                                  // time. Orca and cmux: their own time. Shells and other tools started here:
                                  // tmux's last output (not their start-up). The service also logs it itself
                                  // when it sees a prompt, a tool call, a turn end or an answer from the deck
                                  // (herdr: while it says working). Kept across restarts, never moved back
  "outUntil": "2026-10-09T09:00:00Z"     // omitted unless its account (or, for a per-model limit, its model) is out of
                                  // usage: then when it can run again (see "Usage limits")
}

// Prompt — something the agent is blocked on
{
  "id": "p17",                    // changes every time a new prompt appears; send it back with the answer
  "kind": "permission",           // permission | question | input
  "title": "run this command?",   // one line
  "detail": "terraform apply -target=module.staging_net", // command, file path, question text…; may be multi-line
  "context": "bash · ~/dev/infra-network/terraform",
  "options": [                    // empty for kind == "input" (free text: use focus instead)
    { "key": "1", "label": "yes", "primary": true },
    { "key": "2", "label": "yes, and don't ask again for terraform" },
    { "key": "3", "label": "no" }
  ]
}

// Option — "selected": true marks a ticked answer of a pick-any question (omitted otherwise)
{ "key": "2", "label": "cheese", "selected": true }
```

A question with several parts (Claude's form: more than one question, or one where you can pick more
than one answer) comes one step at a time, each with a new `id`:

- each question in turn, `kind: "question"`, with `context` like `"size · question 2 of 3"`. Answering
  picks and moves to the next question.
- a pick-any question (`context` ends in `"pick any"`) lists its answers with `selected` on the ticked
  ones; answering one ticks or unticks it and sends a new prompt with the ticks updated. Its last
  option, `"next — …"`, moves on.
- the review: `title: "submit these answers?"`, the answers in `detail` (one per line), options
  `1` submit answers and `2` cancel.

Free text ("type something") has no option key. The web page sends it with
`POST /v1/agents/{id}/prompt` and `"interrupt": true`: Esc closes the question, then the text goes in
as the next prompt. An answer typed at the terminal moves the deck's prompt along with it (an older step's answer gets `409`), and the prompt clears once Claude has the
answers or the form is cancelled.

Status meanings (what the tiles show):

| status | meaning | tile |
|---|---|---|
| `starting` | launched, Claude not ready yet | dim critter, "starting" |
| `running` | working on a turn | ink critter walking, `activity` + context % |
| `waiting` | blocked on the user (`waiting` set) | **full accent tile**, "?" |
| `idle` | turn finished, waiting for a new prompt | dim critter asleep |
| `error` | API error or crashed | accent outline, X eyes, "!" |
| `exited` | process gone; stays 10 min (resumable), then moves to the CLI history (`agentctl resume`) | dim, hollow |

### Notices

What needs you outside an agent, as counts only: no names, no ids and no actions. Those stay on the
deck's computer, in Settings (127.0.0.1) and `agentctl`, so no paired device can act on them.

```jsonc
// Notice
{
  "kind": "telegram_approval",  // telegram_approval: Telegram chats waiting for approval;
                                // telegram_alert: open Telegram alerts (repeated failed tries)
  "count": 1,                   // how many, always > 0
  "since": "2026-12-04T09:12:00Z" // the oldest
}
```

A screen shows each as a "Needs you" card that doesn't take an agent's spot on the 4×4 grid. On the
deck's own dashboard it links to Settings › Telegram; elsewhere it says to look on the computer. Boards
get the same as `Notices` frames with `FIELDS_NOTICES` ([link/protocol.md](link/protocol.md)).

### Usage limits

`limits` says how much of each account's usage is gone, for direct use of Claude Code and Codex. The
deck fetches nothing: the numbers are what the tools report themselves, and they move only while an
agent in that account runs.

- **Claude Code:** the agents the deck starts run `agentctl statusline` as their status line (with
  `usageEverySession` on, every Claude session does: see `/admin/v1/settings`). It hands
  Claude Code's `rate_limits` to the service, then runs the status line the project or the account has
  (`.claude/settings.local.json`, `.claude/settings.json`, then the account's `settings.json`) with the
  same input and passes its output on. Claude Code runs it often; the service hears from it only when
  the account's numbers changed, or every 5 minutes while they don't. Claude Code reports the week (`seven_day`), a 5-hour window
  (`five_hour`, kept but `hidden`) and, behind a Claude apps gateway, `spend`. Per-model weekly limits
  are not in that report: the service learns of one when Claude Code writes "You've hit your Fable
  limit · resets …" into a transcript, and keeps it until that time.
- **Codex:** `rate_limits` on the `token_count` events of its newest rollout, per `limit_id`.

```jsonc
// Limits: one account in one tool
{
  "tool": "claude",               // claude | codex
  "account": "work",              // the account's name; omitted with one account, and for Codex
  "plan": "pro",                  // omitted when the tool doesn't say
  "level": "near",                // the worst shown window: ok | near | low | out (a per-model hit counts as near)
  "asOf": "2026-10-08T00:50:41Z", // the tool's last report
  "source": "statusline",         // statusline | transcript | rollout
  "windows": [
    { "id": "seven_day", "label": "week", "minutes": 10080, "used": 86, "resetsAt": "2026-10-09T09:00:00Z", "level": "near" },
    { "id": "model_week:fable", "label": "Fable week", "model": "fable", "used": 100, "hit": true,
      "resetsAt": "2026-10-09T23:00:00Z", "level": "out" },
    { "id": "five_hour", "label": "5 hours", "minutes": 300, "used": 12, "resetsAt": "…", "level": "ok", "hidden": true }
  ]
}
```

`used` is a whole percent (a spend limit can pass 100). `level`: `ok` under 80, `near` from 80, `low`
from 95, `out` at 100 or when the tool said it stopped (`hit`). Once `resetsAt` passes, a window shows
`"reset": true` and `used: 0` until the next report; a hit is dropped. Codex buckets other than its
plan's own are `<limit_id>:<window>` and labelled with their name.

The service keeps the last report of each account in `limits.json` in its data folder (written at
most every 15 seconds, when something changed), so the numbers are still there after a restart or an
update, with their `asOf`.

### The "Needs you" grid

The service keeps one "Needs you" grid of 16 spots (4×4, numbered 1 to 16 by rows) and puts each
agent's spot in `attentionSlot`, so every screen shows the same agents in the same spots.

- **Who is on it:** an agent that is `starting`, `running` or `waiting`, or `idle` with `unseen`
  (finished a turn you haven't looked at yet). It stays 5 seconds after it stops; back within those 5
  seconds and it never left. The service sends the change when the 5 seconds run out.
- **Where:** nobody moves when another agent leaves. A newcomer takes the lowest free spot. An agent
  that was on the grid before gets its old spot back when that is free, otherwise a random free spot,
  which becomes its old spot. `POST /v1/agents/{id}/attention` moves an agent by hand.
- **More than 16:** the others wait with `attentionSlot: 0` and get spots as they free up, the one that
  came first first (then the lowest `slot`).
- **Restarts:** the old spots of agentctl's own agents are kept across a service restart, so they come
  back to the same spots. The 5 seconds after an agent stops are not kept, nor are the old spots of
  agents mirrored from other apps.
- **Smaller screens** (fewer than 16 cells) show the agents in order of their spot, lowest first, in
  the cells they have; the rest aren't shown, but the count on the "Needs you" mark includes them.
  Newcomers take the lowest free spot, so the first spots fill first. Two screens of the same size
  always show the same agents.
- **An older service** sends no `attentionSlot` (always `0`). When no agent has a spot but some need
  you, clients show those agents in deck order, without the 5 seconds and without remembered spots.

## Devices and security

**The CA.** On first start the daemon creates its own certificate authority: `ca.pem` in the data
folder (public), its EC P-256 key in the macOS Keychain (`dev.agents-deck`, item `ca-key`; a 0600 file
under `keys/` on Linux and Windows). A deck whose data folder isn't the usual one (a test or demo deck)
adds `@` and a hash of the folder's path to its Keychain item names (`ca-key@1a2b3c4d5e6f`), so it never
reads or replaces the usual deck's keys. A deck a test made (`AGENTSTERM_TEST_GUARD` set, a data folder of its own marked with `.e2e-test-deck`, see [install.md](install.md)) keeps them, with the Wi-Fi password and the Telegram tokens, in files under `keys/` in its data folder instead. It signs the network listener's certificate (`server-cert.pem`,
reissued when the Mac's names or addresses change) and every device's certificate.

**The listener** (`:7341`) accepts TLS 1.3 only. A connection may come without a client certificate,
but then it can only pair (`POST /v1/pair`) or join a workspace with a join code (`GET /node/v1/ca`,
`POST /node/v1/join`, see [Machines](#machines-multi-node)). With one, the certificate must chain to
the deck's CA and belong to an active device in `devices.json`; a revoked device fails the handshake.

It has limits, since anyone on the network can reach it. At most 512 connections that haven't shown a
certificate yet (a handshake under way, pairing, joining) are open at once, and 64 from one source (an
IPv4 address, or an IPv6 /64). Past either, the oldest such connection is closed to make room, of
that source, or past 512 of the source with the most open (so a flood from many addresses pushes out
its own connections, not a slow board's handshake): a new connection is never refused, so stalled handshakes can't keep a paired
device out. Once a request on a connection comes with a verified certificate, that connection no
longer counts. A request's line and headers must fit in 16 KiB and arrive within 10 s. On HTTP/2, at
most 100 streams run at once on a connection. A request without a certificate gets 30 s to send its
body and 30 s for its answer (2 minutes for `POST /node/v1/join`, which can wait behind a removal under
way), with a body of at most 1 MiB. Requests made with a certificate have no deadline, because streams
stay open for hours.

**On the LAN, besides the listener,** a deck in a workspace announces itself over multicast DNS (UDP
port 5353): its machine name, CA fingerprint, port and addresses, nothing else, only to its own link,
and no request is served there. Nothing it finds is trusted; see "LAN discovery" under
[Machines](#machines-multi-node). Off on demo and local-only decks; `"lanAnnounce": false` turns
announcing off.

**Revoking takes effect at once, on open connections too.** When you revoke or remove a device, or
give it a lower scope:

- a new connection with its certificate fails the handshake (revoked or removed);
- on a connection it keeps open, its next request is refused: `401` (`403` on `/node/v1`), or `403`
  beyond its new scope;
- a response still under way, such as a `GET /v1/events` stream, a long `/node/v1` call or an attach
  stream (`POST /node/v1/attach`), ends within
  1 second, and its connection is closed, so no more of the deck's state goes out on it. The deck
  checks each request under way against `devices.json` every second. A lower scope ends a request
  that started with the higher one, even one the new scope would allow: the device connects again
  with the scope it has now. A higher scope ends nothing;
- a board's Deck Link session over Wi-Fi follows `devices.json` on its own, every 2 seconds: revoked,
  removed or paired again, the session ends; a new scope takes effect on the open session (a new
  `Welcome`).

**A broken `config.json` never opens more.** When `config.json` is there but can't be read, doesn't
parse, has a value of the wrong type or isn't a JSON object (an empty file and `null` too), or is a link
to a file that isn't there, the deck doesn't fall back to its defaults, some of which are wider than what
the owner set. It starts closed: the dashboard on `127.0.0.1` and the unix socket only, with no network
listener (no paired devices or other machines over the network) and no Codex, Orca, herdr or cmux
watchers. Nothing is half read: every other setting (restore, sessions, accounts, hats, pets, serial
ports) is at its default, so lost agents are not started again by themselves and no session joins by
itself. Nothing writes over the file: Settings, `agentctl set` and the other edits are refused, and so
are they when the file breaks while the deck runs, though the deck stays open until it restarts. The
log, the dashboard (`configProblem` in `/admin/v1/system` and `/admin/v1/settings`, and the Agents page),
`agentctl status` and `agentctl doctor` say what to fix. Fix the file, then restart the service: the
deck stays closed until it restarts, even if the file is fixed while it runs. While it is closed, agents
on a tmux server the file names (`tmuxSocket`) show as gone, and agents start without the file's
`claudeArgs`.

The Telegram bridge and Bluetooth boards have their own files (`telegram.json` and its tokens, and
`devices.json`) and aren't governed by `config.json`: a bot set up there keeps taking prompts, and a
board added over Bluetooth stays linked with its scope, while the deck is closed, as with a good file.

A test deck (its own `AGENTSTERM_HOME`) with a broken `config.json` doesn't start, and no `agentctl`
command but `status` and `doctor` runs on it: it can't tell which tmux server and dashboard port are its
own, and the defaults belong to the real deck. `AGENTSTERM_TMUX_SOCKET` and
`AGENTSTERM_LOCAL_ADDR=127.0.0.1:<port>` name both and let it start, closed. The port is a number from
1024 to 65535 and not 7340, the real deck's. A missing `config.json` is
the first run, with the defaults.

**Secrets in prompts.** A key pasted into a prompt stays out of everything the deck sends. Where the
deck stores an agent's text (`lastPrompt`, `lastAnswer`, `aiTitle`, `activity.detail`, the `waiting`
prompt, subagent tasks) it replaces each secret it recognises with `[redacted:<kind>]`: keys with a
known shape (Anthropic, OpenAI, GitHub, Slack, AWS, Google, Stripe, Paddle, `adk_` tokens, JSON Web
Tokens, private key blocks: PEM and PGP, in any case, up to their END line or to the end of the text
when it has none), the value after `Bearer`, the value after `Authorization: Basic` (unless it is a
plain word), any `Basic` or `Basic:` followed by a base64 `user:password` (printable text, with a user
of 2 characters or more, or no user and a password of 8 or more), the value after a password, token,
secret or API key name (`API_KEY=…`, `"password" => "…"`), a password in a URL, and any other long run
of letters and digits that looks random.
So `/v1`, the dashboard, MCP, Deck Link and the saved state only hold the redacted text. A queued
prompt is listed redacted and typed into the agent as it was sent. Sessions the deck didn't start are
read the same way: their titles in `/v1/live` and MCP `list_sessions`, and the titles and last prompts
in `agentctl sessions`.

**Scopes.** Each device has one:

| scope | may |
|---|---|
| `view` | `GET /v1/state`, `/v1/events`, `/v1/hats`, `/v1/accounts`, `/v1/agents/{id}/queue`, `/v1/agents/{id}/result` |
| `act` | also an agent's diff and files (`/v1/agents/{id}/result/diff` and `/file`), answer, send and queue prompts (and cancel queued ones), focus, interrupt, move (on the deck and on the Needs you screen), order, map positions, hats, hatch a pet, the magic trick (take, view) |
| `admin` | also start agents, dismiss, resume, hand over to another account, restore, `GET /v1/live`, add a live session, change links, ranks and projects |

A change that isn't listed here (a new or unknown path) needs `admin`. Only `GET` is a read: `HEAD`,
`OPTIONS` and any other method need `admin` too. A request beyond the device's
scope gets `403` with the command that would raise it. The refusal is also written to the audit log,
reads included, with the caller's name: on the network listener and for a request that comes through
Deck Link, MCP, Telegram or another machine alike (`"status": 403, "detail": "refused: view, needs act"`).

An `admin` board or device can start agents: `POST /v1/agents` on the network listener, `StartAgent`
(Frame field 73) over Deck Link, in any folder and on any machine of the workspace that trusts this
one with `admin`. Give `admin` only to a device you would let do that.

**Boards on USB.** The daemon opens only the serial ports you registered (`agentctl link add`). A new
board that says `Hello` on one of them is approved at once with scope `act`: plugging a board into
this Mac, on a port you registered, is treated as your consent. It is audited (`"action": "approve",
"detail": "approved automatically over USB on /dev/cu.usbmodem…, scope act"`). `admin` is only ever
given by hand (`agentctl devices scope`). It never happens over Wi-Fi, on the network listener, over Bluetooth
(a board there is approved when you add it, below) or for `agentctl link sim`, and a revoked board stays revoked until `agentctl devices approve`. Turn it off
with `agentctl devices auto-approve usb off` (new boards then wait for `agentctl devices approve`), or
give new boards `view` with `--scope view`; the setting lives next to `devices.json`
(`devices-settings.json`) and `agentctl devices` shows it.

**A device file the deck can't read.** When `devices.json`, `devices-settings.json` or
`mcp-tokens.json` can't be read, is cut short, or has even one field of the wrong type, the whole file
is set aside as `<name>.bad-<unix time>` (0600) and the deck starts without it. It is never read as
empty and then overwritten. Until you repair the file and put it back, or remove it:

- with `devices.json` set aside, every device is unpaired: their certificates are refused, and a
  revoked board looks new;
- with `mcp-tokens.json` set aside, every MCP token stops working.

A broken file never widens access. When either device file is set aside, USB auto-approve is turned
off and saved off, until you turn it on again with `agentctl devices auto-approve usb on`.

**Boards on Wi-Fi.** A Deck Link board is paired over USB serial (or over Bluetooth, below): once it is approved, it sends a
certificate request for a key it made on the chip, and the deck signs it and records it on the board's
own entry (`CertRequest`/`CertIssued`, [link/protocol.md](link/protocol.md#pairing-and-wi-fi)). Over
Wi-Fi it connects to this listener with that certificate and opens `GET /v1/link` (`Upgrade:
deck-link`), a transport rather than an API call: the connection carries Deck Link frames, its
commands go through the same scope check and audit log under the board's name, its `Hello` must carry
the board id the certificate was issued to, and revoking the board ends the session and fails its
next handshake (the certificate is dropped for good; approved again, the board pairs again over USB).
Wi-Fi passwords never go through `/v1`: `agentctl link wifi` hands them to the daemon on the unix
socket (`POST /local/link/wifi`), which passes them to a board connected over USB or Bluetooth right
now and keeps nothing. The one exception is the default network (`agentctl link wifi --default --ssid NAME`, `POST
/local/link/wifi-default`): its password is kept in the macOS Keychain (`dev.agents-deck`, item
`wifi-default`; a 0600 file under `keys/` elsewhere), and the deck sends it, over USB or a paired
Bluetooth link (never over Wi-Fi), to every approved board that is paired and lacks it, once per
connection, unless the board was given its own network. It is never logged or audited (`"action": "wifi default set"` without the network or password).

**Boards over Bluetooth.** The rule, never weaker than this:

> Nothing over Bluetooth without an encrypted link from LE Secure Connections pairing with a passkey
> the board shows on its own screen, and a bond. Seeing the passkey proves the person is looking at
> that board, as a USB cable proves it is plugged in. A BLE board is still a device with a name, a
> scope and an audit trail, approved by the person (never automatically on first sight), and
> revocable. Wi-Fi keeps TLS 1.3 and the device certificate, unchanged.

In practice:

- A board seen over Bluetooth is never connected to or approved on sight. `agentctl bluetooth scan`
  lists boards nearby from what they advertise and their Info characteristic (board, board id,
  firmware, whether it is in setup; readable without pairing, so it is a claim, not a proof).
  `agentctl bluetooth add <name>` (`POST /admin/v1/bluetooth/boards/{id}/add`) connects; the board's
  RX and TX characteristics need an authenticated, encrypted link, so the computer pairs: the board
  shows a 6-digit code and you type it into the window the computer opens. The deck never sees the
  code.
- The binding rests on what the encrypted link proves, never on the advertisement or the Info read
  without encryption. Once TX is on (the link is encrypted and authenticated), the helper reads Info
  again over it: its board id must be the one the scan showed. Then:
  - a board with no other link says `Hello` over Bluetooth, with that board id, or it is refused;
  - a board with a live session on USB, or on Wi-Fi with its device certificate, carries its session
    there and says no `Hello` over Bluetooth: that session must report the secure central
    (`NetStatus.ble` `CONNECTED`) after the add began. A `Hello` over Bluetooth from such a board is
    refused while it is being added. The board keeps the new link for 20 s for this, then lets it go;
    Bluetooth stands by.

  Then the board is approved with scope `act` (or `view`; never `admin`, which is given by hand),
  bound to this computer's identifier for it, and audited (`"action": "approve", "detail": "added over
  Bluetooth with the passkey on its screen, scope act"` and `"bluetooth add <name>"`, whose detail says
  what confirmed it). A revoked board is refused until `agentctl devices approve`.
- A board this computer is still paired with (an add that failed after the code was typed) is added
  the same way with no code: the computer encrypts with the bond it holds, which came from the passkey.
- After that it is a device like any other: same scope check, audit log, `agentctl devices`. Its
  later links must say `Hello` with the same board id. Revoking it ends its Bluetooth link and forgets
  it; approved again, it is added again with a new passkey.
- A board over Bluetooth is in your hands as on USB: it may be given Wi-Fi credentials (yours, or the
  default network) and paired for Wi-Fi over that link. Pairing (`CertRequest`) and credentials
  (`WifiConfig`) go only over USB or an encrypted, bonded Bluetooth link, never over Wi-Fi. A board
  whose `NetStatus` names another transport than the link it came over gets neither on that link.
  Firmware is never sent over Bluetooth: an update needs Wi-Fi or the cable.
- The helper (`deck-ble`) only carries bytes between the service and the radio. It stores no
  credentials, keys or passkeys and never sees the code: the operating system pairs and keeps the
  bond.
- A board with no bond advertises as connectable for anyone (it is in setup); it asks for no code
  until the computer asks for RX or TX, so scanning never pops up a pairing window. A bonded board
  keeps advertising (less often while another uplink carries it) so this computer can always reach it
  again, accepts only its bonded computer, and goes back to setup only from its own screen.

Known limits, plainly:

- **The service can't check the encryption.** macOS doesn't tell a program whether a Bluetooth link is
  encrypted, how it was paired or whether a bond exists (a successful TX subscription is the only
  sign; see [clients/ble](../clients/ble/README.md)). So the rule is enforced by the board's firmware:
  it refuses RX and TX on any link that isn't encrypted and authenticated with a passkey, and undoes a
  pairing that ended without one.
- **A stranger can hold the connection for a while.** A board takes one Bluetooth connection at a
  time. Anyone in range can connect to a bonded board; it drops a connection that hasn't encrypted with
  its bond's keys within 10 s, so a stranger can keep it busy for up to 10 s at a time (and again).
- **Bond keys sit in plain flash.** The board keeps its bond (and its Wi-Fi certificate and password)
  in NVS, which is not encrypted unless flash encryption is turned on: someone holding the board can
  read them. Revoke a lost board, and put it back in setup from its screen.
- The board's advertised name and Info are public: anyone nearby can see that a board is there, which
  board it is and which firmware it runs.

The bond lives in the operating system's Bluetooth settings, not in the deck's data folder. When a
board forgot this computer (put back in setup), the Boards page and `agentctl bluetooth` say so: remove
the board in System Settings, Bluetooth, then add it again.

**One session per board.** A board may reach the deck over USB, Wi-Fi and Bluetooth at once; the deck
runs one Deck Link session for it. USB always comes first (a cable is in your hands, and the board
quiets its radios while a deck answers there). Between the radios, the board's uplink preference
decides, with the same meaning the board gives it: `auto` (USB, else Wi-Fi, else Bluetooth), `wifi`
(USB, else Wi-Fi; Bluetooth only while the board isn't paired for Wi-Fi yet, to set it up) or `ble` (USB,
else Bluetooth; Wi-Fi isn't used). Set it with `agentctl devices uplink <name> auto|wifi|ble` or on
the Settings page; it is kept in `devices.json`, and the deck sends it to the board in `LinkConfig`
(over whatever link the board is on) when the board's `NetStatus` shows another one, so the board
picks its radio the same way ([Uplinks](link/protocol.md#uplinks)). When a better uplink says `Hello`,
the session on the worse one ends; a session that has heard nothing from its board for two pings
(10 s) doesn't count, since the board has left it. Bluetooth isn't connected while a better uplink is
in use, and comes back by itself when it is the best one left.

**Firmware updates over Wi-Fi.** A board on Wi-Fi is updated through the same listener and the same
certificate: the deck sends it `FirmwareOffer` over its Deck Link session (never automatically: you
start it), and the board downloads the image from `GET /v1/firmware/{board}/{version}` with its
certificate. Only Deck Link boards may download, only images for their own kind of board, each request
is audited (with the byte range), and a board revoked mid-download is cut off. The board checks the
image's SHA-256 from the offer before it restarts into it, and goes back to its old firmware if the new
one doesn't reach the deck. A board on USB is updated over the cable instead. Until the Settings page
has a button for it, `agentctl link update <board> --image FILE --board B --version V` starts one with an
image file from the Mac (`POST /local/link/firmware` on the unix socket, audited as `firmware <board>`).

**Pairing.** Two ways:

- `agentctl pair desk-panel --bundle panel.json` makes the device's key and certificate on the Mac and
  writes a bundle to copy to the device once (over SSH, or pasted into the panel's setup page):

  ```json
  { "name": "desk-panel", "url": "https://my-mac.local:7341", "ca": "-----BEGIN CERTIFICATE-----…",
    "fingerprint": "sha256:AB:CD:…", "cert": "-----BEGIN CERTIFICATE-----…", "key": "-----BEGIN PRIVATE KEY-----…" }
  ```

  Clients verify the server against `ca`; `fingerprint` (the listener's own certificate) is accepted
  when the host name isn't one the certificate covers.
- `agentctl pair phone` prints a one-time code (2 minutes, single use). The device makes its own
  EC P-256 or P-384 key and sends `POST /v1/pair {"code", "csr"}` (the CSR in PEM) without a client
  certificate; the answer is `{"name", "cert", "ca"}`. Its private key never leaves it.

The scope: `agentctl pair` gives `act` unless you pass `--scope`; a code made in Settings (`POST
/admin/v1/pair` without `scope`) gives `view`.

A device's name is lowercase letters, digits and dashes, up to 32. `local`, `web` and `telegram` are
kept for the deck itself (this computer, the dashboard and the Telegram bridges, as callers in the
audit log), so pairing and joining refuse them, as they refuse any `mcp:` name. A board names itself
from its type and id in Deck Link `Hello`; one that would get a kept name gets `board-` in front
(`board-local`). A device or machine saved under one of them before keeps working, with no more than
its scope: `agentctl devices` and the log say to pair or join it again under another name. A machine
called one of them can't invite or join.

Pairing a name again replaces its certificate. `agentctl devices` lists everything paired, and how
each board is connected right now (USB, Wi-Fi or Bluetooth);
`agentctl devices revoke|approve|remove <name>` and `agentctl devices scope <name> <scope>` manage them.

**Audit.** Every request that changes something is appended to `audit.log` as one JSON line:
`{"time", "device", "action": "POST /v1/agents/k3f9a2/answer", "status": 204}`; firmware downloads
(`GET /v1/firmware/…`) are recorded too, with the byte range in `detail`; the web dashboard is
`web`, the unix socket `local`, an MCP token `mcp:<name>` (and `"action": "start agent"` for MCP's
`start_agent`). Every refusal from a known caller is recorded too, reads included: a request beyond the caller's scope
(`"status": 403, "detail": "refused: view, needs act"`), an MCP tool that needs admin called with a
smaller token (`"action": "mcp restart_agent"`; `start_agent` as its route, `"POST /v1/agents"`), and a paired device that isn't a machine calling
`/node/v1` (`"detail": "refused: only machines may call /node/v1"`). The device is named as in the
caller's other lines: `mcp:<name>/<agent id>` for a token bound to an agent. Each of `device`, `action`
and `detail` keeps at most 512 bytes; a longer one (a path a caller made up) is cut and ends with
`[cut: <length> bytes]`, so a line stays a few KB at most, even after escaping. A request without a
device certificate names no caller and writes no line, with one exception: machine joins that don't
go through (`POST /node/v1/join` with an expired, used or wrong code or token) are written under the
source they came from (an IPv4 address, or an IPv6 /64), at most one line per source per minute, with a
count and never with what the caller sent: `{"device": "192.0.2.9", "action": "join", "status": 401,
"detail": "3 joins with a code or token that didn't work (…), 0 refused for too many tries, since the
last line"}`. Counts after a source's last line come with its next one. At most 20 such lines are
written a minute in all; past that, the rest are added up into one line under `"other addresses"`
("M failed joins and R refused …, from K other sources"), written with the first one after that
minute.

`audit.log` has a cap of 8 MB: the line that reaches it moves the file to `audit.log.1` (replacing the
one there), and the next line starts a new `audit.log`. So the audit log takes at most about 16 MB.

### Machines (multi-node)

Machines of one workspace trust each other the way a phone trusts the Mac: each is a device of kind
`node` in the other's `devices.json`, with a client certificate from the other's CA. Nothing new is
opened: the same `:7341` listener, TLS 1.3, a device certificate on every request; the dashboards stay
on `127.0.0.1`, and `/admin/v1` and MCP are never on the network.

**Joining.** `agentctl machines invite` on a member prints a one-time code (5 minutes, single use; a new code cancels the one before it),
`ABCDE-FGHIJ-3D1F9A0C55E2B7A1`: a secret, then the first 16 hex digits of the member's CA fingerprint.
`agentctl machines join <address>[:7341] <code>` on the new machine then:

1. fetches the member's CA (`GET /node/v1/ca`, no certificate) and checks it against the code, and that
   the listener's certificate is signed by it; a mismatch stops before the secret is sent;
2. sends `POST /node/v1/join {"code", "name", "csr", "ca", "port"}` (no certificate, pinned to that
   CA): the member signs the new machine's certificate request, adds it as a node and answers
   `{"name", "cert", "csr"}`. Joins that don't go through are limited per source (an IPv4 address,
   or an IPv6 /64, since a host can use any address in its /64): 10 a minute, those under way
   included, after which the source gets `429` (with `Retry-After`) at once until its minute is up; a
   join that goes through doesn't count. At most 4,096 sources are kept: when all are inside their
   minute, new sources share one entry with 10 tries of its own, and no kept source loses its count;
3. signs the member's request with its own CA and adds the member as a node;
4. hands it that certificate: `POST /node/v1/join/finish {"cert"}`, now with its own certificate.

A join that never gets to step 4 (the member stopped, or this machine restarted and lost the key it
was waiting with) is dropped after 5 minutes: its device and its entry go, with a line in the audit
log, and a join again starts afresh. Until then the member shows as out of reach. A machine that
joins forgets what is left of an earlier workspace (its own removal, its introductions) only once
the machine at the address has shown the CA the code names.

A machine that is in a workspace already can't join with a code (it is told to run `agentctl machines
leave` first): a code from any member joins it to every member (see "Members and introductions"), and
two workspaces never merge.

The dashboard's Join a workspace runs step 1 on its own as soon as the address and the code are typed
(`POST /admin/v1/machines/check`), shows the fingerprint it matched, and turns Join on only then.

Each machine keeps the other in `machines.json` (0600): its addresses (see "Addresses"), its CA (the
listener is checked against it, not against its host name) and the certificate and key this machine
holds there. Machine
names are the host name, or `machineName` in `config.json` (lowercase letters, digits and dashes;
not `local`, `web` or `telegram`, which a join refuses). A `machines.json`, `outbox-seen/` or
`remote-agents/` file that doesn't parse is set aside (`.bad-<time>`) and the machine starts without
it; one that can't be read for a moment (too many open files, say) stays as it is: the workspace keeps
the machines it last read, nothing is saved over the file, and no call from another machine runs until
the keys of the calls that ran can be read again.

**Scope.** A machine that joins gets one scope on the other, `admin` for now (start, stop and move
agents), and is checked against it on `/v1` like any device. It comes from one setting in the code
(`devices.NodeJoinScope`). A call a machine sends for someone else holds that caller's scope, never
more than the machine's own (see "Acting on another machine's agent").

**Removing.** `agentctl machines remove <name>` on any member with `admin` scope takes a machine out
of the whole workspace, not only this pair: see "Removal and leaving" below. `agentctl machines
leave` takes this machine out and tells every member. A removed machine's next connection fails the
TLS check on every member, a request on a connection it keeps open gets `403`, and a call under way
ends within 1 second (see "Revoking takes effect at once" above). Joins and removals are in
`audit.log` (`"action": "join"`, `"remove"`).

**Members and introductions.** A workspace is every machine linked with every other one. Joining with a
code from any member joins every member: the member that took the new machine in introduces it to
each machine it is linked with, and the new machine joins each of them with a one-time token. Say N
joins with a code from B, and A is another member:

1. B and N join as above.
2. B sends A an introduction: a call in B's outbox for A, `{"method": "POST", "path":
   "/node/v1/introduce", "body": {"member", "origin", "originProof"}}`, where `member` is N's member
   record signed by B (`origin`: see "Who first brought a machine in" below). It waits
   while A is out of reach and survives a restart, like any outbox call. Unlike other calls it may run
   on A more than once: an introduction sent again (a dropped answer, a stop) is run again and gets a
   new token, and A doesn't keep its answer in `outbox-seen/`. `agentctl machines waiting` lists it.
3. A checks it: B holds `admin` scope on A (an introduction from a machine narrowed to `act` gets
   `403`), the record is signed by B's CA as A pins it, and N's name is free on A. Then A keeps the
   record and answers `{"token", "expires"}`: a one-time introduction token for N, good for 7 days (at
   most 4 kept per machine, and 128 in all, the oldest going first). When A is linked with N already it answers `{"already": true}`; a name A
   has with another CA, or for another kind of device, gets `409` and nothing is kept.
4. B passes the token to N: a call in B's outbox for N, `{"path": "/node/v1/introduced", "body":
   {"name", "ca", "addresses", "token", "expires", "origin", "originProof"}}`, with A's CA as B pins it
   and every address B knows for A. B takes the introduction out of its outbox only once this call is in it, so a stop in between
   sends the introduction again. N keeps a token at most 7 days, whatever `expires` says, and a token it
   holds already only once.
5. N joins A: `GET /node/v1/ca` and `POST /node/v1/join` on A, both pinned to A's CA (the listener
   must hold a server certificate from it, as on the link), with `{"token", "proof", "name", "csr",
   "ca", "port"}` in place of a code. `proof` is N's CA key's signature over the token, N's name, its
   certificate request and its CA: the token alone makes nobody N. A checks that the token was given for
   that name and CA, and the proof, then A and N cross-sign as in a join with a code
   (`/node/v1/join/finish`). N tries every address it was given, again with backoff (1 second doubling
   to 60) while A is out of reach, until the token expires. A join whose last step fails keeps its
   token, and the next try sends the same request again, until that step is refused (a 4xx) 3 times in
   a row. A refusal of the join itself ends it, with a line in N's audit log. With several tokens, N
   tries the newest first.
6. A, now linked with N, introduces N to the machines it is linked with, except B. One linked with N
   already answers `{"already": true}`. So two members that each took a machine in while they couldn't
   reach each other still end up linked with both.

Only the machine that took a member in introduces it, never the new machine. That is how a deck behaves,
not something another machine can check: any member with `admin` scope may introduce.

**Who first brought a machine in.** Each machine keeps, per machine it is linked with, who introduced
it there (`introducedBy` in `machines.json`). In step 6 that is A for every machine A passes N on to,
and in step 4 it is B for every member N links with, though the machine may be in the workspace on
another member's word. So both calls carry `origin`: the member that first brought the machine in, as
the sender has it (its own `origin` for that machine, or else its `introducedBy`; nothing when the
machine joined the sender with a code, or an admin there confirmed it). In step 2 it is about N, in
step 4 about A. The receiver keeps it as `origin` next to `introducedBy`, and it decides which
machines are held when a machine is removed (see "Removal and leaving").

`originProof` is the sender's CA key's signature over its own name, the machine's name, the machine's
CA fingerprint and the origin. The receiver checks it against the CA it pins for the sender, and
refuses the call (`400`) when an origin comes without it. The machine the origin is about never
handles it: in step 2 it goes from B to A, A keeps it with the token's hash, and N's join only
presents the token, so N can't change or drop it. An origin that was removed from the workspace
already gets `409`, and so does a join with a token given for such an introduction: the machine would
be held the moment it joined. Tokens given or held with an origin go when that origin is removed.

A token works
once: until the join it started finishes, a retry must carry the same certificate request (the answer
was lost). Once any join of that name finishes, with a code or a token, every token for the name is
spent. After that, and for anything else (another name, another CA, another CA's proof, a made-up
token), `POST /node/v1/join` answers `401`, counted in the address's `"action": "join"` line in the
audit log (see "Audit").

A machine linked under a name keeps its place: a join of that name
with another CA, with a token or a code, gets `409` before anything is signed (a token used so is
spent), and the device registry refuses to replace a node with another CA's (each node device keeps its
machine's CA fingerprint, `nodeCA`). A machine set up again with a new CA is removed first, then joins
again. The same machine joining again keeps the scope it had.

The machine that gave a token keeps only its SHA-256, in `introductions.json`
(0600); the machine that will use one keeps it there, with the key its certificate request is for,
until it joined. A token given on the word of a machine that was removed since stops working.
Introductions are in `audit.log` (`"action": "introduce"`), and the join they lead to says who
introduced the machine.

Each machine keeps the member list in `members.json`: a record per member with its name, CA (and its
fingerprint), addresses, who wrote the record and when (on that machine's hybrid logical clock, see
"Clocks"), signed with the writer's CA key. A machine writes its own record when it first joins or is
joined, and one for every machine it takes in.

After a heartbeat, each machine sends its whole list to
the other (`POST /node/v1/members`) when it changed since it last went there, or once a minute while
the other's copy differs. Only a machine with `admin` scope may send it (`403` otherwise).

The receiver
takes a record only when the member itself wrote it, or the machine that introduced that member here,
and only when it can check the signature (with its own CA, or the pinned CA of a machine it is linked
with). A record from a machine it isn't linked with yet is skipped, and comes again.

A record never
changes the CA of a name the list holds: one that names another CA is refused, whoever signed it and
whether or not this machine is linked with that name, and the record kept first stays. An introduction
so refused gets `409`; in a list sent over, the record is skipped. Either way the audit log says so
(`"action": "member-conflict"`, at most once every 10 minutes for each name and writer), and the
machines list shows the newest five for each name. Only a removed name comes back with another CA,
with a record marked fresh (see "Removal and leaving").

A record dated more than 5 minutes ahead of this machine's clock is refused too. For one
name and CA, the member's own record wins over anyone else's (but not over a newer record from a join
with a code), and otherwise the later record wins; a removal wins over every older record (see
"Removal and leaving").

A brand-new name may be introduced by any member with `admin` scope. The list
holds at most 32 members; when it is full,
the oldest record of a member not linked here makes room, so a full list never refuses an
introduction. The list says who is a
member; it gives no access: only a node certificate does, from a join with a code or a token.

`agentctl machines` starts with this machine's name, version and CA fingerprint (the one another
machine pins for it; `"version"` and `"fingerprint"` in `GET /local/machines`), then one row per machine
with its status, agents, version (marked `*` when it isn't this machine's), waiting calls and address.
It shows members this machine isn't linked with yet:
`joining (introduced by attic)` while it holds a token for one, `introduced by attic, joins when it can
reach this machine` while one holds a token for it, and `member, not linked here yet` otherwise
(`GET /local/machines` `"members"`). Under the list it says what this machine saw about a member's CA:
`studio came back with another CA, introduced by evil (10:31)`, and `studio: evil sent a record with
another CA for it, refused (10:31)`; the rows have them as `"returned": [{"by", "caFingerprint",
"wasCA", "at"}]` and `"conflicts": [{"by", "caFingerprint", "at"}]`, the newest five of each, and
`"disputed"` (since when a name offered with two CAs gets no CA for the shared feed, see "Seals on the
shared feed"), kept in `members.json` with the list. A removal of the name doesn't erase them.

**Removal and leaving.** Removing a machine X on member W writes a removal into W's member list: a
record `{"name", "caFingerprint", "removed": true, "addedBy", "added", "sig"}` naming X and the CA it
had, signed by W's CA, with no CA certificate and no addresses. It travels with the list like any
record:

1. W tells X when it can reach it (the removal on `POST /node/v1/members`, then `POST /node/v1/leave`)
   and forgets X: X's device goes (W's certificate for X stops working at once), then its entry in
   `machines.json`, its agents and its introductions.
2. Every member takes the removal only when it is signed by a machine it is linked with that holds
   `admin` scope on it, or by X itself (X left), and only when it names the CA X has there (the one
   pinned for X, else the one in X's listed record): one naming another is refused, said in the audit
   log (`"action": "removal-conflict"`). The member keeps the CA X had there, not the one the remover
   wrote, to tell whether X comes back with another. A machine narrowed to `act` can forget a machine on
   its own side only; the others don't take its removal. A member that takes the removal does what W
   did: tells X, then forgets it. A member out of reach gets it with the list when it is back.
3. The removal wins over every older record for X, so a member that hasn't heard yet can't bring X
   back with its copy, and X's own record never undoes it. Tokens to join X, or for X to join a
   member, are dropped; a join with one is refused, and so is an introduction of X. A join of X that
   was under way when the removal came is refused at its last step (`/node/v1/join/finish` answers
   `409`) and X is forgotten there.
4. X takes its own removal like any record, then leaves: it tells every machine it is still linked
   with, forgets them all, and keeps only its own removal in `members.json`. Its shared feed starts
   empty, once, keeping its own projects, links and map tiles (see "The shared feed"); the
   `POST /node/v1/leave` that follows doesn't empty it again. `agentctl machines leave` does the same
   on the machine that leaves.
5. When X was out of reach, every member refuses its certificate when it is back. X then asks them,
   without a certificate: `POST /node/v1/removed {"name", "ca", "at", "proof"}`, where `proof` is X's
   CA key's signature over its name, the asked machine's name and `at` (Unix milliseconds, within 5
   minutes of the asked machine's clock). A member answers `{"removal"}` with the removal of that name
   and CA, or, when it left itself, its own removal, but only to a machine it was linked with when it
   left (it keeps their CA fingerprints in `left.json` until it joins again); else `404`. X checks the record as in step 2
   before it acts, and asks each member at most once every 5 minutes.

**Machines a removed machine introduced are held.** Any member with `admin` scope may introduce a
machine, and the machine it introduces joins every member with `admin` scope. So before it was removed,
X may have introduced a second identity of its own (a CA it holds the key of), and kept its way in
through it. Nothing can tell that one from a real machine X happened to bring in, so removal takes out
nothing more, and doesn't leave it as it was either: when a member forgets X (step 1 or 2), every
machine linked there with `introducedBy` X or `origin` X in its `machines.json` is held there. The
origin is why this reaches every member: a machine X introduced to one member is passed on by that
member to the others, which record that member as `introducedBy` and X as `origin` (see "Who first
brought a machine in"). A held machine:

- its device is revoked (its certificate stops working at once) and narrowed to `view`, so no check
  that reads a machine's scope (whose removals, records and introductions are taken) counts it;
- the member stops calling it, and its entry stays, with `"held": {"because": "X", "since", "scope",
  "wasRevoked"}` (`scope`: what it had; `wasRevoked`: it was revoked there by hand before);
- `POST /admin/v1/machines/remove` answers `"held"` with the machines X brought in, and GET
  `/local/machines` (and `/admin/v1/machines`) carries `"held"` on each held machine's row. `agentctl
  machines`, the Machines page and `agentctl doctor` (a `workspace` warning, also in
  `workspaceProblems`) name it and who brought it in;
- `agentctl machines confirm <name>` (`POST /local/machines/confirm {"name"}`, or
  `/admin/v1/machines/confirm`) lets it back with `scope`, and clears `introducedBy` and `origin`: it
  is linked there on that member's word from then on, and that member passes no origin on for it. A
  join with a code made there does the same. A join with an introduction token is refused while it is
  held (`409`). `agentctl machines remove` takes it out. A machine that was revoked there by hand
  before it was held (`wasRevoked`) stays revoked: the confirm ends the hold, answers `"revoked":
  true`, and `agentctl machines confirm` says that it is still cut off.

A machine that joined a member with a code (no `introducedBy` there) is never held there: a person at
that member made the code. Each member holds the machines X introduced to it, from the removal it
takes anyway, so nothing new travels; a member that hears of the removal later holds them then. Holds
are in the audit log (`"action": "hold"`, `"confirm"`).

What a hold doesn't reach: a machine that a held machine brought in itself (with a code made on the
held machine) has the held machine as its origin, not X. It is held when the held machine is removed,
so removing a held machine you don't know, not leaving it held, is what closes that. Members record
origins only from the version that has them: a machine whose introducer was removed before that isn't
held afterwards, and a member on an older version passes no origin on.

`agentctl machines leave` writes this machine's own removal, sends it to every machine it is linked
with, and forgets them; the members pass it on with the list, so one out of reach hears it from the
others. A machine that left answers members that still try to reach it with its own removal (step 5).

A removed name comes back only with a fresh record: a join with a code writes a new record marked
`"fresh": true`, newer than the removal, so it wins on every member. "Fresh" is the word of the member
that wrote the record, not proof of a code: no member can check that a code was redeemed, and any
member with `admin` scope may write one. So a fresh record may bring a name back with another CA than
the one it was removed with (a machine set up again joins so). Each member that takes such a record
says so in the audit log (`"action": "member-returned-other-ca"`, naming the member that wrote it) and
in `agentctl machines`. A newer record without the mark
(say, one a member wrote when it introduced X after a token join) loses to the removal. X's own record
doesn't replace a newer fresh one (its clock may be behind), and X takes the clock of the member it
joined from a hello before it writes its own record. Each member
keeps a removal for 90 days and at most 64 of them, the oldest going first (a removal older than all
64 kept is the one dropped); a member out of reach for longer misses it. Removals are in the audit
log (`"action": "remove"`, and `"removed"` on the removed machine).

The statements a CA key signs (a member record or removal, a token's proof, a removed machine's
question) are hashed with a purpose first (`agents-deck/member/v1`, `agents-deck/join-token/v1`,
`agents-deck/removed-ask/v1`) and a zero byte, so none can be read as a certificate or as another
kind.

| method | path | who | what |
|---|---|---|---|
| GET | `/node/v1/ca` | anyone | `{"name", "version", "ca"}`: the CA a join is checked against |
| POST | `/node/v1/join` | anyone with a join code or an introduction token | see above; `401` for an expired, used or wrong code or token, or a token's proof that doesn't check; `429` for a source (IPv4 address or IPv6 /64) with 10 such joins in the last minute |
| POST | `/node/v1/join/finish` | the machine that just joined | `{"cert"}`: this machine's certificate there |
| GET | `/node/v1/hello` | nodes | `{"name", "version", "fingerprint", "clock": {"wall", "logical", "node"}, "wall", "addresses", "started"}`: `clock` is the machine's hybrid logical clock, `wall` its wall clock (Unix milliseconds) (see "Clocks"); `addresses` where it listens for other machines, `"host:port"` each (see "Addresses"); all three absent from a machine on 0.8.0 or older; `started` when its service started (Unix milliseconds), so a restart shows, absent from older versions; `view` whether it has a view password, so it can be viewed (see "Viewing another machine"), absent from a machine from before viewing |
| POST | `/node/v1/leave` | nodes | `{"why": "removed" \| "left"}`: the caller forgot this machine; it is forgotten here too (a removal of this machine comes on `/node/v1/members` first and starts its shared feed empty, see "Removal and leaving"; the leave doesn't empty it again) |
| POST | `/node/v1/removed` | anyone, with its CA's signature | `{"name", "ca", "at", "proof"}`: a machine this one no longer lets in asks whether it was removed; answers `{"removal"}` or `404`, `401` for a proof that doesn't check (see "Removal and leaving") |
| POST | `/node/v1/members` | nodes | `{"members": [{"name", "caFingerprint", "ca", "addresses", "removed", "fresh", "addedBy", "added", "sig"}], "digest"}`: the sender's member list; every record this machine can check is merged; answers `{"digest"}`, this machine's after the merge (see "Members and introductions") |
| POST | `/node/v1/index` | nodes | `{"epoch", "from", "seq", "full", "agents", "removed"}`: the sender's agents (see "Every agent, every machine"); answers `{"epoch", "seq"}`, the seq this machine has |
| POST | `/node/v1/feed` | nodes | `{"epoch", "from", "seq", "haveEpoch", "have", "entries": [{"kind", "coll", "key", "elem", "ts", "value", "deleted", "removed", "seal", "rmSeal"}]}`: a batch of the sender's shared feed, at most 200 entries and about 8 MiB, sent without HTML escapes (see "The shared feed"); a value's 64 KiB counts `\u003c` and the like as the one character they stand for; `haveEpoch` and `have` say what the sender has of this machine's feed. Answers `{"epoch", "seq"}`, the seq of the sender's copy this machine has everything up to. `409` while the sender's clock readings are more than 5 minutes ahead of this machine's clock; `410` for a copy from before the sender left this workspace (the sender then starts its feed empty); `400` for a batch this version can't read; nothing is kept on any of them. `404` from a machine that keeps no feed; `403` from a machine narrowed to `view` here (the feed changes shared projects, links and the map: that needs `act`) |
| POST | `/node/v1/act` | nodes | one call, now: `{"key", "by", "scope", "method", "path", "body"}` → `{"key", "code", "body", "at"}`; the same keys as the outbox, so a call runs at most once however it came. `503` when this machine can't read or keep the keys now: the call didn't run, and the sender keeps it in its outbox; `403` when the sending machine was removed or revoked here |
| POST | `/node/v1/outbox` | nodes | `{"calls": [{"key", "seq", "by", "scope", "at", "method", "path", "body"}]}`, oldest first: run in order, each as the caller's `/v1` request (the caller's scope, the audit log with who asked); a key seen before gets its first answer again. Answers `{"answers": [{"key", "code", "body", "at"}]}`, fewer than the calls when this machine couldn't read or keep a key, or the sending machine was removed or revoked while the batch ran: the rest stay in the sender's outbox. Each call is checked against the sending machine as it is then, so a narrowed scope holds for the rest of the batch (and a batch still under way when the machine is removed or revoked is cut within a second, see Revoking). A call with the path `/node/v1/introduce` or `/node/v1/introduced` is an introduction, run by the receiving machine itself for a sender with `admin` scope (see "Members and introductions"), never by its `/v1` API; it runs again when sent again, and its answer isn't kept |
| POST | `/node/v1/results` | nodes | `{"by", "scope", "agent", "what", "path"}`: a read of one of this machine's agents' results for who asked there (`what`: `summary`, `diff` or `file` with `path`), answered now, never through the outbox: `{"summary"}`, `{"diff"}` or `{"file"}` (see "An agent's results"). `400` for a bad body, `403` for a machine no longer in the workspace or a scope that doesn't cover the read |
| POST | `/node/v1/attach` | nodes, on HTTP/2 | `?agent=<id here>&mode=view\|type&cols=&rows=&by=<who asked>&scope=<their scope>`: a stream showing one of this machine's own agents (see "Attaching to another machine's agent"). The request's body carries the viewer's frames, the answer's body the screens. `400` for an agent with a tag (a stream never goes on to a third machine) or a bad mode or scope; `403` when the scope of who asked (at most this machine's own for the caller) doesn't cover the mode (`view` to watch, `act` to type); `404` no such agent; `409` not running, run by another app, or in a terminal that is not the deck's (a session added by hand); `429` too many streams (4 per machine, 16 in all); `505` not HTTP/2 |
| POST | `/node/v1/view/start` | nodes | `{"nonce"}` → `{"id", "salt", "iter", "nonce"}`: the first step of checking this machine's view password (see "Viewing another machine"): its salt, round count and nonce, for a check that works once, for 60 seconds, for the calling machine's certificate. Nothing is counted. `403` with `"reason": "off"` when no view password is set; `429` with `retryAfter` (seconds) and `until` while the calling machine is locked out, or when it has 3 checks under way; `400` for a nonce that isn't 24 to 96 bytes |
| POST | `/node/v1/view/open` | nodes | `{"id", "proof", "by"}` → `{"session", "idle", "expires", "signature"}`: the proof for a started check opens a view: its token, the seconds it may go without a read, when it ends at the latest, and this machine's signature of the check. `401` with `left` for a wrong password; `429` with `retryAfter` and `until` when that was the fifth, while locked out, or when 4 machines view already; `410` for a check that ran out, was used, or was started by another machine or certificate |
| POST | `/node/v1/view/close` | nodes | `{"session"}`: the calling machine leaves its view; `204`, also for one that is gone already |
| POST | `/node/v1/view/read` | nodes | `{"session", "what"}` → the read's JSON: one read of this machine for the calling machine's open view. `what` is a name from the list under "Viewing another machine", never a path; the answer has only the fields a view may have. `400` for any other name; `401` with `why` when there is no such view or it ended; `403` for a machine no longer in the workspace; `502` when this machine can't answer that read now |

**The link.** Every machine keeps a connection to every other one: it dials the other's listener
(at the addresses in `machines.json`, see "Addresses"; the other's CA pinned, its own node certificate), sends a heartbeat
(`GET /node/v1/hello`) every 10 seconds and keeps the connection open. Each pair of machines has
two connections, one per direction; each carries what its dialer sends. A machine is reachable while
this machine's own heartbeat to it answered in the last 40 seconds (so this machine's calls for it can
go); after that it is "out of reach" (the one word every screen uses for it). If it still calls this
machine while this one can't reach it, `oneWay` is true: on a routed network, its port 7341 may be
closed. Reconnecting waits 1 second, doubling up to 60. Nothing on
a machine waits for the link: its own agents, screens and API go on as before.

**Addresses.** A machine's address changes (a laptop moves between networks, DHCP hands out another
one), so each machine keeps three things about each other one in `machines.json`: `address`, its host
name when it has one (the address given when joining, such as `attic.lan:7341`, or a name it answered
at), else where it answered last; `known`, where it answered before, the latest first (at most 4, the
name always among them); and `announced`, where
it says it listens, from its last hello (at most 8). Each machine announces its own listener: the
address it listens on, or, when it listens on every address (`"deviceAddr": ":7341"`), each of its LAN
addresses (IPv4, without loopback and link-local 169.254.x.x addresses, which another machine can't
use) and its `.local` name. While a machine is reachable, the heartbeat goes to `address` on the
connection kept open; when it isn't, or that heartbeat fails, every address it may be at is dialled at
once, and the first that answers becomes the first of `known`, and `address` too unless the machine
has a name: a machine found at an IP address keeps its name as `address`, with the IP beside it, since
DHCP may give that IP to another computer while the name follows the machine (and 0.8.0 reads
`address` only). A single call (a live call, the outbox) that can't reach `address` (the name doesn't
resolve, the connection is refused or times out) goes to each known address in turn, each dial given 2
seconds, so it still gets through while the name is down. Every dial pins the machine's CA as before, and
the certificate that answers must be a server certificate (the CA also signs boards', phones' and other
machines' client certificates, and none of those passes), so an address that leads elsewhere only
fails: no address, announced or not, can make another host pass for the machine. Dials that lose are
closed, and a connection nobody used for a minute is closed too. An announced address is kept only when it is `host:port` with a port number and a host
that isn't `0.0.0.0`, `::` or multicast. `machines.json` is written only when one of the three changes.
A `machines.json` from 0.8.0 or older has only `address`: it becomes the first known address, and the
file is saved that way once at start.

**LAN discovery.** So that a machine that came back with another address is found without anyone
typing it, each deck announces itself on the LAN over multicast DNS (DNS-SD, RFC 6762 and 6763) as
`<machine>._agentsdeck._tcp.local` on its device port, and looks for the others there. The
announcement is readable by anyone on the LAN and carries only what another machine needs to
recognise this one: the machine name and the CA fingerprint (TXT `v=1`, `name=`, `ca=`), the port
(SRV), and the addresses of the interface it goes out on (A and AAAA; no loopback or link-local
ones). No secret, join code, certificate, agent, project or version is in it. What others on the LAN
learn is that an agents deck with that name runs at that address, and which CA it uses (the same
fingerprint any device sees when it connects to `:7341`). A deck announces only while it is in a
workspace (it has other members) or has a join code out; a deck on its own announces nothing. It
asks every minute, when its interfaces change, and at start; it answers questions for decks by
multicast, and says goodbye (TTL 0) when it stops or leaves its last workspace.

Only packets from the link count: a packet whose source isn't inside a prefix of the interface it
came in on (unicast to port 5353 from elsewhere included) is dropped, and a question from a port
other than 5353 (a legacy resolver) gets no answer, so a deck never answers to an address someone
else names. Of an announcement's addresses, only those on the receiving interface's link, or the
packet's source, are used.

Finding never grants trust:

- An announcement of a member, with the CA this machine pinned for it at the join, adds its addresses
  to the ones the next dial tries (after `address` and `known`; at most 4, kept in memory for 10
  minutes), and dials at once when the member is out of reach (at most once every 30 seconds per
  member). The dial is the one described under "Addresses": the member's CA pinned, a server
  certificate required. Only an address that answered that way is written to `machines.json`.
- The CA fingerprint is public, so anyone on the link can announce a member's name with its real
  fingerprint. Such a copycat can change where this machine dials that member, within the local
  segment and the 4 addresses, and how often (one extra dial round every 30 seconds at most). An
  address a member announces from that same address is kept ahead of the others, but a copycat on
  the link that announces enough addresses can still crowd out a moved member's new address. That
  only stops the member being found on the LAN; it is reached at its known and announced addresses
  as before. A copycat can't get trust: its dial fails the pin, so nothing is sent to it and nothing
  about it is kept.
- An announcement of a member's name with another CA is ignored, and the log says so (once an hour
  per name).
- Any other deck (neither linked here nor in the member list) is only listed, by `agentctl machines`,
  under "seen on this network, not in this workspace", to show which machines a join could start with. Nothing joins by itself; a join still
  needs a code from `agentctl machines invite`. A deck on its own keeps looking, to list these.

It runs only on a deck whose device listener is on the network: never on a demo deck, never when the
listener is on `127.0.0.1` or `localhost`, or off. `"lanAnnounce": false` in `config.json` stops the
deck announcing itself (it still looks for its workspace's machines). A listener on one address
announces only that address. It uses port 5353 alongside the system's responder (mDNSResponder on a
Mac, Avahi on Linux), on every interface that is up, multicast-capable, not loopback or
point-to-point, and has an address other machines can use; interfaces with none get no packets. It
follows interfaces as they come and go.

Where the announcement goes, what it says goes: on café or hotel Wi-Fi, everyone on that network can
read the machine name, the fingerprint and the address while the deck is in a workspace; on a
virtual network that carries multicast, such as ZeroTier or a VM bridge (VirtualBox, Parallels,
VMware, a Docker or libvirt bridge), every machine and VM on it can read them too. Turn announcing
off (`"lanAnnounce": false`) on a laptop that joins networks you don't trust: members are still
found at their known and announced addresses. Discovery covers the local segment only: a machine on
another network (a VPN, say) is reached at its known and announced addresses.

**Clocks.** No machine's clock is the right one, so each machine keeps a hybrid logical clock (HLC):
its wall clock in milliseconds, a counter for events in the same millisecond, and its name to break
ties. It never goes back, even when the wall clock steps back, and a reading taken after another
machine's reading was seen is always later than it. It never goes back across a restart either: a
ceiling a minute past the current reading is kept in `clock.json` in the data folder (written about
once a minute, atomically), and the clock starts from it. Every hello answer carries both the HLC and
the wall clock. The machine that sent the heartbeat takes the HLC into its own and measures the skew
between the two wall clocks from the wall reading, against the middle of the request. Each machine
measures on its own heartbeat, so both sides of a pair know. When the skew goes over 30 seconds (after
taking off half the round trip), the log says so once, `agentctl doctor` warns (`clock`), and
`clockProblem` in `GET /admin/v1/system` names the machine and how far ahead or behind it is; the
warning ends once the skew is under 20 seconds. The fix is automatic date and time on each machine;
neither is taken as the right one. An HLC reading more than 5 minutes ahead of this machine's wall
clock is not taken in (a machine with a wrong date must not drag the others along for good). That
happens to a machine that started with a wrong date which was put right since: its wall clock agrees
now, but its readings stay ahead until real time catches up. Both sides say so in the log, the doctor
and `clockProblem`: the other machines that they don't take its readings in, the machine itself that
its readings are ahead of its own clock.

**The outbox.** A call for another machine waits on disk (`outbox/<machine>/` in the data folder, in
order, a key each) until that machine is reachable (24 hours at most, see "When that machine is out of
reach"), then goes out, oldest first, in batches of 50 over
`POST /node/v1/outbox`. Calls survive a restart; a call can be taken back until it goes. The other
machine runs each call at most once: it keeps a call's key on disk before the call runs and its
answer after (for 7 days), so a call sent again after a dropped connection gets its first answer.
The one exception is a read of a handover's archive, which changes nothing and is safe to run twice:
it is kept nowhere, so the archive never lands in that file. At most 4 reads from one machine run at
once; one more is answered `503`, and the machine asking tries again a moment later. The answer to a
read may take up to about 7.5 MB (a 4 MB part of an archive, base64 in JSON); the answer to any other
live call, up to 1 MB. A longer one doesn't read. A
call that machine was running when it stopped is not run again: its answer is `409` "<machine>
stopped while it ran this call, so it may have run: it was not run again". Answers are kept for their
caller for a day.

**Every agent, every machine.** Each machine is the only writer of its own agents' records and sends
them to the others over its own connection (`POST /node/v1/index`): the full set first, then what
changed, each change numbered (`seq`), so a reconnect sends only what the other machine doesn't have
yet (it answers with the `seq` it has; a machine that restarted starts over with the full set). The
other machines keep a read-only copy (`remote-agents/<machine>.json`): transcripts, queues and screens
are not copied. A record that claims an agent of the receiving machine is ignored, and so is one
whose id isn't a deck id (lowercase letters and digits). Every text in a record loses its control
characters (other than newline and tab) and is cut to 64 KiB, so nothing another machine sends can
put an escape sequence on a terminal; and a machine keeps at most 1,000 agents and 32 MiB of text on
each other one (a record past either is left out and what was kept stays, said in the log once an
hour). Another machine's hello is cleaned the same way: its name, version and CA fingerprint lose
control characters and are cut to 128 bytes, and its addresses must be `host:port`. `agentctl
machines` and `agentctl doctor` print nothing with control characters either. These
hold for a machine narrowed to `view` too, which can still send its index. `agentctl ls` and
`agentctl reopen` print every field without control characters, and `reopen` puts only deck ids into
the command it gives the terminal. In `/v1/state`,
Deck Link and `agentctl ls`, another machine's agents come after this machine's own, with `machine`,
`machineTag` and an id of `<id>@<tag>` (the tag is the machine's first letter, longer when two
machines share one); while their machine is out of reach they stay, `"reachable": false`, with their
last known state. `agentctl ls` gets a MACHINE column once another machine has joined, and `--on
<machine>`.

**The shared feed.** State that any machine of the workspace may change (projects, links between
agents, the agent map and workspace settings) lives in one replicated feed, kept on every machine in
`feed.db` in the data folder (SQLite, `0600`, each commit synced to disk before it returns). Each
entry is stamped with the writing machine's HLC (see "Clocks"). An entry is either a register, where
the later stamp wins (a removal stays as a tombstone, so an older write arriving late can't bring the
value back), or one add to a set, where add wins: a remove marks only the adds it has seen, so an add
made elsewhere at the same time keeps the element in. Each machine numbers every change to its copy,
made there or taken in (`seq`), and sends each other machine, over its own connection after the
heartbeat, what that machine hasn't confirmed (`POST /node/v1/feed`, at most 200 entries and about
8 MiB at a time). What each machine confirmed is kept, so a restart or a reconnect sends only what
was missed. Every batch also says what the sender has of the receiver's copy, and the first push
after a machine comes back goes even when nothing changed: either way, a machine that lost its copy
is noticed and sent everything again. A machine whose `feed.db` went back in time (a backup put
back) is told by the others that they have changes it no longer has, if it reconnects before writing
past where it was; its copy then gets a new epoch and every machine is sent everything again. A copy
that wrote past that point first is not noticed: the others miss the changes whose numbers it gave
again. A machine that takes in a value that loses to the one it holds, and isn't the same, sends the
one it holds again: the sender doesn't have it. A build whose merge rules changed (the map tiles'
ranks) sends its whole copy to every machine again on its first start, and has each send theirs
again; a machine that comes back on another version is sent the whole copy again too, once. So two
copies merged under different rules end up the same. Entries go as they are, and merging them is order-free
and idempotent, so a machine passes on what it took in from a third one: two machines that can't
reach each other still end up the same through a third.

**Seals on the shared feed.** Every entry is signed by the machine that wrote it, so the machine its
stamp names is the one that wrote it, and no member can write in another's name. Each machine has a
feed key (Ed25519), made the first time it runs with its certificate authority and kept with the CA key (the Keychain on
macOS, a `0600` file elsewhere); its CA signs its name and the key's public half, and that binding goes
with every seal (`seal`: `{"k", "b", "s"}`, the public key, the CA's binding and the signature, base64).

A register's seal covers its collection, key, stamp, whether it is deleted and its value (compacted,
with `\u003c` and the like read as the characters they stand for, so a value sent with or without
HTML escapes checks the same); an add's covers its collection, key, element and stamp; removing an add
is sealed apart by the machine that removed it (`rmSeal`, over the add and the removal's time).

A
machine checks every entry it takes in against the CA it trusts for the machine the stamp names (its
own, or the one pinned when they joined) and leaves out one that doesn't check: a forged stamp, an
entry with no seal (from an older version, or passed on by one), or one from a machine it doesn't
know: not met yet, or removed, so a removed machine's new entries are left out wherever it is no longer
trusted. Each is a line in the audit log (`feed-drop`) and the service log, at most once every 10
minutes for each machine and reason, with how many were left out since. The rest of the batch is
taken in as usual, and only the entries taken in move this machine's clock.

A relayed entry keeps its
writer's seal and is checked against the writer, not the relay, so it is taken in only where the
writer's CA is known: the CA it pinned for a machine it joined, or, for a member it isn't linked with,
the CA in that member's record. Such a record was signed by a machine it is linked with: the member
itself once linked, or any member with `admin` scope that introduced it (see "Members and
introductions").

That CA is trust on first use: the first record this machine takes for a name sets
its CA, and a record never changes it, so a member that introduces a name before its real machine is
known here can choose that name's CA until the two are linked.

Every record that names another CA is
refused and shown (`member-conflict`), and once a name it isn't linked with is offered with two CAs,
it is disputed: it gets no CA from its record, so what is written in its name is left out; every
introduction token for the name is spent, and a join with one answers `409` ("this machine name is
disputed: an admin here must resolve it").

Only an admin on this machine settles it: `agentctl
machines resolve <name> --ca <fingerprint>` (`POST /local/machines/resolve {"name", "ca"}`, or `/admin/v1/machines/resolve`) keeps that
CA and drops the other (when the CA chosen came in the refused record, this machine writes and signs a
new record with only the name and that CA, never the refused one as it was written), and `agentctl machines remove <name>` removes the name.
Linking, a removal from another machine and a restart don't. The dispute is kept in `members.json`
with the name, audited once (`"action": "feed-unknown"`; a resolve is `"member-resolved"`), and shown
by `agentctl machines` and `GET /local/machines` (`"disputed"`).

So the entries of a machine the receiver can't reach still come in through the
others. When a machine learns a new member (a join, or a member record with a new CA), every machine
sends it everything again, so what it left out for not knowing the writer comes in; for a member
record, at most once every 5 minutes for each name.

`feed.db` keeps which entries (and which removals of adds) were made on this machine, and a machine
seals only those with its key: entries it wrote before it had a feed key (before it was in a
workspace) are sealed when it gets one, and entries it sealed under a CA or key it no longer has
(after `agentctl devices reset`) are sealed again. A restart alone seals nothing again: the CA signs
the key's binding afresh at every start, and a seal whose binding still checks against this machine's
CA, for its name and key, counts as its own. Either way they go to every machine again, and a
sealed copy of a write replaces an unsealed one.

Entries kept from before an upgrade to this version
(or changed by an older version since) have no such mark, whatever machine they name: one may have been
forged in this machine's name by another member while no one checked. Of those in its own name, the
ones on a short list of keys that mean the same whoever wrote them (a project's name, tool, account,
hat, order and tags, the ids projects became, the links), and its tombstones of such keys (one it
deleted), are sealed as they are, with their stamps, and marked adopted, apart from what it made: any member could have written them in its own name
anyway. A tag or link it took out (a removed add) isn't sealed so, since it may still show on other machines. Every other key, a new one included until it is put on that list or the other, may depend on
who wrote it (a machine's folders, its map tiles, the shared map view, workspace settings such as the
rules for where agents start) and is never sealed so. A write of a key on neither list is said once in
the service log (and fails the records' tests).

Instead, at every start while there are any, the
machine writes again, fresh and sealed, the folders and tiles it can tell are its own: a project
folder that is a folder on this computer, under its home folder (not the home folder itself) or in its
own `projects.json` from before the shared feed, and never `/`; a map tile that its own
`positions.json` still has at the same place; and a map tile it deleted (a tombstone in its name) while
`positions.json` has no spot for that agent and the feed, read again, has no tile there: it is deleted
again, sealed; and a folder of its own it removed, while the feed has that folder in no project now: the removal is sealed as it is, stamps kept, even when the folder is gone from this computer. A folder that was removed is never added back. The rest stays unsealed; the other machines keep the
copies they already have but count none of it as that machine's. What is left: a folder forged in
this machine's name before the upgrade, naming a folder of its own that does exist on it, is written
again as its own, and a forged project name, tag or link is sealed as this machine's.

In a workspace
with an older version, the older machine still takes in what the others write; the others leave out
what it writes until it is updated. A record only one machine may write (its own folders in a project)
and the agent map's "placed by the agent's own machine" rank count a write as that machine's only
when it is sealed (or written here).

A tombstone is dropped once every machine of
the workspace has confirmed it and it is at least 30 days old; a machine out of reach holds
tombstones back until it returns or is removed. A machine that joins a workspace keeps its feed, and
it merges into the workspace's: any machine may be the one that joins, and every batch is taken in as
it comes (each entry once its seal checks).

Three things keep a deleted value from coming back after its tombstone is dropped: a
machine's feed starts empty when it leaves a workspace or is removed from one; a copy from before a
machine left is refused (`410`), and a machine that gets `410` (removed while out of reach) starts
its feed empty and is sent everything again, losing its writes not yet delivered to any machine; and
members hold tombstones back while any of them hasn't confirmed them. The one case left, a machine
removed while out of reach that then joins another workspace with its old feed, is refused by the
join itself: it still lists its old members and is told to leave first.

While a machine's clock
readings are more than 5 minutes ahead of this machine's clock, the feed pauses both ways for it
(`409`, a line in the log once), so its clock can't drag this one along; a machine that refuses this
one's batches so is not sent the feed again for a minute.

A machine that answers
`404` keeps no feed (an older version, or one still starting): it is asked again after 30 seconds,
the wait doubling up to 5 minutes; any other refusal holds the feed for that machine for a minute.
Either hold ends at once when the machine's hello says it restarted or changed version (`started`,
`version`), or when it comes back from out of reach. The feed is only on `/node/v1`, so it needs a node certificate like every other
call between machines. Every deck keeps
one, in a workspace or not (a demo deck doesn't). When its feed starts empty because it left a
workspace or was removed, a machine keeps its own part: its projects with a folder on it (with those
folders, name, tool, account, hat, tags and aliases) and the links and map spots between its own
agents go onto the new feed, where a project with the name of one already there joins it. Emptying
the feed and writing that part back are one transaction in the feed's file, so a stop in between
can't leave the feed without them. Leaving is kept in `left.json` before it starts, so a machine
that stops part way finishes leaving when it starts again, and its feed starts empty once. A copy
that went stale (`410`) carries nothing: it may hold what the
others deleted since, and the workspace's records come back from them. On the first start with a feed, `projects.json`, `links.json`, `positions.json` (or the older
`map-views.json`) and `config.json`'s `onAway` come onto it once, adding only what isn't there yet: a project with the
name of one already on the feed joins it, with this machine's folders. `feed-import.json` in the
data folder says when; the old files stay as they were, as a backup, and are no longer written. A
broken `projects.json` is set aside and named in the log and in `feed-import.json`. Folders come in
the way the feed keeps them: in full, with `~` written as this machine's home folder. Every start
also rewrites this machine's own folders that a feed still holds as written (`~/dev/shop`, from a
build before this one), in their order; it does nothing once they are in full. Once the records
are on the feed, a `feed.db` that can't be opened doesn't send the deck back to the old files: it
shows them as they were and refuses every change to projects, links and the map (`503` for projects)
until the feed opens, with `feedProblem` in `GET /admin/v1/system` and a warning in `agentctl
doctor`. An older version run on the same data folder reads and writes the old files, which the feed
no longer reads: what it changes there doesn't show once the newer version runs again. A machine's
name is in every record (its folders, agents and tiles), so it is kept in `machine.json` in the data
folder from the first start with a feed; a host name that changes by itself doesn't rename the
machine, `machineName` in `config.json` does: at the next start, this machine's project folders,
its links and its map tiles move to the new name on the feed, in one change, before anything else
is written (if that fails, the next start tries again; `machine.json` keeps a rename begun and
the names it moves from until it finished, so a move whose new name wasn't kept is finished at the
next start; after that only the new name is kept). What other machines wrote under the old
name stays theirs. A
project's folders are kept per machine (`elsewhere` in `/admin/v1/projects`); its name, tool,
account, hat and tags are the same everywhere. A folder counts only when the machine it is on wrote
it, so another machine can't give this one a folder to start agents in, and this machine's own only
while each is a folder on this computer; at most 20 folders of each machine and 20 tags count. Two projects with the same name, made on two
machines while apart, become one: the one made first stays and the other's id becomes an alias of
it. Agent ids on the feed name the machine (`k3f9a2@studio`); each machine shows them with its own
tags. Ranks are not on the feed: an agent's rank is its machine's, sent with the agent.

**Acting on another machine's agent.** Every `/v1/agents/<id>@<tag>/…` call (answer, prompt and the
queue, interrupt, dismiss, resume, focus, rank, project; reading its queue too) is checked against the caller's scope on this
machine, then sent to the machine that runs the agent as the same call on its own id, over this
machine's connection (`POST /node/v1/act`), with who asked and the scope they hold here. There it runs
with that machine's normal checks, against the caller's scope (at most the scope this machine has
there; a machine older than 0.8.0 sends none, and its calls hold `act`): a token that may only act
here may only act there, and a `403` there says who asked (`mcp:planner@studio may act, this needs
admin`). When the reason is the machine, not who asked, the `403` says so and what to do: a machine
older than 0.8.0 is told to update agents deck there, and a machine whose own scope is too low is told
`agentctl devices scope <machine> admin`. The answer comes back as if the agent were here: the same status codes and errors (`409` for
an answer to a question that has moved on). A rank or project change runs the edit rule here, where
the calling agent is known, before it is sent.

**When that machine is out of reach.** A call that only makes sense now is refused at once: an
answer (the question may be gone by the time the machine is back), an interrupt, a prompt in any mode
but `queue`, a dismiss (it stops the agent), a resume, a focus and a handoff. The caller gets `503`
and words that name the machine and since when, the same on the web, MCP and Deck Link:
`{"error": "attic is out of reach since 14:02, so the prompt was not sent. Queue it instead (mode
queue): it waits up to 24 h and goes in when attic is back"}` (the time is the deck's own clock time,
with the date when it wasn't today; no time while the link hasn't decided yet; it is kept on disk,
`away/<machine>`, so a restart of this deck doesn't reset it). When the machine looks reachable and
the call still doesn't run, the words say what happened: it never left (out of reach, as above), it
left and no answer came back in time (it may or may not have gone in: check the agent first), or the
other machine answered `503` because it can't keep which calls ran right now (it was not run: try
again in a moment). Any other answer from that machine, such as its `403` when this machine is no
longer in its workspace, comes back as it is.

Every other call (a queued prompt, a queue cancel, rank, project, hat, move, attention, pet/hatch)
waits in this machine's outbox and the caller gets `202 {"waiting": "<machine>", "position": 2,
"key": "…"}` (an MCP tool says `waiting: <machine> is out of reach, …`, never that it was done). While
calls wait for a machine, a new one goes behind them even once the machine is reachable again, so
they reach it in the order they were made. They go out in order when the machine is back, and each
answer is kept under its key (`agentctl machines waiting` lists waiting calls and recent answers;
`agentctl machines cancel <key>` takes one back before it goes). A call waits 24 hours at most, by
this machine's clock: after that it is taken out unsent, and its answer is `504` `"<machine> was out
of reach for 24 h, so this call was not sent"`. At most 500 calls wait for one machine: one more is
refused with `"500 calls already wait for attic: cancel some with agentctl machines cancel, or wait
until it is back"`. Reading (`GET`) never waits: `503` while the machine
is out of reach. Both machines' audit logs record the call and who asked (`<caller>@<machine>`); a refused
call is recorded here only (`"status": 503`).
Only an id the deck makes and one of the API's calls for an agent are sent, without a query (no call
for an agent reads one): a path with a `?`, `#`, `%`, `..` or an empty part in it, or any other route,
gets `400 {"error": "bad path"}` and a forward line here (`"detail": "not sent: not a call for an
agent"`), and nothing goes to the other machine. The other machine reads what it gets with the same
rule, for one of its own agents (no tag: a call never goes on to a third machine): anything else gets
`400 {"error": "bad path"}` there, with a line (`"detail": "not run: not a call for an agent"`), and
does not run.

**Starting and restoring on another machine.** `POST /v1/agents` with `"machine"` (`agentctl new
<folder> --on <machine>`, MCP `start_agent` with `machine`, Deck Link `StartAgent`), and `POST
/v1/restore` for another machine's agents (`agentctl resume` and `restore` of an `<id>@<tag>`), are
checked against the caller's scope here (both need `admin`), then sent to that machine as the same
call, `POST /v1/agents` or `POST /v1/restore` (with that machine's own ids), over `POST /node/v1/act`
with who asked and their scope. They never wait in the outbox: starting or bringing back an agent
hours later would surprise, so while the machine is out of reach the caller gets `503` ("attic is out
of reach since 14:02, so it was not sent. Try again when attic is back"), and when the call went but
no answer came back in time, `503` saying it may or may not have run (check `agentctl ls`). There it
runs as any call from another machine: with the caller's scope, at most the scope this machine has
there (a machine whose own scope is `act` gets `403` and is told `agentctl devices scope <machine>
admin`). A start runs on that machine only: it is pinned there (`"machine"` set to that machine's
name), so a project with no folder there is refused, naming the machines that have one, and never
sent on; a start or restore that names a third machine (a `"machine"` other than the receiver, or an
id with a tag) is refused with `400`, and so is a body there that can't be read: the services there hold the same rule
themselves. A machine with an agents deck too old to take these calls answers `bad path`, and the
caller gets `502` saying to update it; a status from another machine that isn't a success or an error
status (400 to 599) is passed on as `502`. The first prompt goes with the start, and that machine types it
in once the agent is ready. The answer's id comes back as `<id>@<tag>`. Both audit logs have the
call: here a `forward POST /v1/agents to attic` line with who asked, there the call under the machine's
name and `asked by <caller>@<machine>`. Nothing else for a whole machine goes between machines: any
other route is `400 {"error": "bad path"}` as above. Resuming an ended agent (`POST
/v1/agents/<id>@<tag>/resume`) is a call for that agent, as above.

**Attaching to another machine's agent.** `agentctl attach <id>@<tag>` shows an agent that runs on
another machine in this terminal; `agentctl attach --view <id>@<tag>` only watches it. agentctl asks
its own service on the unix socket (`POST /local/attach?agent=&mode=&cols=&rows=` with `Upgrade:
deck-attach`; only the socket serves it, never the network listener), and the service opens one
HTTP/2 stream to the agent's machine (`POST /node/v1/attach`) on a connection it keeps for streams,
next to the link's own (which stays on HTTP/1.1): the same listener, TLS 1.3, both node certificates,
the other machine's CA pinned. A stream connection that answers no ping for 5 seconds is closed, with
its streams. No other port and no SSH: the deck holds no SSH keys. The agent's machine checks the stream as it
checks a call: with the scope of who asked here, at most the scope this machine has there. Watching
needs `view`. Typing needs `act`, as a prompt, an answer or an interrupt do: the terminal runs the
agent itself, not a shell, and when the agent exits, its terminal and the stream end, so keys reach
nothing an `act` caller can't already reach. Without `act`, typing is refused with `403` and agentctl
shows the agent read only. While watching, the screen is cut to the viewer's size and the agent's
window stays as it is; while typing, the viewer's size is the window's, as for any tmux client, and the
window goes back to tmux's own sizing when the last typing viewer leaves (and when the deck starts,
in case a stream was cut short). Ctrl-Q detaches (and Ctrl-C while
watching).

The stream is frames both ways: a type byte, the payload's length (4 bytes, big-endian) and the
payload. From the agent's machine: `H` (JSON `{"machine", "agent", "title", "typing"}`, first), `S` (a
screen: cols, rows, cursor x and y, 2 bytes each, then the lines with their colours, joined by `\n`),
`P` (a ping, at least every 5 seconds) and `E` (the end, saying why). From the viewer: `K` (keys), `R`
(its size: cols and rows, 2 bytes each, at most 500 by 200), `Q` (detach) and `P` (a ping every 5
seconds, from the viewer's machine). Each side checks
what it receives, and the viewer's machine checks both directions before passing a frame on: a screen
is at most 512 KiB (one past it goes without its colours), a frame from the viewer at most 4 KiB, at
most 200 frames a second (400 at once) either way, and at most 32 KiB typed a second (64 KiB at once;
agentctl slows a long paste down to that). Past a limit, the stream ends and both sides say why. A
screen goes out only when it changed, at most every 100 ms (a new size included). agentctl draws it on
the terminal's other screen and keeps only colours (`ESC [` digits `m`) and links (OSC 8: `ESC ] 8 ;
params ; URI`, printable ASCII, ended by `ESC \` or BEL) from it: any other escape sequence (one cut
short included), control character (C1 too) or invalid UTF-8 from the other machine is dropped, so it
can't retitle, reprogram or set the clipboard of this terminal. The words agentctl prints after the
stream (why it ended, the agent's title, a refusal) have their control characters dropped too, and
why it ended is at most 256 bytes. The stream ends, with a line saying why, when the agent ends, when
the viewer detaches or goes away, when nothing comes from the other side for 15 seconds or the
connection drops ("the link to attic dropped"), when either machine goes out of reach of the other,
and when either machine removes the other, or the owner narrows the viewer (within a second). A machine out of reach is refused at once
(`503`): a stream never waits in the outbox. The agent's machine serves only its own agents: a request
for an id with a tag is refused with `400`, and the route that opens a stream to another machine is on
the unix socket only, so a stream never goes on to a third machine. Both audit logs have it: the
agent's machine logs `"action": "attach <id>"` when it starts (`asked by local@studio: typing started`)
and when it ends, with why and, for typing, how much was typed (`typed 120 bytes in 14 frames`), and
every refusal (`refused: view, needs act`; refusals for too many streams at most once a minute per
machine, with how many were left out); the viewer's machine logs `"action": "forward attach
<id>@<tag>"` when it opens and ends.

**Colours.** Every screen draws a machine in the same colour, on every machine of the workspace:
the service picks it and screens draw the number they get (`color` in `GET /v1/machines` and
`/admin/v1/machines`, `machineColor` on each agent, Deck Link `MachineInfo.color` and
`Agent.machine_color`). Going through the machines' names in order (this one's included), each takes
the colour the FNV-1a hash of its name picks, modulo 8, or the next free one, so no two machines share a
colour up to eight. The palette, in order: 0 teal `#4FB3A6`, 1 yellow `#E8B94A`, 2 blue `#8FA8E8`,
3 pink `#D97BA6`, 4 green `#9BC46B`, 5 brown `#C98B6B`, 6 purple `#B48FE0`, 7 red `#E07A5F`. A colour
can change when a machine joins or leaves, so a screen keeps none.

**Where new agents start.** A start that names a machine runs there, and one with only a folder runs
on this machine. A project's agent, with no machine named, starts on one of the machines that have the
folder asked for (or, with none asked for, any folder of the project), picked in this order:

1. a tag of the project that the workspace sends to a machine (`startByTag`: `ios` to the laptop), the
   project's tags in their order;
2. the workspace's default machine (`startOn`);
3. this machine (the one the start was asked on);
4. the machine with the fewest agents running, as this machine knows them; then by name.

A rule only applies where the project has a folder: it names a machine, never a folder, and the folder
is always one the project has there. A machine out of reach is passed over, and `why` says so ("attic
(the workspace's default) is out of reach since 14:02, so: harbor has a folder on this machine"); when
every machine with a folder is out of reach, nothing starts (`503`). `why` is in the answer, MCP
`start_agent`'s result, both audit lines and `agentctl new`'s output. `startOn` and `startByTag` are
workspace settings on the shared feed (`PATCH /admin/v1/settings`, `agentctl machines start-on`), so
any machine of the workspace can write them: each machine reads them back checked, and a value that
isn't a machine's name (letters, digits, dots, dashes, underscores) or a valid tag is left out; a rule
naming a machine the workspace doesn't have never matches (`agentctl machines start-on` and
`startRules` flag it, and `why` says "home-1 is not known to this machine"), and a rename of a machine
moves the rules that name it. Nothing removes a rule by itself: a machine leaving or removed takes no
rule with it (each machine forgets it at its own time, and a deletion written by one would reach the
others still using the rules), and a machine that doesn't know a rule's machine may simply not have met
that member yet. `agentctl machines start-on --drop <rule>` removes one rule you name, as it was shown
(`"dropStartRules": [{"rule", "stamp"}]` in the patch); one written again since is skipped and named
(`dropSkipped`), and the answer names what went (`dropped`).

"A rule only applies where the project has a folder" doesn't protect you from another machine of the
workspace: any of them can add a folder of any project under its own name, and write a rule that sends
starts to itself. And the name a rule shows as its writer, though proven by the rule's seal, is only who wrote it,
not your consent. So **a rule only moves a start away from a project's folder on this machine when
this machine trusts it**, and that trust is kept on this machine (`placement-trust.json` in the data
folder, owner-only; one that doesn't parse is set aside and nothing is trusted, one that can't be read for
the moment trusts nothing and isn't saved over), never on the feed: a rule this machine wrote, or one the person here confirmed as
it was shown. `agentctl machines start-on --confirm` shows the rules and confirms exactly those it showed
(`"confirmStartRules": [{"rule", "stamp"}]` in the patch, with each rule's `stamp` from `startRules`); a
rule written again since it was shown is skipped and named in the answer (`skipped`). A rule is trusted
only while its register on the feed has the same stamp and the same value as when it was trusted, so a
rule written again, by any machine, needs confirming again. Renaming this machine keeps its trust in the
rules the rename moves, on this machine only: the other machines learn of a rename only from the rules
being written again, which anyone could write, so there a moved rule needs confirming again (the
renamed machine's log says so). A rule this machine doesn't trust still applies to a project with no folder on
this machine. `why` says whose name the rule's stamp carries, when, and whether it is trusted here ("the
workspace's new agents start on attic (written as attic at 14:02, trusted here)"), and says when a rule
was passed over because it isn't trusted; so does the audit line.
Placement never widens anything: the start on the machine picked is the same forwarded start, with the
caller's scope there (admin), and a start that another machine sent runs where it was sent, whatever the
rules on the receiver say.

**Restarting another machine's agent.** `agentctl restart <id>@<tag>` (`POST
/admin/v1/agents/<id>@<tag>/restart`) and MCP `restart_agent` with such an id restart it on its
machine: the restart goes there as `POST /v1/agents/<id>/restart` over `POST /node/v1/act`, with who
asked and their scope (admin, at most the machine's own there), and never waits in the outbox (`503`
while the machine is out of reach, as for a start). No listener takes that path: only another machine
of the workspace sends it, so boards, phones and the web can't, as with the rest of the management
API. The answer is the restart's result as that machine gives it (`restarting`, `skipped`, `failed`
and why, with `(on attic)` added), its words cleaned of control characters; `agentctl restart` doesn't
wait for it to finish there (`agentctl ls` shows when it is back). A restart that another machine sent
runs only on the agent it names here: one for an `<id>@<tag>` is refused (never goes on). Both audit
logs have it.

**Handing an agent over to another machine.** `agentctl handover <id>@<tag> [--folder <path>]
[--account <name>] [--force] [--yes]` (`POST /admin/v1/agents/<id>@<tag>/handover`, on this computer
only, admin) moves another machine's Claude agent here: its conversation comes over the link and
Claude resumes it here; its work comes through git. agentctl always prints the plan first: the folder
here it resumes in (the one `--folder` names, else its project's first folder here), the
conversation's file count and size (and about how much will be sent), this machine's free disk, the
branch and commit its work is on, and every reason the move would be refused that can be known before
anything stops (step 0). Without `--yes` it stops there and changes nothing; run it again with
`--yes` to move it. Flags go before or after the agent. The API needs a `folder`, or `"yes": true`
to take the project's folder here; `"plan": true` moves nothing and answers with the plan.
A folder where an agent of this machine is working is refused (`409`): one in the same repository
counts (the folder, a folder above or below it, another worktree of it), checked again right before git
touches the folder, and from then until the agent runs here no other handover puts an agent in that
repository. It is asked on the machine the
agent moves to, and every call is between the two machines, direct, with who asked and their scope
(admin on both: at most the machine's own scope there), so it never goes on to a third machine and
never waits for one out of reach:

0. `POST /v1/agents/<id>/handover/plan` (the plan, and the first step of every move): the machine
   the agent would leave checks it as for the export, asks git where its work stands, and answers
   with the conversation's file count, its size and an estimate of its archive's size (from packing
   the transcript's first 2 MB), reading no file whole and stopping nothing; its `refused` says when
   its own disk hasn't room to pack the archive (the estimate plus 1 GB). This machine adds its own
   checks: the caps, free disk (the conversation's size plus the estimate, or twice its size without
   one, plus 1 GB, less what moves arriving here now hold), the folder, a conversation already here.
   A machine too old for the plan answers `bad path`, said as "runs an older agents deck". A move
   with `"yes"` runs the plan first too, and any refusal in it refuses the move before step 1, so
   nothing stops on the other machine.
1. `POST /v1/agents/<id>/handover/export` `{"force", "again", "archive": true}`: an export without
   `"archive": true` (a machine from before the archive) is refused (`400`, "update agents deck on
   the machine it moves to") before anything stops. The machine the agent leaves checks it
   is a Claude agent it started (not a session started by hand, Codex or a shell), with a
   conversation; asks git where its folder's work stands, and refuses (`409`) while it has changes
   not committed or commits not pushed (`--force` moves it anyway, and that work stays behind);
   refuses (`422`) a conversation over the caps, with its size and the caps; refuses (`507`) when its
   disk hasn't room for the archive's estimate plus 1 GB, naming both; stops its Claude, waiting
   for it to finish writing; and packs the conversation into one tar.gz archive in its data folder
   (`handover/`), streamed to disk: the transcript (`<session>.jsonl`), the regular files in the
   folder beside it, then their list (`.files.json`: each file's path, size and SHA-256, hashed as it
   was packed). Never the Claude account's own files (credentials, settings) and never anything
   outside that session's files: every read goes through the account's projects folder with no way
   out of it, and a symbolic link anywhere in the conversation refuses the handover (`422`). The
   answer says `"packing": true` until the archive is ready; this machine asks again every 2 seconds
   with `"again": true` (which never starts an export) and then gets the manifest: the file count, the
   size unpacked, the archive's size and SHA-256, and the branch, commit and upstream it was on. At
   most 20000 files and 4 GB unpacked. The export belongs to the machine that asked: only it reads
   the archive and finishes it. While one holds (10 minutes after the last call for it, 6 hours after
   it was asked for at the most, and only while the agent is still ended there), another export of the
   same agent is refused (`409`); the agent resumed or restarted there ends it, and one that runs over
   6 hours ends with "expired: ran over its time". An export that ends removes its archive; archives left by a
   deck that stopped are removed when it starts.
2. `POST /v1/agents/<id>/handover/read` `{"archive": true, "offset", "max"}`: the archive, by
   offset, never by a path, at most `max` bytes at a time (64 KB to 4 MB; 512 KB when `max` is left
   out, as a machine from before sizes asks). This machine asks for 4 MB parts. A read changes
   nothing, so the machine the agent leaves runs it at once, beside other calls, and keeps neither
   its key nor its answer (unlike other calls from a machine, see "The outbox"): a part is never
   written to its disk. Every read keeps the export for another 10 minutes, so however long the
   transfer takes, it can't run out while it moves (up to its 6 hours); while this machine unpacks and
   starts the agent, it sends an `"again"` ask every minute for the same. A read answered `503` (that
   machine sends as many parts as it can now) is asked again after a quarter of a second, 40 times at
   most. A read without `"archive": true` (a machine
   from before the archive) is refused (`400`).
3. This machine checks the manifest (a session id, the caps, an archive no bigger than such a
   conversation packs into, a branch and commit git takes only as names) and refuses (`507`) when its
   disk has less free than the conversation's size plus the archive's size plus 1 GB, naming both,
   before anything is fetched. That room is held until the move ends, so two moves arriving at once
   are counted together. It fetches the archive into a staging folder beside the session in its Claude account and
   checks its SHA-256, then unpacks it there, one file at a time: only regular files (no links,
   devices or folders), each named as the transcript or a file under the session's folder (no `..`,
   no absolute path), once, and no more files or bytes than the manifest says, whatever a header
   claims; then the list, which every file unpacked must match, path, size and SHA-256. Only when
   all arrived whole are they renamed into place. A session already here (its transcript or folder, names compared without
   case) is never written over (`409`), except an agent moving back: this machine handed that session
   to the machine it now comes from, and no agent here holds it now. Then the old copy is set aside, and put back if the
   handover fails. Only then is the folder put on the agent's branch and commit, and only by
   fast-forward: the branch checked out when it is the agent's, else a branch of that name here that
   is behind the commit, else a new branch, only where origin's branch is at that commit exactly
   after `git fetch`. The fetch goes only to origin's URL, read once, over https or ssh. Nothing
   changes when the folder has changes of its own, or when the move can't be done: the answer says
   where the work is. A checkout or branch move that fails partway puts the folder's files back on
   the commit it was on; when git can't put them back, the answer says so (`git status` shows what
   changed). git runs with no system or global config, an empty HOME, no hooks and
   attributes from the empty tree (no `.gitattributes` picks a filter or driver), on the repository
   found at the check: its git folder, common folder and work tree are given to every run, so a
   `.git` file or `commondir` pointed elsewhere later changes nothing git reads. The runs that read
   or write the folder's files (status, and the checkout itself, by `git read-tree`) use a private
   git folder with the repository's objects and index but none of its config or
   `info/attributes`; the runs on the repository's own git folder only read or move refs, fetch and
   set the new branch's upstream. git stops when the repository's config, attributes, `.git` or
   `commondir` change between its runs. While the folder is put in place, its repository is held:
   no agent starts there on this machine, by any path (start, resume, restore, restart, or a start
   another machine asks for), with "a handover is landing in this repository: try again in a
   minute"; auto-restore tries such an agent again later. Before every git run the handover checks
   again that no agent of this deck works in the repository. What this doesn't stop: a process
   outside the deck that changes the repository's config and attributes and changes them back
   within one of the runs on its own git folder. Such a process already runs as the user, with
   their power over the folder, so the deck accepts that. A
   repository whose own config names a program (filters, diff or merge drivers, upload or receive
   pack, credential helpers, `core.sshCommand`, `core.fsmonitor`, `core.hooksPath`, includes, URL
   rewrites, `protocol.*`) or that has `.git/info/attributes` isn't touched, and neither is one
   whose index has an entry outside the work tree or in its `.git` folder (a path such as
   `web/../../x`, an absolute one, or a `.git` part in any case or spelling a file system takes for
   it), the same check the results reader makes, made again right before git writes files by the index; reading where the work stands refuses it too. On the machine the agent
   leaves, git only reads, through a private git folder with none of the repository's config or
   attributes. git 2.44 or later. Then the conversation resumes here as a new agent.
4. `POST /v1/agents/<id>/handover/done`: the machine it left takes it off its deck and removes the
   archive (refused unless the agent is still ended there).

The answer is `{"id", "from", "work", "left"}`: the agent's id here, the machine it left, what
happened to the folder, and (when step 4 failed) that it still shows there, ended. With `"plan":
true` it is `{"from", "plan": {"from", "folder", "files", "bytes", "estimate", "free", "work",
"refused"}}`, and `refused` lists every reason the move would be refused (empty when it would run).
Until step 4 the agent stays on the machine it left, ended and resumable, under its own id: while its
export holds it is never taken off the board there, whatever the time an ended agent stays
(`exitedTTLSeconds`). A handover that fails after the export takes out the files it placed here (the
staging folder and the archive in it) and tells the other machine (`handover/done` with
`{"cancel": true}`), which drops the export and removes its archive. The agent stays on that machine's
board as it was stopped, under the same id, for an ended agent's whole time counted from then, and
`agentctl resume <id>@<tag>` brings it back with its title and links; the error says so. When the agent
went in the middle of the move (taken off that deck, or resumed there), that machine answers `410`
with what happened, and the error says that instead. The machine the agent leaves keeps why its last
export of each agent ended, so a late call for it is told (`409` with the reason, or that `410`). A
plain `409` (that machine no longer holds the move, say because its deck restarted) makes the error
say to check `agentctl ls` on that machine instead of promising the agent stays there. A deck that
restarts gives each ended agent still within its time on the board the whole time again, counted
from the restart.
While the move runs, `GET /admin/v1/handovers` says how far it has got, and agentctl prints it: packing
there, then the bytes received of the archive's size and how fast (every 10 seconds, or at each whole
10%), then unpacking and starting here. Work that wasn't pushed stays
on the machine it left, and moves only with `--force`, which leaves it behind. Staged files left by a
crash are removed when the service starts. A handover still running holds a lock on its staging
folder and on a copy it set aside, so a deck starting meanwhile on the same Claude account leaves them
alone; a copy set aside with nothing in its place goes back. Words from the other machine are cleaned of control
characters before they are shown. No listener takes these paths. Both audit logs have the plan, the
first export ask and the done step. A read of the archive and an `"again"` ask write no line on
either machine when they run as asked; the machine the agent leaves decides that from the call it
decoded, and any of them refused or failed (an answer of 300 or more) writes its lines. A body that
gives a key twice is refused (`400`). Instead, the machine the
agent left writes one line when the export ends: how much of the archive was sent, of its size, and
how it ended, as it happened: handed over, cancelled (the move failed on the other machine), expired
(that machine sent no call for 10 minutes), packing failed, or ended (the agent was taken off this
deck, resumed or restarted here, or a Claude runs in its terminal again). Only
Claude agents move for now.

**Viewing another machine.** A machine can let the other machines of its workspace view it: its
dashboard, its agents and its settings, as it sees them. That needs a **view password**, set on the
machine itself by its owner. Without one, viewing is off, and that is how every machine starts. The
password is a second gate: it is only ever asked of a machine the link already let in (TLS 1.3 and its
device certificate), and it replaces neither.

- `agentctl machines view-password set` asks for it twice without showing it (`--generate` makes one
  and prints it once), `clear` turns viewing off, and `status` says whether one is set and since when.
  The Machines page has the same. They are `POST /local/machines/view-password {"password", "current"}`
  and `POST /local/machines/view-password/clear {"current"}` on the unix socket, and the same two under
  `/admin/v1` for the dashboard on `127.0.0.1`. Neither is on the network listener, so no other
  machine, board or phone can set or clear it, and no `/v1` call, Deck Link command or MCP tool does.
- **A password that is set is changed or cleared only with that password** (`current`). Without it, or
  with a wrong one, the answer is `403` and the audit log gets the refusal. The first password needs
  none. This is because "on this computer" includes every agent here, and a machine of the workspace
  can prompt those agents: without the question, one prompt would put another password in.
- **A forgotten password** is replaced with `agentctl machines view-password reset`, `POST
  /local/machines/view-password/reset {"password"}` (and under `/admin/v1`). It asks for nothing, so it
  is loud: every open view ends, no lock is lifted, the audit log gets `"action": "view-password
  reset"`, and for 24 hours `viewPassword` carries `"reset"` and `"resetBy"`, `agentctl doctor` has a
  line for it, and `GET /admin/v1/system` lists it in `workspaceProblems`.
- **The first password** asks for nothing either (there is none to ask for), so the owner is told the
  same way: for 24 hours `viewPassword` carries `"first"` and `"firstBy"`, with a line in `agentctl
  doctor` and `workspaceProblems` ("viewing was turned on ..."). A password set after the file was
  removed by hand is a first one.
- Both marks are kept in `view-attempts.json` (`"marks": {"reset", "resetBy", "first", "firstBy"}`),
  not with the password: no change, clear or new first password takes one away, `viewPassword` carries
  them also while no password is set, and only the 24 hours end them.
- What this does and doesn't stop: no other machine can set, change or reset the password over the
  network. A program that runs on the machine as its owner can reset it (and could delete the file, or
  read what a view shows directly). The view password does not protect a machine from a member that can
  get an agent on it to run a command. The reset makes sure the owner hears of it.
- A password has 12 to 256 characters, and no other rule.
- The machine keeps a verifier, never the password: `view-password.json` in the data folder
  (owner-only), `{"v": 1, "kdf": "pbkdf2-sha256", "iter": 600000, "salt", "storedKey", "serverKey",
  "set"}`. It is the SCRAM-SHA-256 verifier (RFC 5802,
  RFC 7677): `salted = PBKDF2-HMAC-SHA256(password, salt, iter)`, `storedKey = SHA-256(HMAC(salted,
  "Client Key"))`, `serverKey = HMAC(salted, "Server Key")`. The file alone opens no view: that takes
  the client key, and only its hash is kept. The salt is 16 bytes.
- A file that can't be read, or isn't a verifier this version can check with, means viewing is off,
  never open. The file is left exactly as it is (it is never set aside or written over by a read), so
  when it reads again viewing is on again with the same password. The log says so once. While it can't
  be read, the current password can't be checked, so `set` and `clear` answer `409`; only a reset
  replaces it.
- Setting, clearing and resetting are in the audit log as `"action": "view-password set"`,
  `"view-password clear"` and `"view-password reset"`, under `local` or `web`. The password is in no
  log.
- A new, cleared or reset password ends every view. It lifts no lock: wrong passwords stay counted, and
  only time takes them back.

*The check.* The password never crosses the link, and the viewing machine keeps none. It proves it knows
the password in two calls on `/node/v1`, both with its certificate and pinned to the viewed machine's CA:

1. `POST /node/v1/view/start {"nonce"}` with 24 random bytes. The viewed machine answers its salt, its
   round count and 24 random bytes of its own.
2. `POST /node/v1/view/open {"id", "proof", "by"}`, where `proof = clientKey XOR HMAC(storedKey,
   message)`. The viewed machine takes the proof apart with its `storedKey` and compares the hash of what
   it gets with `storedKey`.

`message` is one text, a field a line: `agents-deck view v1`, the viewing machine's name, its CA
fingerprint, the viewed machine's name, its CA fingerprint, the two nonces, the salt (the three in
base64) and the round count. Each side fills in the names and fingerprints from what it holds itself:
the viewed machine from the certificate the call came with and the CA it pinned for that machine, the
viewing machine from the CA it pinned for the one it views. So a proof made for one machine checks on no
other, a proof from one machine checks as no other's, and a proof seen once opens nothing later (the
viewed machine's nonce is new each time). The answer carries `signature = HMAC(serverKey, message)`: the
viewing machine checks it before it shows anything, so it knows the other side holds the verifier. A
viewing machine makes no proof for fewer than 600,000 rounds (what every machine keeps its verifier at)
or more than 5,000,000, and none for a salt that isn't 16 bytes: the viewed machine picks both, and one
that asked for less would get a proof to guess the typed password against at a fraction of the cost.
The slow hash runs on the viewing machine: a wrong proof costs the viewed one an HMAC and a hash.

*The view.* A right proof opens a view: a random token, kept in memory on both machines (the viewed one
keeps its SHA-256). It is for the calling machine's name and certificate only, and every call with it
looks that machine up again by its certificate first: it must still be in the workspace with that
certificate, not revoked or held, and hold `admin` scope here (the scope a machine joins with; what a
view reads are this machine's management pages). A view is read-only. Its times are read on the wall
clock, so the time a computer slept counts. It ends:

| when | why, as the audit log and the viewing machine say it |
|---|---|
| 15 minutes without a read | `idle` |
| 60 minutes after it opened, however busy | `ran out` |
| the viewing machine leaves (`view/close`) | `left` |
| the owner ends it (`agentctl machines views end`, or `POST /local/machines/views/end`) | `ended by the owner` |
| the view password is changed or cleared | `password changed` |
| the viewing machine is removed (here or by another member), leaves, is revoked or held, or its certificate no longer counts | `machine removed` |
| the viewing machine's scope here is lowered below `admin` | `scope lowered` |
| the same machine opens another | `opened again` |
| either service restarts | nothing is kept, so nothing is said |

One machine has one view of another, and at most 4 machines view one machine at a time. `agentctl
machines views` (`GET /local/machines/views`) lists them, and the machines locked out.

*What a view reads.* `POST /node/v1/view/read {"session", "what"}`, where `what` is one of the names
below. Each stands for a GET of this machine's own dashboard: the viewed machine asks the same query
that GET asks, as its dashboard would, and never sends it on to a third machine. No name has a command
behind it. The viewed machine then cuts the answer to
the fields listed in `domain/viewpass` (`reads.go`): a field that isn't listed there stays on the
machine, so a new field of a read is not shown until someone adds it. No read is let through whole. A
listed field keeps the type the list gives it: a plain one (a text, a number, a yes/no) is dropped when
it holds an object or a list, and one listed with fields is dropped when it holds a plain value. The few
that hold a list of texts or of pairs are marked (`name*`: `results`, `lines`, `tags`, `folders`,
`aliases`, `tools`, `colors`, `days`, `startByTag`), and tests hold every list against the Go types. The
management pages among them are asked with `admin` scope, which is why the viewing machine needs `admin`
scope here; a machine with less reads nothing (`403`).

| `what` | the read | left out |
|---|---|---|
| `state`, `map`, `accounts`, `machines` | `GET /v1/state`, `/v1/map`, `/v1/accounts`, `/v1/machines`: what a paired device with `view` scope gets | nothing today: every field of the four is listed, and a test keeps the lists in step with their types, so a field added later stays on the machine until it is listed |
| `system` | `GET /admin/v1/system` | the CPU numbers |
| `settings` | `GET /admin/v1/settings` | where the `agentctl` command is |
| `update` | `GET /admin/v1/update` | a running job, the release page |
| `agents` | `GET /admin/v1/agents` | where each tool was looked for |
| `projects` | `GET /admin/v1/projects` | nothing a project's page doesn't show |
| `devices` | `GET /admin/v1/devices` | serial ports, Wi-Fi and uplink details, jobs |
| `ports` | `GET /admin/v1/ports` | the ports' paths |
| `mcp` | `GET /admin/v1/mcp` | token hashes and marks, the MCP URL, where `agentctl` is |

In every read, the viewed machine's home folder at the start of a path is written `~`. Not readable
through a view at all: live sessions (`/v1/live`), diagnostics, logs, the audit log, the event streams,
jobs, firmware, Telegram and Bluetooth. An agent's results and its terminal keep their own calls
(`/node/v1/results`, `/node/v1/attach`). The first read of each name in a view is in the audit log as
`view-read <name>`; the ones after it are not, since a screen reads the state every few seconds. Each
read counts for the idle time, so a view that a screen keeps reading ends after 60 minutes, and one
whose screen was closed after 15.

*Wrong passwords.* They are counted in `view-attempts.json`, so a restart doesn't reset them:
`{"machines": {"<name>": {"wrong", "locks", "lockedUntil", "last"}}, "all": {"recent", "locks",
"lockedUntil", "last"}, "marks": {...}}`.

- Per viewing machine: the fifth locks that machine out for 15 minutes; each lock after it lasts twice
  as long, up to 24 hours. That is about 40 guesses on a machine's first day and 5 a day after.
- Across all machines together: 20 wrong passwords within an hour, or 50 within 24 hours, lock viewing
  for every machine, for 1 hour, then twice as long each time, up to 24 hours. The slower count is for
  guesses kept just under 20 an hour. `agentctl doctor` has a line from 25 in a day on. A member with admin scope can introduce new
  machines, and each new name would otherwise bring 5 fresh guesses. One machine alone stays under it
  (its own locks allow 15 wrong passwords in its first hour and about 40 in its first day, and fewer
  after).
- Only time takes a wrong password back: for each 7 days without one, the wrong passwords counted and
  the locks in a row are halved. A right password takes nothing back, and neither does a new, cleared
  or reset one. Waiting is never worth it: a machine that waits a week guesses less in a month than
  one that doesn't.
- While a machine is locked out, or every machine is, a check doesn't start (`429` with `retryAfter`
  and `until`, and `"all": true` when it is every machine), not even with the right password. A refused
  check is answered 300 ms late.
- A `view-attempts.json` that can't be read, or isn't what this version wrote, is never set aside,
  reset or written over. While it is so, every machine is locked out (`429`, `"all": true`), and it is
  read again at the next check; the log says so once. `agentctl doctor` has a line for it, and for
  viewing being locked for every machine. To start the count again, its owner moves the file away.
- To end a lock for every machine before its time, the owner moves `view-attempts.json` out of the data
  folder and restarts the service. A file that reads is read once, when the service starts, and kept in
  memory: moving it alone changes nothing, and the next wrong password writes it back. Nothing over the
  network or on the unix socket ends a lock.
- `GET /local/machines/views` carries `"all": {"lockedUntil", "wrong", "wrongDay", "unreadable"}`: until
  when no machine can view, how many wrong passwords came in the last hour and in the last day, and why
  the count can't be read.

*The audit log* of the viewed machine has, under the viewing machine's name: `view-open` (`200` with who
asked there, as `web@studio`; `401` `wrong password, 3 tries left`; `429` `locked until …`, at most one
line a minute while locked; `403` `refused: …` for a machine that may not view), `view-lock` (`429`, the
fifth wrong password, with until when), `view-lock-all` (`429`, the wrong password that locked viewing
for every machine, under the machine that sent it, with until when) and `view-close` (with why, and who
had opened it). No line ever has the password, a proof, a nonce, the
salt or a token.

*The viewing machine.* Its dashboard opens a view with `POST /admin/v1/machines/{name}/view
{"password"}`, reads through it with `GET /admin/v1/machines/{name}/view/{what}` and leaves with `POST
/admin/v1/machines/{name}/view/leave`. The password travels once, from the browser to this machine's
service on `127.0.0.1`; the service makes the proof, forgets the password and keeps the token in memory,
one view per machine viewed. A restart of either service ends the view. Before the view counts, the
viewing machine checks the other machine's signature: one that let the proof through without holding
the verifier is not read from. It makes no proof for a challenge with fewer rounds than every machine
keeps its verifier at (600,000), or with a salt that isn't 16 bytes: the machine asked picks both, and a
proof at fewer rounds would be cheaper to guess the typed password against. The viewing machine's audit
log has `view-open <name>` and `view-close <name>` under who asked.

*What the viewing machine lets through.* The machine viewed may be hostile: it knows its own password
and holds its own CA. So its answer to a read must be JSON, at most 4 MB, and goes through
`viewpass.Clean` before the dashboard gets it:

- it is cut to the same list of fields again, for every read; none is let through whole, so a field
  that machine added on its own is dropped at any depth, and a listed field of the wrong type is dropped:
  an object or a list where the list has a plain value, a plain value where it has fields;
- every text loses control characters, escape sequences, invalid UTF-8 and the characters that turn the
  reading direction around or draw nothing (U+202A to U+202E, U+2066 to U+2069, U+200E, U+200F, U+061C,
  U+200B, U+2028, U+2029, U+FEFF, the soft hyphen, the fillers and the tag characters U+E0000 to
  U+E007F); line breaks and tabs stay;
- a text is cut at 64 KB, a list at 2,000 entries, and a value a shape lets through as it is (the
  few marked `name*`) at 6 levels deep, 2,000 fields and field names of 128 bytes.

Text stays text: markup in it is not removed, and the dashboard must never make markup of it. None of
that machine's words reach the screen when it refuses: the sentence is the viewing machine's own, picked
by the status, and `why` is one of the fixed words a view ends with or nothing.

The view is of the machine it was opened on. The viewing machine keeps the CA fingerprint and the
certificate it held for it then; when that machine is removed (also when the removal comes from another
member), or the name is linked again with another CA or certificate, the view and its token are dropped
(`410`, `why` `"machine removed"`). Its lifetime is counted on the wall clock, so the time a computer
sleeps counts.

These three calls answer the dashboard only. On the unix socket they are `404`, so a script or an agent
on the viewing machine can't read through a view someone opened in the browser. This is not a wall
against a program running as the same user: it can ask for a dashboard login code on the unix socket and
then call as the dashboard. The password protects the viewed machine from the other machines, not a
user's own machine from its own programs.

**State and events.** `GET /v1/machines` says, per machine, whether it is `reachable` (with `rttMs`),
since when it isn't (`awaySince`), its version and how many calls wait for it; `/v1/events` sends
`event: machines` with the same body when that changes. With `onAway` `"ask"` (the default; a
workspace setting, the same on every machine, `PATCH /admin/v1/settings`; `"nothing"` turns it off),
it also sends `event: machine.ask` with `{"machine",
"since"}` once per absence, 10 minutes after a machine went out of reach.

Every other device (a board, a phone) gets `403` on `/node/v1`; none of it is on `127.0.0.1:7340` or
the unix socket. On a Linux machine with a firewall, port 7341 must be open for other machines to join
or reach it (on NixOS, `networking.firewall.allowedTCPPorts = [ 7341 ];`).

## Management API (`/admin/v1`)

The calls the Settings page, the tray app and `agentctl` use to run this computer's deck: settings,
boards, USB ports and flashing, updates and diagnostics.

**Where it is served.** On the unix socket, and on the loopback dashboard (`127.0.0.1:7340`) behind
the same session (cookie and page key), `Host` check and `Origin` check as `/v1`. **Never on the network listener**:
`:7341` answers 404 to every `/admin/` path, whatever the device's certificate or scope
(`TestAdminNeverOnNetwork`). No board or phone can change settings, flash, update or read diagnostics.

**No Deck Link counterpart, by design.** Boards never manage the computer, so none of these calls has
a `link.proto` command. They sit in their own table below, with paths that start with `/admin/v1`,
so the parity test (`TestEndpointParity`, which reads the `/v1` table above) is untouched; the
admin package checks this table against its own routes (`TestDocsListEveryCall`).

| method | admin path | body | result |
|---|---|---|---|
| GET | `/admin/v1/system` | – | `{"version", "platform", "install", "started", "boards": {"online", "total", "pending"}, "ports": {"new"}, "update": {"state", "version"}, "firmware_updates", "cpu", "configProblem", "tmuxProblem", "clockProblem", "feedProblem", "folderProblem", "workspaceProblems", "herdrMachines"}`: the tray app's status line. `herdrMachines` is there while `"herdrMachines": true` is in `config.json`: one `{"label", "reachable", "checked", "error"}` per machine saved in herdr that the deck reads through `herdr --machine`, from its last read (`checked` false before the first; `error` the last read's, while `reachable` is false); `agentctl doctor` prints each as a `herdr machine` line. `workspaceProblems` is there while something keeps the machines of this workspace from seeing the same state, one `{"detail", "fix"}` each: a machine that refuses this machine's shared feed (with both versions, or its reason when they match) or pauses it for the clock, no feed key here, a join that didn't finish (a machine with no certificate here), a member not linked here an hour after the latest of its record, this machine joining the workspace, and this machine first seeing it unlinked (since the service started), or whose join failed (with the error); the fix names the port from `deviceAddr`, a name offered with two CAs (`agentctl machines resolve`), and a leave that didn't finish (machines still listed after this machine left). `agentctl doctor` prints each as a `workspace` line with its fix. `folderProblem` is there while some of this machine's project folders on the shared feed can't be used, so agents working there are in no project: one that isn't a full path, or no folder on this computer (moved, deleted, a drive not there). It names each project and folder (`"project folders left out of the project list, so agents there are in no project: shop: ~/dev/shop isn't a full path"`); `agentctl doctor` warns about it too, as "project folders". `feedProblem` is there while the shared feed (`feed.db`) can't be opened after this machine's projects, links and map went onto it: they are shown as they were and can't be changed; `agentctl doctor` warns about it too. `clockProblem` is there while another machine's clock is more than 30 seconds ahead of or behind this one's (`"attic's clock is 2 minutes ahead of this machine's: ..."`), or clock readings are more than 5 minutes ahead and not taken in, another machine's or this machine's own (see "Clocks" under Machines); `agentctl doctor` warns about it too. `tmuxProblem` is there once tmux, which runs the agents, hasn't answered the deck for 30 seconds or more (`"tmux not answering for 3 minutes: ..."`): meanwhile agents keep the status they last had and nothing is typed into them; `agentctl doctor` warns about it too. It goes away when tmux answers. `cpu` is the CPU guard, absent while it is off: `{"available", "why", "percent", "busy", "since", "limit", "limitFrom", "block", "until", "next", "by", "setAt", "scheduled", "for", "hold", "held", "released", "peak": {"percent", "at"}, "slowed", "slowedByYou"}`. `limit` is the limit in use now and `limitFrom` where it comes from: `limit` (the plain limit), `schedule` (a block of the schedule, named in `block`, `"Mon 09:00-18:00"`) or `override` (a limit picked by hand, by `by` at `setAt`); `until` is when it next changes by itself and `next` the limit then (both absent when it doesn't); `scheduled` while the schedule is on. `percent` is the whole computer's CPU over the last minute (100: every core busy); `busy` once the average over `for` is over `limit`, until the last minute's average is 10 points under it; `since` is when the CPU went over; `hold` while queued prompts are held (starting agents never is) (busy, Hold on, not released); `held` the queued prompts waiting for it; `released` after Send them now, until the computer is calm; `peak` the busiest minute today; `slowed` the ids of the agents in background mode (`[]` for none), `slowedByYou` those of them slowed with Slow it rather than by the guard. `available` is false, with `why`, where the CPU can't be read: the guard then never holds anything |
| GET | `/admin/v1/settings` | – | every setting as one document: `startAtLogin` (`null` where there is none), `trayAtLogin` (Linux, when the tray app is installed), `notifications` (`off`, `attention`, `finished`), `sound`, `restore` (`ask`, `auto`), `updates` (`notify`, `auto`, `off`), `usageEverySession` (off by default: with it on, the deck's status line is in every Claude account's own `settings.json`, so sessions started outside the deck report their usage limits too; the status line it replaced is kept and still runs, and turning it off puts it back; a `settings.json` that changed can't be read is left alone and named in `message`), `pets` (Agent pets, on unless turned off), `stuckAfterMinutes` (an agent working or waiting with no status change for this long is `stuck`; default 30, 5 to 1440, or 0 for never), `countMessages` (count messages between Claude sessions as traffic; default true), `onAway` (`ask`, the default, or `nothing`: whether the screens ask what to do when another machine of the workspace is out of reach for a while; a workspace setting, kept on the shared feed for every machine, or in `config.json` on a deck without one), `startOn` (the machine new agents of a project start on when it has a folder there; `""`, the default, for the machine they are started from) and `startByTag` (`{"ios": "laptop"}`: the agents of projects with that tag start there), both workspace settings on the shared feed, naming machines of the workspace (see "Where new agents start"; `409` on a deck in no workspace, `400` for a machine it doesn't have or a bad tag, or a patch that would leave more than 50 tag rules, and then nothing in it is changed; a tag set to `""` or `null` in a patch goes), `startRules` (each of those rules as `{"rule", "tag", "machine", "by", "at", "stamp", "confirmed", "unknown"}`: `rule` its register, `startOn` or `startByTag/<tag>`; `tag` absent for `startOn`; `by` the machine its stamp names (the one that wrote it, as its seal proves; it never makes a rule trusted here), `at` when (Unix milliseconds), `stamp` the stamp itself; `confirmed` false for a rule this machine didn't write and nobody here confirmed, which never moves a start of a project with a folder here; `unknown` for a machine this machine doesn't know, with `note` saying so ("home-1 is not known to this machine: this rule never matches here"). `"dropStartRules": [{"rule", "stamp"}]` in a patch removes those rules, each only if it still has that stamp; the answer has `dropped` and `dropSkipped` (`[{"rule", "why"}]`). `"confirmStartRules": [{"rule", "stamp"}]` in a patch trusts those rules on this machine, each only if it still has that stamp; the answer has `confirmed` (the rules) and `skipped` (`[{"rule", "why"}]`)), `network`, `networkRunning`, `wifi.ssid`, `cli`, `cpuGuard` (`{"on", "limit", "for", "hold", "slow", "schedule", "override"}`, default `{"on": true, "limit": 80, "for": "2m", "hold": true, "slow": true, "schedule": {"on": false, "blocks": []}}`; `limit` 60 to 95, `for` `1m`, `2m` or `5m`; `slow`: while busy, the heaviest agent goes in background mode, macOS only; see `/admin/v1/cpu/slow/{id}`. `schedule.blocks` (at most 50) are `{"days": ["mon", …, "sun"], "from": "09:00", "to": "18:00", "limit": 60}`: other limits for parts of the week, on the computer's local clock, repeating every week; times on the half hour (`to` may be `"24:00"`), a `to` before `from` runs past midnight, limits 60 to 95 in fives, no two blocks covering the same time; `limit` is the limit for the rest of the week. `override` is `{"limit", "until", "by", "at"}`: a limit picked by hand, in use until `until`, then the schedule again; absent when there is none. The limit in use: an override not over yet, else the block covering now, else `limit`; looked at every minute) |
| PATCH | `/admin/v1/settings` | any of those keys; `"wifi": {"ssid", "password", "send"}` or `{"forget": true}`; `cpuGuard` with only the keys that change | `{"settings", "message", "restartNeeded", "sent"}`. A new `cpuGuard` applies at once. With the schedule on, `cpuGuard.limit` alone is a limit picked by hand (an override by `Settings` until the schedule's next change); with `schedule` in the same patch it is the limit for the rest of the week. `"override": {"limit", "until", "by"}` picks one directly (`until` at most a week ahead; without it, the schedule's next change, or the plain limit while the schedule is off); `"override": null` is Back to schedule; turning the schedule off ends an override. A refused schedule answers `400` with what is wrong, naming the blocks that overlap. The Wi-Fi password goes to the OS secret store and to boards on USB or Bluetooth; it is never returned, logged or audited. Start at login registers or removes the service (and the Linux tray app's autostart entry) after answering, since that restarts or stops the service |
| POST | `/admin/v1/restart` | – | `202`: restarts the service through what starts it at login |
| POST | `/admin/v1/cli` | `{"installed": true\|false}` | adds or removes `~/.local/bin/agentctl` (a link to this agentctl; never a file it didn't make) |
| POST | `/admin/v1/open-data-folder` | – | `204`: shows the data folder in the file manager on this computer |
| GET | `/admin/v1/agents` | – | `{"tools": [{"id", "name", "found", "on", "agents", "state", "detail", "note"}], "accounts": [{"name", "color", "default", "agents", "costUsd"}], "colors"}` |
| POST | `/admin/v1/agents/{id}/restart` | `{"force", "dry"}` (both optional) | `202` `{"id", "title", "result": "restarting"}`: the agent's Claude quits (a clean `/exit`; killed after 10 s, or at once with `force`) and **resumes the same conversation** (`claude --resume <its session id>`) in the same tmux session and slot, with the same id, title, folder, account and hat, so its connectors and tools load again. It runs detached, a second after the answer, so an agent can restart itself. **It never starts a new conversation**: `422` `"failed", "reason": "no session to resume"` (no session id or transcript) before anything is touched; a resume that fails (Claude quits on `--resume`, or comes up on another session) leaves the agent ended on its session, resumable, and its result is `failed`. `409` `"skipped"` for a working agent or one waiting on a question (unless `force`), an ended or lost one (`/resume` and `/v1/restore` bring those back), a shell, Codex (not yet), a simulated agent or a session the deck didn't start; `404` no such agent; `200` `"would restart"` with `dry`. Each outcome is in the audit log. Another machine's agent (`<id>@<tag>`) restarts on its machine, over the link (see "Restarting another machine's agent"); `503` while it is out of reach |
| GET | `/admin/v1/agents/{id}/restart` | – | the agent's latest restart: `{"id", "title", "result", "reason"}`, `result` `restarting` while it runs, then `restarted` or `failed`; `""` if it never restarted (`agentctl restart` waits on this) |
| POST | `/admin/v1/agents/{id}/handover` | `{"folder", "account", "force", "yes", "plan"}` (a `folder`, or `yes` to take its project's folder here; `plan` alone moves nothing) | `200` `{"id", "from", "work", "left"}`: another machine's Claude agent (`{id}` is `<id>@<tag>`) moves here: its conversation over the link, packed in one archive, its work through git (see "Handing an agent over to another machine"). With `plan`: `200` `{"from", "plan"}`, what the move would do and every reason it would be refused (`plan.refused`), nothing stopped or moved. `400` for an agent of this machine, no folder given and no `yes`, no folder of its project here, or a folder that isn't a full path; `409` while its work isn't pushed (unless `force`), while it is being handed over already, for a folder an agent here works in, or a conversation already on this machine; `422` for an agent that can't move (not a Claude agent the deck started, no conversation yet, a symbolic link in it, over 20000 files or 4 GB); `507` when this machine's disk has less free than the conversation and 1 GB more; `503` while that machine is out of reach; `501` in no workspace. Admin, this computer only |
| GET | `/admin/v1/handovers` | – | `{"moves": [{"agent", "from", "step", "sent", "total", "since"}]}`: the handovers arriving here now, oldest first: the agent (`<id>@<tag>`), the machine it leaves, the step (`asking`, `packing`, `sending`, `unpacking`, `starting`), and the bytes of its archive received of its size. agentctl handover prints it while a move runs. Admin, this computer only |
| POST | `/admin/v1/agents/restart-idle` | `{"dry"}` (optional) | `{"results": [{"id", "title", "result", "reason"}]}`: every idle agent that can restart is `restarting`, one at a time 3 s apart; the rest `skipped` or `failed` with why. One failing doesn't stop the others |
| POST | `/admin/v1/accounts/{name}/color` | `{"color"}` | `204`; `409` on a demo deck, which never changes your accounts |
| POST | `/admin/v1/accounts/{name}/default` | – | `204`: new agents start in this account, as `agentctl accounts default <name>` does; `404` for an account that isn't set up; `409` on a demo deck |
| GET | `/admin/v1/machines` | – | the dashboard's Machines page: `{"enabled": true, "name", "color", "version", "fingerprint", "machines": [...], "members": [...], "seen": [...], "words": {"away"}}`, the same as `GET /local/machines` (`agentctl machines`): this machine's name, colour, version and CA fingerprint, and per machine its state as in `GET /v1/machines` with `address`, `joined`, `lastSeen`, `scope` and `caFingerprint` (the CA it is linked with here), and `held` (`{"because", "since", "scope"}`) on a machine cut off here since the machine that introduced it was removed. `members` are the members of the workspace this machine isn't linked with yet, each `{"name", "state", "by", "addedBy", "caFingerprint"}` (`caFingerprint`: the CA in the record this machine holds for it; `state`: `joining` when this machine holds an introduction token for it, `expected` when it was introduced here and joins when it can, `member` when only another member's list has it). `seen` are decks heard on the LAN lately that aren't members, `{"name", "ca", "addresses", "at"}`. `removed` (only on a machine another one removed, until it joins a workspace again or leave runs on it) is who removed it and when, `{"by", "at"}`, from the removal record it took and checked; it is kept in `left.json`. A machine or member can carry notes: `returned` (each time the name, removed, came back with another CA on its introducer's word: `{"by", "caFingerprint", "wasCA", "at"}`), `conflicts` (records refused for naming another CA: `{"by", "caFingerprint", "at", "record"}`), `removedWith` (the CA it had here when its removal was taken) and `disputed` (since when the name was offered with two CAs, until an admin here resolves it); the newest five of each. `words.away` is what screens say for a machine that can't be reached ("out of reach"). Per machine, `view` says whether it can be viewed from here (`"on"`: it has a view password; `"off"`: it has none; `"old"`: its version is from before viewing; absent until it answered) and `viewing` is this machine's open view of it, `{"machine", "idle", "expires"}`, when there is one. `viewPassword` is `{"set", "since"}`: whether a view password is set on this machine, so the others can view it (see "Viewing another machine"); with `"reset"` and `"resetBy"` for 24 hours after it was reset without the old one, and `"first"` and `"firstBy"` for 24 hours after a first password turned viewing on (both also while no password is set). Without a network listener: `{"enabled": false, "why"}` (`/local/machines` answers `501`). These machine routes are the same handlers as `/local/machines…`, on the unix socket and the dashboard only |
| POST | `/admin/v1/machines/check` | `{"address", "code"}` | `{"name", "fingerprint"}`: the first step of joining on its own, before Join: the machine at `address` sent a CA that matches the fingerprint in the code, and its listener answers with a server certificate of that CA that hasn't expired: the same checks as Join's first step. The code is not sent, so it stays good for Join. `502` with why, said from your side (`nothing answers at attic.lan:7341: is agents deck running there, and is port 7341 open?`, no machine of that name, it doesn't answer, something other than agents deck answers there, another machine made the code, its name can't join); `400` without both |
| POST | `/admin/v1/machines/invite` | – | `{"name", "code", "expires", "port", "fingerprint", "addresses"}`: a one-time join code (`agentctl machines invite`); `addresses` is where other machines can reach this one (`host:port`, as said in every hello; empty when it doesn't know) |
| POST | `/admin/v1/machines/join` | `{"address", "code"}` | `{"name", "address", "scope"}`: this machine joins the workspace of the machine at `address` (`agentctl machines join`); `502` with why |
| POST | `/admin/v1/machines/remove` | `{"name"}` | `{"name", "told", "held"}` (`agentctl machines remove`); `held`: the machines it introduced here, cut off until confirmed (see "Removal and leaving") |
| POST | `/admin/v1/machines/confirm` | `{"name"}` | `{"name", "revoked"}`: lets back a machine held since the machine that introduced it was removed (`agentctl machines confirm`); `revoked`: it was revoked here by hand before it was held, and stays so; `409` with why (not held, not listed) |
| POST | `/admin/v1/machines/resolve` | `{"name", "ca"}` | `{"name", "ca"}`: a disputed name keeps the CA with that fingerprint and the other goes (`agentctl machines resolve`); `409` with why (not disputed, not listed, linked with the other CA, or a CA it was never offered with) |
| POST | `/admin/v1/machines/leave` | – | `{"left"}` (`agentctl machines leave`): the machines told. Linked with no machine, it only cancels the introductions under way and empties nothing shared; `"cancelled"` names them |
| POST | `/admin/v1/machines/view-password` | `{"password", "current"}` | `{"set": true, "since"}`: sets or changes this machine's view password (`agentctl machines view-password set`, see "Viewing another machine"). Only its verifier is kept. `current` is the password set now, needed when one is set: `403` without it or with a wrong one. `400` for a password under 12 or over 256 characters; `409` while the kept one can't be read; `501` on a machine that keeps none |
| POST | `/admin/v1/machines/view-password/clear` | `{"current"}` | `{"set": false}`: no machine can view this one (`agentctl machines view-password clear`). `403` without the current password or with a wrong one |
| POST | `/admin/v1/machines/view-password/reset` | `{"password"}` | `{"set": true, "since", "reset", "resetBy"}`: a new view password without the current one, for one that was forgotten (`agentctl machines view-password reset`). Every open view ends, no lock is lifted, and the owner is told for 24 hours (`workspaceProblems`, `agentctl doctor`) |
| GET | `/admin/v1/machines/views` | – | `{"views": [{"viewer", "by", "opened", "last", "expires"}], "locked": [{"viewer", "until"}], "all": {"lockedUntil", "wrong", "wrongDay", "unreadable"}}`: the machines viewing this one now, and the ones locked out after wrong passwords (`agentctl machines views`). `all` is the count across machines: with `lockedUntil`, no machine can view this one until then |
| POST | `/admin/v1/machines/views/end` | `{"name"}`, or `{}` for every machine | `{"ended"}`: how many views it ended (`agentctl machines views end [<name>]`). That machine needs the password again |
| POST | `/admin/v1/machines/{name}/view` | `{"password"}` | `{"machine", "idle", "expires"}`: opens this machine's view of that machine with its view password (see "Viewing another machine"). `idle` is how many seconds it may go without a read, `expires` when it ends at the latest. The password goes into one proof and is kept nowhere. From the dashboard only: `404` on the unix socket. `403` with `"reason": "wrong"` and `left` (tries before a lock); `429` with `retryAfter` (seconds) and `until` while this machine is locked out there, and `"all": true` when every machine is; `409` with `"reason": "off"` when that machine has no view password, `"old"` when its version is from before viewing; `503` when it is out of reach; `502` for anything else it refused. Never `401`, which on the dashboard means its own session ended |
| GET | `/admin/v1/machines/{name}/view/{what}` | – | one read of that machine through the open view: `what` is a name from the list under "Viewing another machine", and the answer is that read's JSON with only the fields a view may have. From the dashboard only. `410` with `why` when no view is open or it ended (ask for the password again); `400` for a name that isn't a read; `503` and `502` as above |
| POST | `/admin/v1/machines/{name}/view/leave` | – | `{"left"}`: leaves the view. It is forgotten here at once and that machine is told. From the dashboard only |
| GET | `/admin/v1/outbox` | – | `{"outbox": [{"machine", "waiting", "answers"}]}`: the calls waiting for each machine (`agentctl machines waiting`) |
| POST | `/admin/v1/outbox/cancel` | `{"key"}` | `204`: a waiting call won't go (`agentctl machines cancel`); `404` when it went already |
| GET | `/admin/v1/projects` | – | `{"projects": [{"id", "name", "folders", "folder", "paths", "path", "tool", "account", "hat": {"shape", "color"}, "tags", "elsewhere": [{"machine", "folder"}], "aliases"}], "tools", "canStart"}`: what you start agents in (on the shared feed, the same on every machine of a workspace; a demo deck keeps `projects.json` in the data folder), each one or more folders (at most 20 on each machine). `folders` are this machine's, `elsewhere` the project's folders on the other machines; a project may have none here. `tags` are short words (at most 20, each 1 to 32 of `a-z`, digits, `-`, `.`, `_`). `aliases` are the ids of projects with the same name, made on another machine, that became this one: an agent set to one is in this project, and the id works wherever a project's id does. `id` stays the same through renames. `folders` are as written (`~/` allowed) on a demo deck; on the shared feed each machine keeps its own in full, with `~` written as its home folder and no trailing slash (a folder another machine wrote is shown as that machine wrote it, never expanded here). `paths` are the folders in full; `folder` and `path` are the first, where agents start by default. `tool` is `claude`, `codex` or `shell` (empty: claude), `account` a Claude account (empty: the default), `hat` empty for the folder's own; `canStart` is false where this service can't start agents (demo mode). Each agent on `/v1` carries the project it works in (`project`, `projectFolder`): the deepest project folder that holds its working folder. A folder belongs to one project; a `projects.json` from an older version where two projects list the same folder still loads, and the first in the list gets that folder's agents |
| POST | `/admin/v1/projects` | `{"name", "folders", "tool", "account", "hat", "tags"}` (`"folder"` alone: one folder) | the project as kept. Repeated folders are dropped; tags are trimmed, made lower case and kept once. `400` for an empty or long name (40 characters), no folder or more than 20, a bad tag or more than 20, a folder that isn't a full path to a folder on this computer (`~/` is allowed), an unknown tool, account or hat; `409` for a name that is taken (names compare without case), or a folder another project has already (the error names it; `~/` and the full path are the same folder). A folder inside another project's folder is fine: its agents are the deeper project's |
| GET | `/admin/v1/projects/{name}/today` | `{name}` is the project's name (any case) or id | `{"project": {"id", "name"}, "since", "folders": [{"folder", "path", "agents": [{"id", "name", "status", "worktree"}], "activeMin"}]}`: the project's day so far. `since` is midnight on this computer's clock. A folder per project folder, in the project's order (`folder` as written, `path` in full), with the agents working in it now, in the deck's order: the agents whose project folder it is (the deepest wins, as on `/v1`). `worktree` is the git worktree inside the folder an agent works in, relative to it (omitted for the folder's own checkout). `activeMin` is the minutes the folder's agents spent `running` today, agents removed today included, from the status changes the service saw (it reads no transcripts). `404` for an unknown project |
| POST | `/admin/v1/projects/{name}/{action}` | `{name}` is the project's name or id. `update` the whole project (it may change its name, not its id; refused like adding it, `409` for a folder another project has; `folders` are this machine's, the other machines' stay; without `tags` the tags stay); `remove`; `start` `{"prompt", "tool", "account", "folder"}` | `update`: the project; `remove`: `204`; `start`: `202` `{"id", "project", "folder", "tool", "prompted"}`: starts an agent in the project's first folder on this machine (`folder` picks another of its folders; `400` for one that isn't, and for a project with no folder on this machine, naming the machines that have one) with the project's tool and account (`tool` and `account` pick others for this agent), titled with the project's name, and sends `prompt` once it is ready. `prompted` says a first prompt will be sent; it is sent after the answer, as MCP `start_agent` sends one, as the caller's `POST /v1/agents/{id}/prompt`: typed in once the agent is ready. While the agent starts, the prompt waits in its queue (the queue file), so a deck restart in that time doesn't lose it: the next deck types it in once the agent is idle. If the agent asks something first (trusting the folder) or isn't ready in a minute, the prompt goes in its queue instead and is typed in once the question is answered and the agent is idle; the service log says `first prompt queued` and why. Only an agent that quit, or a send that fails, gets none, and the log says `first prompt not sent` and why. `503` where agents can't be started |
| GET | `/admin/v1/devices` | – | `{"devices": [{"id", "name", "kind", "scope", "state", "online", "connection", "port", "type", "board", "model", "firmware", "wifi", "update": {"version", "how", "ready", "note", "source"}, "job", "uplinkPref", "uplinks": [{"via", "state", "detail"}], "bluetooth", "hasBluetooth", "bleState", "boardUplink", "uplinkNote", "chip", "status": {"state", "text", "latest", "how", "ready", "note", "source"}, "fileVia", "fileNote"}], "latest", "releaseKey", "ota", "catalogError"}`. `status` is a board's one line about updates: `state` `update` (a newer release this build can install; `how` `usb`, `wifi`, `bluetooth` or `unplugged`, `ready` when it can be installed now, else `note` says why), `local` (a build made on this computer, in `firmware-builds`, newer than what the board runs and than a release this build can install, with or without a release key; `how`, `ready` and `note` as for `update`: `usb` writes its full image, `wifi` sends its app image, so a build without one is not `ready` on Wi-Fi), `current`, `newer` (it runs something newer than the latest release, such as a development build), `own` (a version that isn't a release's), `nokey` (a newer release, but this build has no release key), `error` (the release list couldn't be read; `text` says why), `unlisted`, `unknown` or `checking`; versions compare by semver precedence (`0.2.0-dev.4` < `0.2.0-dev.10` < `0.2.0`); `source` says where `latest` comes from, `release` or `local`. `fileVia` lists how a firmware file picked on this computer would reach the board now (`usb`, `wifi`), `fileNote` why it can't. `connection` is the uplink in use (`usb`, `wifi`, `bluetooth`, `network`); `uplinks` lists every way a board reaches the computer now (`via` `usb`, `wifi`, `bluetooth`; `state` `in use`, `standing by` (another uplink is in use), `connecting` (waiting for it to come in range; `detail` says why the last try failed), `not used` (its preference), `not connected` (Wi-Fi, for a board paired for it), `off`); `bluetooth` is true for a board added over Bluetooth here; `hasBluetooth` for a board whose firmware has it. `bleState` (`not supported`, `in setup`, `paired`, `connected`) and `boardUplink` (`auto`, `wifi`, `ble`) are what the board says in `NetStatus`; `uplinkNote` says what went wrong sending it its preference |
| POST | `/admin/v1/devices/{id}/{action}` | `approve`, `revoke`, `remove`; `scope` `{"scope"}`; `rename` `{"name"}`; `wifi` `{"ssid", "password"}`, `{"forget": true}` or `{"useDefault": true}`; `update` `{"version", "source"}`; `uplink` `{"uplink": "auto"\|"wifi"\|"ble"}` | `204`, or for `wifi` `{"sent", "message"}`, for `update` `202` and a job. `rename` changes the name Settings and `agentctl` show; the id stays. `update` flashes a board on USB through its registered port and offers a board on Wi-Fi the update over the air; a board only on Bluetooth gets `409`. `source` `local` installs a build made on this computer (`version` empty: the newest for the board), checked again first (`409` when its files no longer match its manifest, or on Wi-Fi without an app image); `release` a release's; empty, whichever the board's `status` offers. `uplink` `ble` needs the board added over Bluetooth first |
| POST | `/admin/v1/devices/{id}/firmware-file` | the file itself (`application/octet-stream`, at most 32 MB); `X-File-Name` names it | a firmware file picked on this computer, read before anything goes to the board: `{"file", "name", "size", "sha256", "kind", "chip", "version", "project", "via", "board", "chipChecked", "device"}`. `kind` `app` (an app image, sent over Wi-Fi) or `full` (bootloader, partition table and app, written at `0x0` over USB); `via` is how it would be installed; `version` is the app's own when it reads as one. `400` for a file that isn't an ESP32 image, is for another chip than the board's, is the wrong kind for how the board is connected, or an app image bigger than an app slot; `413` over 32 MB; `409` when the board isn't on USB or Wi-Fi. Kept an hour for the install |
| POST | `/admin/v1/devices/{id}/install-file` | `{"file", "version"}` (`version` when the file doesn't say one: what the firmware reports) | `202` and a job (`kind` `board-update`, `file` the file's name): over Wi-Fi the board is offered the file as that version, as `agentctl link update --image` does; over USB the flasher writes it at `0x0`, as `agentctl flash` does. The file isn't checked against a release signature (it is the owner's choice on this computer, also in a build without a release key); the board checks what it always checks. `409` while the board updates or when it isn't connected that way any more |
| POST | `/admin/v1/pair` | `{"name", "scope"}` | a one-time pairing code, as `agentctl pair` gives |
| GET | `/admin/v1/ports` | – | `{"ports": [{"id", "path", "vid", "pid", "likely", "state", "registered", "device", "job"}]}`, states `new`, `registered`, `connected`, `busy`, `flashing`, `unplugged`, `ignored`, `other`. Listed from the system's USB ids: **no port is opened to list it** |
| POST | `/admin/v1/ports/{id}/{action}` | `register`; `identify`; `flash` `{"board", "version", "source"}`; `forget`; `borrow` `{"seconds"}`; `return` | `register` is "yes, it's mine" (`config.json` `link.ports`). `identify` and `flash` answer `403` until the port is registered. `identify` answers from the board's Deck Link session when one is live, else borrows the port from the Deck Link manager and asks the ROM bootloader: `{"source", "chip", "flashSize", "candidates", "local"}` (`local`: the newest builds made on this computer that fit the chip and flash, or the board's own). `flash` with `"source": "local"` writes the full image of a build made on this computer at `0x0`, checked again first, and only on a board whose chip is known (identify, or the agents deck firmware on it) and matches; otherwise `flash` downloads and checks the image, borrows the port, writes it at the manifest's offset and hands the port back so the board pairs: `202` and a job; one at a time per port. `forget` stops using a registered port, or marks a new one "not mine". `borrow` lends a registered port to another program on this computer (`agentctl flash` opens it itself): the deck closes it (`204` once closed, `409` while the service uses it) and opens it again on `return` or after `seconds` (at most 30 minutes, the default) |
| POST | `/admin/v1/ports/{id}/firmware-file` | the file itself (`application/octet-stream`, at most 32 MB); `X-File-Name` names it | a firmware file picked on this computer for a board with no agents deck firmware yet, read before anything goes to the board; the same answer as the device call, with `port` set, `device` empty and `via` `usb`. Only a full image is taken (bootloader at the chip's bootloader offset, partition table at `0x8000`, app), checked against the chip the port's bootloader answered at `identify`: its chip, and a flash size the board has. `400` for an app image (it only starts where a bootloader and a partition table already are, and the bootloader can't say whether they are), another chip, or an image bigger than the board's flash or built for more; `409` before `identify`, when another USB device is on the port since, while it is written to, or when the board runs agents deck (use the device call); `413` over 32 MB. Kept an hour for the install |
| POST | `/admin/v1/ports/{id}/install-file` | `{"file"}` | `202` and a job (`kind` `flash`, `file` the file's name, `port`): borrows the port, writes the file at `0x0` and hands the port back so the board pairs. Not checked against a release signature (also in a build without a release key); `404` for a file picked for another port or no longer here, `409` as for `firmware-file` |
| GET | `/admin/v1/bluetooth` | – | `{"available", "why", "helper", "radio", "scanning", "restarts", "lastError"}`: `helper` is `none` (this computer has no Bluetooth helper: "Bluetooth isn't available on this computer yet"), `starting`, `running` or `restarting`; `radio` is `on`, `off`, `unauthorized` (not allowed in the system's privacy settings), `unsupported`, `resetting` |
| POST | `/admin/v1/bluetooth/scan` | `{"on": true\|false}` (on when left out) | `204`; `503` with `why` when Bluetooth isn't available. Starting a scan forgets the boards seen before |
| GET | `/admin/v1/bluetooth/boards` | – | `{"boards": [{"id", "name", "rssi", "board", "model", "boardId", "firmware", "setup", "device", "added"}], "scanning", "available", "why"}`: the boards seen since the scan started, strongest first. `setup`: not bonded, ready to be added; `device`: already one of your devices; `added`: added over Bluetooth here |
| POST | `/admin/v1/bluetooth/boards/{id}/add` | `{"scope": "view"\|"act"}` (the setting for new boards when left out) | `202` and a job (`kind` `bluetooth-add`): stages `connect`, `passkey` (only for a board in setup: "Type the code shown on deck-1a2b3c into the window this computer opens.", sent once the helper is connected and has asked for TX, which is when the computer opens its window), `connected` (the link is encrypted; the deck checks with the board), `done` with `device`; or `failed` with the reason (wrong code or cancelled, the code not typed in time, the board dropped the link, refused by a board paired with another computer, timed out connecting, not confirmed by the board's USB or Wi-Fi session, another board's `Hello`, revoked) |
| GET | `/admin/v1/firmware` | – | the latest release's boards: `{"version", "boards": [{"board", "name", "chip", "types", "usb", "flash_size", "wifi", "ota", "picture", "version"}], "releaseKey"}` |
| GET | `/admin/v1/firmware/builds` | – | firmware built on this computer, in the data folder's `firmware-builds`: `{"dir", "builds": [{"board", "name", "chip", "types", "file", "size", "sha256", "flash_size", "ota", "wifi", "version", "added"}], "skipped"}`, by board and newest version first; `skipped` says which manifests in the folder were left out and why (a file missing, a size that doesn't match). Read from the folder, never from the network |
| POST | `/admin/v1/firmware/builds` | `multipart/form-data`: `manifest` (the board's `agents-deck-<board>-<version>.manifest.json` as the release script writes it, its `agents_deck` part, or its entry in `firmware-manifest.json`), `full` (`.bin`), `app` (`.app.bin`, when the manifest lists one); at most 66 MB | `200` and the build, kept in `firmware-builds` (one of the same board and version is replaced), as `agentctl firmware add` sends it. `400` unless every check passes: the board is a folder name and the version a semver of at most 23 characters, the manifest's file names are `agents-deck-<board>-<version>.bin` and `.app.bin` and its offset `0x0`, each image has the size and SHA-256 the manifest says, the full image is a full image and the app image an app image (the same reading as `firmware-file`), both for the manifest's chip, the full image for its flash size. `413` over the limit. Names in the folder come only from a manifest that passed these checks |
| DELETE | `/admin/v1/firmware/builds/{board}/{version}` | – | `{"removed": [versions]}`: removes a build made on this computer; `version` `all` removes every build of the board. `404` when there is none; board and version must be names as above |
| GET | `/admin/v1/jobs` | – | `{"jobs": […]}`, newest first (kept in memory, the last 50) |
| GET | `/admin/v1/jobs/{id}` | – | `{"id", "kind": "flash"\|"board-update"\|"app-update"\|"bluetooth-add", "state": "running"\|"done"\|"failed"\|"cancelled", "percent", "stage", "message", "error", "bootHelp", "steps", "done", "total", "file", "source"}` (`source` `local`: a build made on this computer) |
| POST | `/admin/v1/jobs/{id}/cancel` | – | `202` |
| GET | `/admin/v1/events` | – | Server-Sent Events: `job` (a Job, on every change), `system` (as `GET /admin/v1/system`, every 10 seconds and after a job ends) and `telegram` (`{}`, no names: a chat asked for approval, was approved or denied, or an alert opened or closed; read `GET /admin/v1/telegram` again) |
| GET | `/admin/v1/update` | – | the updater's state (`state`, `current`, `version`, `notes`, `message`, `install`) plus `mode`, `checked`, `releaseKey`, `job` |
| POST | `/admin/v1/update/check` | – | reads the latest release now, then downloads it in the background so it is ready |
| POST | `/admin/v1/update/apply` | – | `202` and a job: download if needed, then install; the service and the app restart |
| GET | `/admin/v1/mcp` | – | `{"tokens": [{"name", "scope", "created", "lastUsed", "revoked"}], "url", "agentctl"}`: the MCP tokens (never their secrets or hashes), the HTTP endpoint (`http://127.0.0.1:7340/mcp`) and the agentctl the stdio transport runs |
| POST | `/admin/v1/mcp/tokens` | `{"name", "scope"}` (`scope` `act` when left out) | `{"token", "name", "scope", "url", "commands": {"http", "stdio"}}`: a new token, `adk_` and 64 hex digits, returned this once (only its SHA-256 is kept), with the `claude mcp add` commands for both transports. `400` for a bad name or scope, or an active token of the same name |
| POST | `/admin/v1/mcp/tokens/{name}/{action}` | `revoke` or `remove` | `204`: `revoke` stops the token at once (it stays listed, revoked, with `revokedAt` and `revokedBy`; its hash is dropped, and a call with it is told it was revoked); `remove` forgets it. `404` for no such token |
| GET | `/admin/v1/diagnostics` | – | `{"report", "log", "uptime", "agents", "boardsOnline", "boards", "dataDir", "logFile"}`: the report holds versions, the platform, counts and board models; the log's last lines, and an update check's error, have keys and tokens (the same ones the deck leaves out of prompts and answers; a PEM or PGP private key block goes whole), home paths, folders, quoted text, agent, device, account, user, host and network names and addresses left out. `dataDir` and `logFile` are for this computer's page, not the report |
| GET | `/admin/v1/telegram` | `?bridge=<id>` and `?recent=1` (both optional) | `{"bridges": [{"id", "on", "bot", "botName", "userId", "userName", "agent", "agentTitle", "pending", "held", "heldMessages", "heldSince", "waiting", "ignored", "error", "errorSince", "retryAt", "inbox", "pairUntil", "recent"}]}`: the Telegram bridges (`on`: a token is stored and its poller runs; `botName`: the bot's display name; `agentTitle`: the linked agent's title, last known, kept after it ends or leaves the deck; `held`: batches held while no running agent is linked; `pairUntil`: while a pairing code waits, when it runs out; `errorSince` and `retryAt`: with `error`, when it started and when the bridge tries again; `ignored`: messages from accounts that aren't paired, since the service started). With `recent`, each bridge's 10 newest deliveries, `[{"at", "agent", "summary", "snippet", "from", "files", "problems", "queued", "position", "wasHeld", "unsure", "dropped"}]` (`unsure`: the service stopped while sending it, so it may not have arrived, and the chat was told so; `dropped`: not a delivery, held messages dropped then). Each of a bridge's `chats` has `members` (a group's member count as Telegram last said, on `/link` or `check`; never asked on a page load), `approval` (`approved`; anything else, or none, waits for approval and keeps nothing), `requestedAt`, `approvedAt`, and `fromId` and `fromName`: the account that asked. `blocked`: each sender ignored now with no open alert (acknowledged, or denied), in the same shape, soonest to lift first; only here, never on `/v1`. `alerts`: each open alert, oldest first, `{"key", "name", "fails", "total", "tries", "last", "ignoredSince", "ignoredUntil", "alertAt"}` (`fails`: tries in the last hour; `tries`: the last 6 try times, for `bot` those in the last hour, at most 500); `key` is `user:<id>` (an account), `chat:<id>` (a group) or `bot` (more than 20 failed tries in an hour from anyone). Never a token. The same as `GET /local/telegram` on the unix socket (`agentctl telegram`) |
| POST | `/admin/v1/telegram` | `{"op", "bridge", "token", "agent", "userId", "chat", "sender"}`: `op` is `setup` (with `token`), `pair`, `link` (with `agent`), `unlink`, `check` (a group, with `chat`), `approve`, `deny`, `ack` (with `sender`, optional), `drop` (with `chat`: only that chat's), `forget` (with `chat`), `user` (with `userId`), `retry`, `off` or `remove`; `bridge` may be left out while there is one; `chat` (a chat's title or Telegram id) names the chat for `approve` and `deny`, and may be left out while one chat waits | the bridge, as in the GET, plus `pairCode` after `setup` or `pair`, `delivered` (held batches that went) after `link`, `dropped` (messages) after `drop`. `setup` checks the token with Telegram first; `400` for a refused token, `409` for a bot another bridge uses; `link` gives `404` for no such agent and `409` for an ended one or a chat that waits for approval. `approve` lets a waiting chat in (a private chat pairs the account that sent the right code) and `deny` removes it, each answered with `chat`, and the chat is told while the bridge runs; `409` when no chat waits or the named one is already approved, `400` when several wait and `chat` is left out. `drop` with `chat` drops only that chat's held messages (`dropped`, and that `chat`). `forget` takes a group the bot was removed from off the list, with what it held (`409` for a chat that is still the bot's: unlink it instead); what it delivered stays in the inbox. `check` asks Telegram again whether the bot is an admin of a group and how many members it has (`503` when Telegram can't be asked, `409` while the bridge is off). `ack` closes the open alert of `sender` (a key from `alerts`), or every open alert without it; `409` when there's none. The three exist only here and on the unix socket, never on the network listener, and no MCP tool calls them. `unlink` holds what comes next until a link; `drop` deletes the held batches from this computer (text and files; they stay in the Telegram chat) and leaves a `{"at", "dropped", "summary"}` entry in `recent`; `retry` tries Telegram again now; `off` removes the token and keeps the bridge; `remove` deletes the held batches and forgets the bridge, its token and its pairing (what was delivered stays in the inbox) |
| GET | `/admin/v1/cpu` | `?top=N` (optional) | `{"budget", "last1", "last10", "last60", "sinceStart", "machine", "top"}`: the service's CPU use, each span `{"minutes", "percent", "service", "children", "helpers": [{"program", "runs", "percent"}]}` in percent of one core (the helpers: the programs it runs with a time limit, biggest first). A span shows once the service has run that long. Over the budget (2%) for 10 minutes, the log says so, at most every 10 minutes. `machine` is how busy the whole computer is, in percent of all its cores (100: every core busy): `{"available", "why", "cores", "now", "last1", "last2", "last10"}`, `now` the last 5 s, each average once there are readings that far back; `available` is false, with `why`, where nothing reads it (only macOS, Linux and Windows do) or there is no reading from the last 15 s. With `top`, `top` is `{"available", "why", "users": [{"kind", "name", "agent", "percent", "processes", "commands"}]}`: the N biggest users (at most 50), in percent of the whole computer, from one `ps` run for this request. `kind` is `agent` (every process on the agent's terminal; only agents the deck started and Claude sessions started by hand in a terminal), `deck` (the service, its helpers and any other `agentctl`, always listed) or `program` (by name; an app counts with its helpers). An agent also has `commands`, `[{"name", "percent"}]`: its 3 biggest programs on its terminal (the build or test it runs, say `xcodebuild`), from the same `ps` run; omitted when none uses any CPU. Not on Windows. `400` for an N that isn't 1 or more. `agentctl cpu [--top]` prints it, with the CPU guard's limit |
| POST | `/admin/v1/cpu/release` | – | Send them now: while the computer is busy, the CPU guard stops holding queued prompts until it is calm again; the next busy spell holds them again. Answers the guard as `cpu` in `GET /admin/v1/system`. `404` where there is no guard |
| POST | `/admin/v1/cpu/slow/{id}` | – | Slow it: while the computer is busy, puts every process on the agent's terminal in macOS background mode (`PRIO_DARWIN_BG`, as `taskpolicy -b`: efficiency cores, slower disk), and again every 30 s for the processes it starts, until the computer is calm, Full speed, the agent ends or the service stops. With `cpuGuard.slow` on, the guard does the same by itself on entering busy for the heaviest agent using at least 5% of the CPU, then one more each `for` the computer stays busy, 3 at most per busy spell. Never the deck's own processes or any other program, never a nice value, a stop or a kill. Only agents whose terminal the deck knows: the ones it started and Claude sessions started by hand in a terminal (not agents in the Codex app, Orca, herdr or cmux, nor background Claude sessions). The processes it slowed are listed in `slowed.json` (pid and start time), so a start after a crash puts them back to full speed. Answers the guard as `cpu` in `GET /admin/v1/system`. `409` while the computer isn't busy or for an agent without a known terminal; `501` off macOS; `404` where there is no guard |
| POST | `/admin/v1/cpu/full-speed/{id}` | – | Full speed: takes the agent out of background mode, every process on its terminal, for the rest of this busy spell (the guard picks it again only in a later one). Answers the guard as `cpu` in `GET /admin/v1/system`. `409` for an agent that isn't slowed; `404` where there is no guard |

**Jobs and events.** Jobs come on `/admin/v1/events`, not on `/v1/events`: that stream also goes
to paired devices on the network and to Deck Link boards, and nothing from the management API does.

**Updates.** The service checks for a new release two minutes after it starts and then once a day,
as `updates` says: `notify` downloads and checks it and waits for Install; `auto` also installs it;
`off` never checks. Board firmware is never updated by itself.

**No release key.** A build without `release.pub` still lists releases and the firmware catalog,
but `flash`, device `update` and `update/apply` answer `409` and say so; nothing from the network is
installed. A firmware file picked on this computer still installs (`devices/{id}/firmware-file`,
`ports/{id}/firmware-file`): it is the owner's choice and never comes from the network. So does
firmware built on this computer (`firmware/builds`, then `update` or `flash` with `"source":
"local"`): the folder is filled only through the management API, so only from this computer; every
install reads the build's files again and checks them against its manifest before anything goes to
the board. No key is generated, kept or skipped for it: a build made here is never treated as a
release.

**Errors** are `{"error": "…"}` in plain words; a flash that can't reach the bootloader also sets
`"bootHelp": true` (hold BOOT, press RST).

## Demo mode

`agentctl serve --demo` serves a fixed, animated fleet (the agents in `fixtures/state.json`
with statuses cycling) on both listeners, so the panel and web UI can be developed without
running real agents. `answer` / `focus` / `interrupt` are accepted and change the demo state, by the
same rules as a real deck. Its agents, and the conversations a restart carries over, stay in memory: a
demo writes no `agents.json` and starts no tmux session.
`--fixture FILE` serves the agents in FILE instead. Answers to them follow the same rule: an option
whose label is the word "no", alone or followed by a space, comma, period or parenthesis, in any
case ("No", "no, and tell Claude what to do differently"), stops the agent; any other ("Now",
"None of these") sends it back to work. So every option in FILE needs a key and a label; the demo
refuses a file that has one without.
The management API pretends too: made-up boards, USB ports, a release and a flasher in a folder of
its own, so Settings can be tried without touching a serial port, `config.json` or the network.
Bluetooth pretends as well: boards appear one by one while it looks, adding one walks through the
passkey step, and one weak board fails; `AGENTS_DECK_DEMO_BLUETOOTH=off`, `unauthorized` or `none`
shows Bluetooth unavailable instead.
The browser pictures in `docs/images` are taken from the demo by `node docs/tools/web-shots.mjs`, in
a data folder of its own with the network listener off ([devices.md](devices.md#pictures)).
