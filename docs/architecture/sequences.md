# Sequences: the main flows

Back to [architecture.md](../architecture.md). Each diagram is drawn from the code as it is; the
steps name the function and the file they are in (paths under `backend/internal/`), so you can follow
one in the code. The API, Deck Link, the files on disk and the security model are in
[protocol.md](../protocol.md); the trust boundaries are in [trust-boundaries.md](trust-boundaries.md),
the statuses in [status-machine.md](status-machine.md).

- [A prompt, from each surface](#a-prompt-from-each-surface)
- [Queue delivery](#queue-delivery)
- [Crash restore and the put-back rule](#crash-restore-and-the-put-back-rule)
- [Pairing and certificates](#pairing-and-certificates)
- [A machine joins](#a-machine-joins)
- [The Telegram batch, at most once](#the-telegram-batch-at-most-once)
- [Flashing a board](#flashing-a-board)
- [The clean stop](#the-clean-stop)

## A prompt, from each surface

Every surface builds the same command, `agentprompt.AgentPromptCommand`
(`application/ports/in/commands/agentprompt`), with the caller it checked, and sends it with
`bus.Send`. Only the front differs.

```mermaid
sequenceDiagram
  autonumber
  participant B as Browser (dashboard)
  participant DL as Board (Deck Link)
  participant M as MCP client
  participant T as Telegram bridge
  participant C as agentctl mcp, or any client of the unix socket
  participant S as transport
  participant Bus as bus.Send
  participant Q as queue.Service.Prompt
  participant D as daemon.promptHow
  participant X as tmux pane

  B->>S: POST /v1/agents/{id}/prompt, session cookie and page key
  Note over S: httpserver.Dashboard: host check, session,<br/>same origin, then Audited(WebCaller)
  DL->>S: SendPrompt frame
  Note over S: decklink Session.handle, command,<br/>deckCalls.call, boardPrompt, boardSend:<br/>the board is the caller, lock wait 10 s
  M->>S: tools/call send_prompt, bearer token
  Note over S: mcp ServeMCP (token), toolSendPrompt,<br/>sendPrompt, mcpDo: the token is the caller
  T->>S: chat.Service.Deliver (queue mode)
  Note over S: server.Prompt: caller telegram (act),<br/>lock wait 10 s
  C->>S: POST /local/mcp (agentctl mcp), or POST /v1/agents/{id}/prompt
  Note over S: local.Socket: Audited(LocalCaller, admin)<br/>/local/mcp still needs an MCP token
  S->>Bus: AgentPromptCommand{AgentID, Text, Mode, Caller}
  Bus->>Bus: check: caller's scope allows act, surface
  Bus->>Q: Prompt(ctx, cmd)
  opt not interrupt: a Claude agent whose session started under 3 s ago
    Q->>D: Settle(id): wait for a still screen, no lock held
  end
  Q->>Q: take the agent's lock (bounded as the bus bounds it; queue mode only to type now)
  alt mode queue
    Q->>Q: enqueue: typed now if nothing waits, else kept
  else now, interrupt
    Q->>D: PromptHeld(id, text, interrupt)
  else type ahead
    Q->>D: TypeHeld(id, text)
  end
  D->>D: agent.CanTakePrompt(status, tool, how)
  opt interrupt and the agent works or asks
    D->>X: Esc, then wait 700 ms
  end
  D->>X: tmux set-buffer, paste-buffer (tmux.Paste)
  D->>X: Enter after 300 ms (tmux.SendKeys)
  D-->>Bus: nil, or the rule's error
  Bus->>Bus: audit line (or the transport writes it), traffic
  Bus-->>S: Sent{Now, Queued, ID, Position}
```

| surface | where it enters | the caller | lock wait |
|---|---|---|---|
| browser | `httpserver.Dashboard` (`infrastructure/httpserver/dashboard.go`), then the route `promptCall` (`httpserver/handlers/agent/agent_handler.go`) through `httpapi.Serve` | `WebCaller`: admin on `Local` (`httpserver/checked.go`) | until the request ends |
| Deck Link board | `Session.handle` and `Session.command` (`infrastructure/decklink/session.go`, `commands.go`), then `ServerDeck.Call`, `deckCalls.call`, `boardPrompt`, `boardSend` (`decklink/deck.go`, `board_calls.go`) | the board (`devices.Device.Caller()`), its own scope on `Network` | 10 s (`server.LockWait`, `dispatchWait` in `httpserver/server/commands.go`) |
| MCP | `mcp.Server.ServeMCP` checks the token (`infrastructure/mcp/mcp.go`), then `toolSendPrompt`, `sendPrompt`, `mcpDo` (`mcp/mcp_calls.go`) | the token, its own scope on `Network` | 10 s |
| Telegram | `chat.Service.Deliver` (`application/services/chat/chat_service.go`), wired to `server.Prompt` (`httpserver/server/prompt.go`) in `app/telegram_bridges.go` | `chat.Caller()`: the device `telegram`, act on `Network` (`domain/chat/chat.go`) | 10 s |
| CLI (unix socket) | `local.Socket` (`httpserver/local/socket.go`): `/v1/` as `LocalCaller` (admin on `Local`); `agentctl mcp` posts to `/local/mcp`, which is the MCP server again and needs a token (`cmd/agentctl/mcp.go`) | `LocalCaller`, or the token | until the request ends |

The CLI has no command of its own that sends a prompt: `agentctl mcp`, the MCP server on stdio that an
agent runs, sends `send_prompt` over the unix socket, and any other program of yours can post to `/v1/`
on the socket. The menu bar app answers, focuses and interrupts over the socket but sends no prompts. A prompt for another machine's agent
(`<id>@<tag>`) leaves before the bus: see [a machine joins](#a-machine-joins).

`bus.Send` (`application/bus/bus.go`) checks the scope and the surface (`check`), takes the agent's
lock unless the command is `Unlocked` or `LockedIf` says no (a queue-mode prompt, `Locked()` in
`agentprompt.go`), calls the handler (a panic becomes `ErrPanic`), and writes the audit line and
traffic. Every transport above marks its context `WithAudited` and writes the route's own line.

## Queue delivery

A queue-mode prompt goes in at once when nothing waits before it and the agent takes it, or waits in
`prompt-queue.json` until the agent is idle. The worker is `queue.Service.Run`
(`application/services/queue/queue_service.go`); the rule is `queuerule.Decide`
(`domain/queue/deliver.go`); the file is `application/queue/queue.go`.

```mermaid
sequenceDiagram
  autonumber
  participant Bus as bus.Send
  participant Q as queue.Service
  participant F as prompt-queue.json
  participant R as queuerule.Decide
  participant L as agent lock
  participant D as daemon
  participant X as tmux pane

  Bus->>Q: Prompt, mode queue (no lock taken)
  Q->>Q: Settle(true), only if no pass has run yet
  alt nothing queued, nothing in flight
    Q->>L: bus.Lock (10 s wait)
    Q->>D: promptLocked: PromptCleanHeld or PromptHeld
    D->>X: paste and Enter
    Q->>Q: typed: in-flight mark, direct
    Q-->>Bus: Sent{Now}
  else busy, asking or starting, or a prompt waits
    Q->>F: Add (back or front), saved
    Q-->>Bus: Sent{Queued, ID, Position}
  end

  loop Run: on every store change, and each 1 s tick
    Q->>Q: Deliver: Settle(false), then deliverOne per agent
    Q->>R: Decide(status, statusSince, marks, now)
    R-->>Q: Deliver only when idle, the last prompt's turn ran,<br/>no hold, past the retry time
    Q->>F: Next, then Send: marked sent before any key
    Q->>L: Lock (no deadline)
    Q->>D: promptLocked(id, text, lines to clear)
    D->>X: clear the line if needed, paste, Enter
    Q->>Q: typed, in-flight mark
    Q->>F: Typed: Enter went
  end
```

- **One at a time.** After a prompt is typed, the next waits until the agent's `statusSince` moves past
  the mark (its turn ran). A prompt that starts no turn in 1 min (`TurnWait`) in an agent whose turns
  the deck sees is **not taken**: it is put back first in line and the queue holds until the status
  moves, never on a timer.
- **A failed send** is put back first in line. Busy, asking or starting: tried at the next idle. Any
  other error: tried again after 30 s (`Retry`). An agent off the deck for 10 min (`Gone`) has its queue
  dropped. The timings are in `httpserver/server/queue_wiring.go`.
- **The CPU guard** holds MCP prompts in the queue even for an idle agent; what a person sends goes in
  at once (`enqueue`).
- **The lock.** The worker holds the agent's lock from reading how many lines to clear until the
  in-flight mark is set, so a queue-mode prompt sent meanwhile sees this one in flight and waits.

## Crash restore and the put-back rule

The queue file marks a prompt **sent** before a key is typed and **typed** once Enter went
(`queue.Send`, `queue.Typed`). After a crash the first `Settle` tells the two apart. Agents lost with
the tmux server are found by `Lifecycle.Adopt` and brought back by `AutoRestores`
(`application/services/agent/agent_lifecycle.go`, `restore.go`).

```mermaid
sequenceDiagram
  autonumber
  participant A as app.New and Run
  participant LC as Lifecycle
  participant St as store (agents.json)
  participant AR as AutoRestores
  participant Q as queue.Service
  participant F as prompt-queue.json
  participant D as daemon
  participant X as tmux pane

  A->>F: queue.Open: read the file
  A->>LC: Adopt (before the jobs start)
  LC->>St: an agent whose tmux session is gone: Apply(ended)
  opt the whole tmux server is gone
    LC->>St: MarkLost: lost, and signal AutoRestores when restore is auto
  end
  A->>AR: start the job
  AR->>AR: at most once per 5 min, wait 1 s to settle
  AR->>D: Restore: Claude with a session id is resumed,<br/>another tool is started again in tmux
  D->>St: Apply(launched), not lost
  A->>Q: start Run
  Q->>F: first Settle: Sent()
  alt typed before the stop
    Q->>F: Done: never typed again
  else sent, not typed (it may sit in the input box)
    Q->>F: PutBack: first in line again
    Q->>Q: hold (HeldStopped), and mark the line dirty
  end
  Q->>Q: deliverOne: the hold lifts when statusSince moves
  Q->>D: PromptCleanHeld(id, text, lines)
  D->>X: ClearLine and Backspace per line (at most 100)
  D->>X: paste, Enter
```

- **The put-back rule.** A prompt that was sent and not typed goes back first in its agent's queue,
  and the queue holds until the agent's status changes: the deck stopped between paste and Enter, and
  typing more into the same state could lose it too (`Settle`, `HeldStopped`).
- **A put-back prompt types into a clean line.** The queue remembers, in memory, how many lines of the
  agent's input box may hold its text (`Marks.clean`, `dirty`, `lines`): after a put-back at start, or
  when Enter failed after the paste (`apperrors.ErrTypedPartly` from `typePrompt`). The next prompt for
  that agent, queued or direct, goes through `PromptCleanHeld`, which empties those lines first
  (`clearInput` in `infrastructure/daemon/prompt.go`). A terminal that can't clear a line (herdr, cmux)
  gets the prompt as it is, with a line in the log.
- A save that fails is kept and tried again on every pass (`Marks.unsaved`). A typed prompt whose
  `Typed` save failed is typed again after a restart: the log says so.

## Pairing and certificates

The deck has its own certificate authority (`infrastructure/pki`: `ca.go`, `issuer.go`). A device
holds a client certificate it signed, and the device registry (`application/devices/devices.go`,
`devices.json`) says whether that certificate counts and with which scope. Two kinds get one: a board,
over Deck Link, and a network device (a phone, the desk panel, the menu bar on another computer), with
a one-time code. Revoking is a change in the registry; the CA keeps no revocation list.

### A board, over USB

```mermaid
sequenceDiagram
  autonumber
  participant Bd as board
  participant Se as decklink.Session
  participant Dk as ServerDeck
  participant Reg as devices.Registry
  participant DS as device.Service
  participant CA as pki.CA

  Bd->>Se: Hello{board id, type, firmware}
  Se->>Dk: onHello, Board(id, type, fw)
  Dk->>Reg: Board: a new board is view, not approved
  opt on USB, a registered port, not approved yet
    Se->>Dk: AutoApprove(board, port)
    Dk->>Reg: AutoApproveUSB: when the setting is on,<br/>never a revoked board, scope act
  end
  Se-->>Bd: Welcome{name, scope, approved, cert serial}
  Note over Bd,Se: not approved: every command gets 403<br/>until agentctl devices approve
  Bd->>Se: CertRequest{CSR}
  Se->>Se: onCertRequest: only over USB or Bluetooth,<br/>only an approved board
  Se->>Dk: Pair(board, CSR)
  Dk->>DS: PairBoard
  DS->>CA: Issuer.Sign: SignCSR (P-256 or P-384 only),<br/>SignDevice (client auth, its name)
  DS->>Reg: SetBoardCert: the old certificate stops counting
  Se-->>Bd: CertIssued{cert, CA, hosts, port,<br/>the listener's fingerprint, serial}
  Note over Bd: on Wi-Fi it opens GET /v1/link (Upgrade: deck-link)<br/>on the network listener with that certificate
```

A board added over Bluetooth is paired by the computer's Bluetooth (its passkey, which the deck never
sees) and approved with a scope of view or act, never admin, when it says hello over the encrypted
link (`application/services/device/bluetooth.go`, `Registry.ApproveAs`). It may then ask for its
Wi-Fi certificate as over USB.

### A network device, with a code

```mermaid
sequenceDiagram
  autonumber
  actor U as You, on this computer
  participant L as unix socket or admin page
  participant DS as device.Service
  participant Reg as devices.Registry
  participant Ph as phone or panel
  participant Lis as network listener (TLS 1.3)
  participant CA as pki.CA

  U->>L: agentctl pair NAME --scope act,<br/>or Settings (POST /admin/v1/pair)
  L->>DS: Code: NewPairingCode, 2 min, once, in memory
  L-->>U: the code
  U->>Ph: enter the code on the device
  Ph->>Lis: TLS 1.3 handshake, no client certificate
  Ph->>Lis: POST /v1/pair {code, CSR}
  Lis->>DS: Device: only this path without a certificate,<br/>pair handler, Service.Pair
  DS->>Reg: RedeemPairingCode (constant time, 300 ms on a wrong one)
  DS->>CA: Sign the CSR
  DS->>Reg: AddNetwork: name, scope, certificate serial
  Lis-->>Ph: {name, cert, ca}
  Ph->>Lis: handshake with its certificate
  Lis->>Reg: TLSConfig VerifyConnection: chains to the CA,<br/>ByCertSerial finds an active device
  Ph->>Lis: GET /v1/state
  Lis->>Lis: Device: DeviceOf, then Need(method, path)<br/>against the device's scope
  Lis->>Lis: Audited(device caller), the route, bus.Send checks again
```

### Approve, revoke, remove

```mermaid
sequenceDiagram
  autonumber
  actor U as You, on this computer
  participant L as unix socket or admin page
  participant Reg as devices.Registry
  participant Lis as network listener
  participant Se as Deck Link session

  U->>L: agentctl devices approve, revoke or remove NAME
  L->>Reg: Approve, Revoke or Remove (a board's certificate<br/>and Bluetooth binding go with a revoke)
  Lis->>Reg: next handshake: ByCertSerial finds no active device, refused
  Lis->>Reg: next request on an open connection: DeviceOf fails, 401
  Se->>Reg: recheck every 2 s
  alt over Wi-Fi
    Se->>Se: errCutOff: the session ends
  else over USB or Bluetooth
    Se->>Se: a new Welcome with approved false,<br/>commands get 403
  end
```

Approving from the dashboard is `POST /admin/v1/devices/{id}/{action}`, a `Local` command; from the
CLI it is `POST /local/devices/{name}/{action}` on the unix socket (`httpserver/local/devices.go`).
Either way only this computer can approve, revoke or remove.

## A machine joins

Two machines link with a one-time code. Each signs the other's certificate with its own CA, and each
holds the other as a device of kind `node`. The code is the approval: there is no separate approve
step. The code is made by `node.Manager.Invite`, the join is `Manager.Join` on the joining machine and
`ServeJoin`, `ServeJoinFinish` on the other (`infrastructure/httpserver/node/node.go`, `join.go`).

```mermaid
sequenceDiagram
  autonumber
  actor U as You
  participant A as Machine A (member)
  participant B as Machine B (joins)

  U->>A: agentctl machines invite
  A->>A: Invite: a code, random secret plus<br/>the start of A's CA fingerprint, 5 min, once
  U->>B: agentctl machines join 192.0.2.10:7341 CODE
  B->>A: GET /node/v1/ca (no client certificate)
  B->>B: the CA matches the code's fingerprint,<br/>and A's certificate is signed by it
  B->>B: newKeyAndCSR: a P-256 key and a CSR
  B->>A: POST /node/v1/join: code, name, CSR, B's CA, port
  A->>A: ServeJoin: redeem the code (300 ms on a wrong one)
  A->>A: sign B's CSR with A's CA, AddNode(B), machines.json
  A-->>B: B's certificate, and A's own CSR
  B->>B: sign A's CSR with B's CA, AddNode(A), machines.json
  B->>A: POST /node/v1/join/finish, with B's new certificate
  A->>A: ServeJoinFinish: check and keep A's certificate
  loop Manager.Run: one dial per machine
    A->>B: GET /node/v1/hello (pinned TLS, client certificate)
    A->>B: POST /node/v1/outbox, POST /node/v1/index, POST /node/v1/members
  end
```

Joining any member joins every member. The member that took the new machine in introduces it to each
machine it is linked with, through its outbox, so a member out of reach gets the introduction when it
is back (`introduceAll`, `serveIntroduce`, `serveIntroduced`, `introLoop` in
`infrastructure/httpserver/node/introduce.go`; the member list in `members.go`):

```mermaid
sequenceDiagram
  autonumber
  participant N as Machine N (joined B)
  participant B as Machine B (took N in)
  participant A as Machine A (member)

  B->>B: ServeJoinFinish: N's record, signed by B's CA
  B->>B: outbox/A: POST /node/v1/introduce {member}
  Note over B,A: waits while A is out of reach
  B->>A: POST /node/v1/outbox (the introduction)
  A->>A: B has admin here, the record is B's,<br/>N's name is free: keep the record
  A-->>B: a one-time token for N's name and CA (7 days)
  B->>B: outbox/N: POST /node/v1/introduced {A's CA, addresses, token}
  B->>N: POST /node/v1/outbox (the token)
  N->>N: introductions.json: the token, a new key and CSR
  N->>A: GET /node/v1/ca, pinned to A's CA (server certificate)
  N->>A: POST /node/v1/join {token, proof: N's CA signs token, name, CSR, CA}
  A->>A: ServeJoin: redeemToken, then sign N's CSR as with a code
  A-->>N: N's certificate, and A's own CSR
  N->>A: POST /node/v1/join/finish
  A->>A: the token is spent; A introduces N to its<br/>other machines (not B)
```

Removing a machine on any member reaches every member: the removal is a signed record in the member
list, and each member acts on it itself (`Remove`, `Leave`, `applyRemovals`, `removedHere`,
`ServeRemoved` in `infrastructure/httpserver/node/removal.go`):

```mermaid
sequenceDiagram
  autonumber
  participant W as Machine W (admin, removes X)
  participant C as Machine C (member)
  participant X as Machine X (removed)

  W->>W: Remove: X's removal, signed by W's CA,<br/>into members.json
  W->>X: POST /node/v1/members {X's removal}, POST /node/v1/leave
  W->>W: forget X: its device, machines.json, agents
  Note over W,C: C may be out of reach: it gets the list when it is back
  W->>C: POST /node/v1/members (the list, with the removal)
  C->>C: W has admin here, the removal is W's: it wins<br/>over every older record for X
  C->>X: applyRemovals: tell X, then forget X
  X->>X: its own removal: tell every machine, forget them all,<br/>keep only the removal (onLeft)
  Note over X,C: X out of reach when removed: back, every member refuses its certificate
  X->>C: POST /node/v1/removed {name, CA, time, proof} (no certificate)
  C-->>X: {removal}: X checks it, then leaves as above
```

A call for another machine's agent (`<id>@<tag>`) runs there **at most once** and holds the
**asker's** scope:

```mermaid
sequenceDiagram
  autonumber
  participant S as transport on A (API, MCP, board)
  participant MS as machine.Service
  participant OA as node.Manager on A
  participant OB as node.Manager on B
  participant BB as bus on B

  S->>MS: Forward(caller, method, path, body)
  MS->>MS: machine.AgentCall, RemoteOwner(tag):<br/>By = caller@A, Scope = the caller's
  MS->>OA: Forward: a random key
  alt B is reachable
    OA->>OB: POST /node/v1/act (30 s)
  else not reachable, or it failed (never for a GET)
    OA->>OA: outbox/B/seq.json, sent later in batches of 50
    OA->>OB: POST /node/v1/outbox
  end
  OB->>OB: runOnce: the device again by certificate serial
  alt the key was seen
    OB-->>OA: the answer kept for it, or 409 unsure
  else new key
    OB->>OB: keep the key as started, before it runs
    OB->>MS: Exec: runFromMachine, Admit
    MS->>MS: machine.Scope: the asker's scope,<br/>no more than the machine's own
    MS->>BB: the route's command, with that scope on Network
    OB->>OB: keep the answer (7 days, at most 10,000 keys)
    OB-->>OA: the answer
  end
```

If keeping the key fails, the call doesn't run and the sender tries again later. A key kept as
started with no answer (a crash while it ran) gets "unsure", never a second run (`runOnce` in
`httpserver/node/outbox.go`). `Admit` refuses a `Local` command and one the scope doesn't cover
(`application/services/machine/machine_service.go`, `domain/machine/forward.go`). A machine is
reachable while its last good hello is under 40 s old; the dial backs off from 1 s to 60 s
(`httpserver/node/link.go`).

## The Telegram batch, at most once

What you send a bot in an approved chat goes to that chat's agent as **one** prompt, at most once.
The bridge is `telegram.Bridge` (`infrastructure/telegram/bridge.go`, `batch.go`); who may talk is
`domain/chat` (`admit.go`, `guard.go`).

```mermaid
sequenceDiagram
  autonumber
  participant TG as Telegram Bot API
  participant Br as Bridge.Run
  participant Bk as chat.Book
  participant BF as batch.json
  participant TJ as telegram.json (offset)
  participant CS as chat.Service.Deliver
  participant Bus as bus (queue mode)

  loop long poll
    Br->>TG: getUpdates(offset, 50 s)
    TG-->>Br: updates
    loop each update
      Br->>Bk: handle: Admit (the paired account, an approved chat)
      Br->>BF: add to the open batch, saved (a message in it already is skipped)
      Br->>Br: offset = update id + 1
    end
    Br->>TJ: save the offset once, after the messages are on disk
  end
  Note over Br: the batch closes 8 s after the last message,<br/>60 s after the first, or at 30 messages
  Br->>BF: closeOpen: files downloaded, state ready
  Br->>BF: state sending, saved before the deck gets it
  Br->>CS: Deliver(agent, text)
  CS->>Bus: AgentPromptCommand, mode queue, caller telegram
  alt delivered
    Br->>BF: state delivered, saved before the chat is told
    Br->>TG: one status line: got, or queued at place n
  else refused
    Br->>BF: back to ready, tried again in 1 min
  end
```

- **At most once.** A batch is saved as `sending` before `Deliver`. If the service stops before it is
  saved as `delivered`, it is never sent again: at the next start the chat is told it may not have
  arrived and the batch is marked delivered.
- **No message lost on a crash.** The offset moves past an update only after the message is in
  `batch.json`; an update read again after a crash is skipped if it is in the open batch.
- **Replies.** The bot sends status lines (got, queued, failed, held, and "typing" while the agent
  works). The agent's own answer isn't sent back to the chat.
- **A new chat** waits until you approve it on this computer (`agentctl telegram approve`). Six wrong
  pairing codes in an hour from one sender, or more than 20 in an hour for the bot, raise the intrusion
  alert and cancel the code (`telegram/guard.go`, `domain/chat/guard.go`).

## Flashing a board

From the admin page or `agentctl flash --board B <port>`: `POST /admin/v1/ports/{id}/flash`
(`httpserver/admin/firmware.go`), a `Local` command, then `firmware.Service.PortFlash`
(`application/services/firmware/service.go`) and the job in `flash.go` and `jobs.go`.

```mermaid
sequenceDiagram
  autonumber
  actor U as You (admin page or CLI)
  participant Ad as /admin/v1 (this computer)
  participant FS as firmware.Service
  participant Rel as releases
  participant Desk as boarddesk.Desk
  participant DLM as decklink.Manager
  participant Fl as flash.SerialFlasher
  participant Bd as board (USB)

  U->>Ad: POST /admin/v1/ports/{id}/flash
  Ad->>FS: PortFlashCommand (admin, Local)
  FS->>Desk: planPortFlash: a registered port, a known board,<br/>no job on that port
  FS->>FS: Jobs.Start: a job, stage download
  FS->>Rel: image: SHA256SUMS signed (ed25519),<br/>the image's SHA-256 checked
  FS->>Desk: Hold(port)
  Desk->>Desk: release: the port leaves LinkPorts
  DLM->>DLM: the 2 s tick closes that port's session
  Desk->>Desk: wait until the port is closed (at most 8 s)
  FS->>Fl: Write(port, image, offset)
  Fl->>Bd: connect: reset into the ROM bootloader
  Fl->>Bd: erase and write, the board's settings kept
  Fl->>Bd: verify: an MD5 the board computes
  Fl->>Bd: reset
  FS->>Desk: HandBack(port)
  DLM->>Bd: opens the port again, the board says hello
  FS-->>U: job events on GET /admin/v1/events, or GET /admin/v1/jobs/{id}
```

The Deck Link session isn't paused: the port is taken out of what the manager opens, which closes the
session, and given back after (`Desk.release`, `handBack` in `infrastructure/boarddesk/ports.go`;
`infrastructure/decklink/manager.go`). `agentctl flash <port> <image.bin>` borrows the port for at
most 30 min and writes on the CLI's side (`cmd/agentctl/flash.go`). The image checks and the write are
in `infrastructure/firmware/firmware.go`, `infrastructure/update/releases.go` and
`infrastructure/flash/flash.go`.

## The clean stop

`agentctl serve` catches SIGTERM, SIGINT and SIGHUP (`runService` in `cmd/agentctl/serve.go`).
Settings can also ask for a stop. `App.Run` (`app/app.go`) then runs `runner.shutdown`
(`app/run.go`) once.

```mermaid
sequenceDiagram
  autonumber
  participant OS as launchd, systemd or Ctrl-C
  participant Sv as runService
  participant App as App.Run
  participant R as runner.shutdown
  participant Lis as the three listeners
  participant Jobs as background jobs
  participant TG as Telegram bridges
  participant St as store and pets

  OS->>Sv: SIGTERM, SIGINT or SIGHUP
  Sv->>App: on the signal channel (buffer 1)
  App->>R: shutdown, once
  R->>R: cancel the root context
  R->>Lis: serveUntil: Shutdown, at most 5 s, then Close
  R->>Jobs: queue worker, Deck Link, machines, daemon tick,<br/>auto restore: each returns on the context
  rect rgba(128, 128, 128, 0.1)
    Note over R,TG: at most 15 s for both, in this order
    R->>TG: Stop: the bridges in parallel, each finishes<br/>a delivery under way, at most 10 s each
    R->>Jobs: wait for every job the runner started
  end
  R->>R: the modules' stops, in reverse order
  R->>St: Store.Flush (agents.json, atomic), then Pets.Save
  App-->>Sv: return
  Sv->>Sv: signal.Stop, remove the pid file
```

- **The bounds.** Listeners: 5 s each for requests under way (`shutdownWait`,
  `infrastructure/httpserver/listen.go`), then the rest is cut. Telegram and the background jobs
  together: 15 s (`stopWait`), to stay under launchd's 20 s; past it the log says what didn't end, and
  the stop goes on. Each Telegram bridge: 10 s (`telegram/service.go`).
- **What is written.** `agents.json` (`Store.Flush`, through `filestore.Write`) and the pets, last. The
  queue file, the devices and the Telegram offset are saved when they change, not at the stop.
- **A second signal** during the stop is swallowed, not the default kill: the signals stay caught until
  `signal.Stop` runs after the stop (`serve.go`).
- **The agents keep running** in tmux. The stop never touches the tmux server; the next start adopts
  them (`Lifecycle.Adopt`).
