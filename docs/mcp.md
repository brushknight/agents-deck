# MCP: let one agent run the others

agents deck is also an [MCP](https://modelcontextprotocol.io) server. Add it to a capable agent
(Claude Code, for example) and that agent can see every agent on your deck, give them tasks, answer
their questions, stop them, queue the next task for one that is busy, and start new ones in a project
folder with a first prompt. You talk to
one agent; it orchestrates the rest.

It works only on this computer: over HTTP on the dashboard's address (`127.0.0.1`), or over stdio
through `agentctl`. Both need a token.

## Make a token

In **Settings, Agents, MCP**, click **New token**, give it a name and pick what it may do:

| scope | in Settings | may |
|---|---|---|
| `view` | look only | `list_agents`, `get_agent`, `list_queue`, `list_projects`, `get_hierarchy`, `get_result` (its summary) |
| `act` | can answer (the default) | also `send_prompt` (every mode), `cancel_queued`, `answer`, `interrupt`, `get_result` with `diff` or `path` |
| `admin` | can manage | also `start_agent`, `list_sessions`, `add_session`, `create_project`, `update_project`, `remove_project`, `restart_agent`, `restart_idle_agents`, `link_agents`, `unlink_agents`, `set_rank`, `set_project` |

The token (`adk_` and 64 hex digits) is shown once, with the commands below filled in. The deck keeps
only its SHA-256, so a lost token can't be shown again: revoke it and make another. The list shows
when each token was last used; **Revoke** stops one at once.

From a terminal:

```sh
agentctl mcp token create claude-main              # scope act
agentctl mcp token create boss --scope admin       # can also start agents
agentctl mcp token list
agentctl mcp token revoke claude-main
```

## Add it to Claude Code

Over HTTP (the service must be running; `7340` is the dashboard's port):

```sh
claude mcp add --transport http agents-deck http://127.0.0.1:7340/mcp \
  --header "Authorization: Bearer adk_…"
```

Over stdio: Claude Code starts `agentctl mcp`, which passes each message to the running service
through its unix socket, with the token from `AGENTSDECK_MCP_TOKEN` (or `--token`):

```sh
claude mcp add agents-deck -e AGENTSDECK_MCP_TOKEN=adk_… -- agentctl mcp
```

Use the full path of `agentctl` when it isn't on Claude Code's `PATH` (Settings fills it in). Both
transports check the token the same way: the same lookup, scopes, audit log and revocation. Without a
valid token the first call (`initialize`) fails and says how to make one.

## Which agent sent a call

Every agent shares the token you gave it, so on its own a call only says `mcp:<token name>`. Over
stdio, `agentctl mcp` also sends what it knows about the agent it runs in, and the deck records the
sender as `mcp:<token name>/<agent id>`: in a queued prompt's `by` (`list_queue`, the agent's page), in
the audit log, and as the sender of the call's [traffic](protocol.md#traffic) on the agent map. The
deck takes the first of these that names one of this computer's agents:

1. **The agent's id.** Agents the deck starts (and restarts or resumes) have their deck id in
   `AGENTSDECK_AGENT_ID`.
2. **The Claude session.** The session id Claude Code puts in `CLAUDE_CODE_SESSION_ID`, matched to the
   agent following that session. This covers sessions you started by hand that the deck watches.

Neither fits: the sender is `unknown` on the map, and the call goes on as the token alone.

- **A label, never a permission.** The token's scope alone decides what a call may do. Naming an agent,
  even one started with a stronger token, gains nothing.
- **Ignored when it doesn't fit.** An id that isn't one of this computer's agents, or isn't shaped like
  an id, or a session id no agent has, is dropped. It is never an error.
- **Stdio only.** The HTTP transport's headers are fixed when it is added, for every session alike, so
  its calls stay `mcp:<token name>` (`unknown` on the map). The MCP client has to pass its environment
  on to `agentctl mcp`; Claude Code does.

## Tools

Every tool call runs as the token (`mcp:<name>`), through the same scope check and audit log as a
paired device: most call the deck's `/v1` API, and `get_hierarchy` asks the deck directly for the
links and the agents the token sees. A refused or failed call comes back as a tool result with `isError`
and a plain reason, for example "the agent is working on a turn: wait until it is idle, or send with
interrupt to stop it first".

| tool | scope | arguments | what it does |
|---|---|---|---|
| `list_agents` | view | `project` (a project's name, any case, or its id: only its agents) | every agent, compact: `id`, `title`, `folder`, `tool`, `runsIn` (`deck`, `herdr`, `cmux`, `orca`, or read-only elsewhere), `status`, how long in it, what it is doing, its last prompt and last answer, the question it waits on (`promptId`, option keys and labels), `contextPct`, working `subagents`, `queued` (prompts waiting for its turn to end), `acceptsPrompts`, `project` (the name of its project: the one its folder is in, unless set with `set_project`; omitted for none), `rank` (0 to 100) and `links` (the agents it is linked with: `below`, `same` and `above`, by their rank against its own; omitted for none) |
| `get_agent` | view | `agent_id` | one agent in full: the whole question, subagents, `queued`, model, branch, folder, tokens, cost, turns |
| `send_prompt` | act | `agent_id`, `text`, `mode` (`queue`, `type`, `now` or `interrupt`; default `queue`), `queue_position` (`back` or `front`; default `back`), `interrupt` (the same as `mode: interrupt`, for older clients) | types the text into the agent's session and presses Enter (`POST /v1/agents/{id}/prompt`), now or once its turn ends: see [Queue a prompt](#queue-a-prompt-for-a-busy-agent). While the computer is busy and the CPU guard holds work that can wait, `mode: queue` queues it even for an idle agent, and the answer says so (`"held": "the CPU guard: …"`, with a note on how it is let go). Answers `sent: …`, or, when queued, `{"status": "queued", "queue_id", "position", …}` |
| `list_queue` | view | `agent_id` | the prompts queued for the agent, next first: `queue_id`, `position`, `text`, `by` (who queued it), `queuedAt` |
| `get_result` | view; act with `diff` or `path` | `agent_id`, `diff`, `path` | what the agent left, read on the machine it runs on: `branch`, `head`, `changed` files, `answer` and `links` (as `GET /v1/agents/{id}/result`); with `diff`, `{"diff", "cut"}`, its changes against the last commit, cut at 1 MB; with `path`, one file from its folder, at most 8 MB, as `text` or `base64`. Paths outside the folder and files that may hold secrets are refused: see [An agent's results](protocol.md#an-agents-results) |
| `cancel_queued` | act | `agent_id`, `queue_id` | takes a queued prompt back before it is typed in |
| `answer` | act | `agent_id`, `prompt_id`, `key` | picks an option of the question the agent waits on |
| `interrupt` | act | `agent_id` | presses Esc: stops the current turn |
| `start_agent` | admin | `project` (name or id) or `folder`, or both; `tool` (`claude`, `codex` or `shell`), `title`, `account`, `prompt`, `machine` | starts an agent on the deck: in a project, in its first folder (or `folder`, one of its folders) with its tool and account unless you pick others; or in any folder (a full path); with `machine` (a machine's name or tag), on that machine of the workspace, and a project with no folder on this computer starts on a machine that has one (the result then has `machine`, an `agent_id` of `<id>@<tag>`, and that machine sends the first prompt once the agent is ready: `"prompted": true` says it will; `503` while the machine is out of reach, nothing kept for later); with `prompt`, waits (up to a minute) until it is ready and sends it (`"prompted": true`). If the agent asks something first (trusting a new folder), or isn't ready in a minute, the prompt waits in the agent's queue instead: the result has `"prompted": false`, `queued` (its queue id), a `note` and the question (`waiting`). Answer it, and the prompt goes in once the agent is idle; `cancel_queued` takes it back. While the agent starts, the prompt already waits in its queue, so a deck restart then doesn't lose it. A Home start sends its first prompt the same way |
| `list_sessions` | admin | `project` (a project's name, any case, or its id: only sessions working in its folders) | Claude sessions started elsewhere on this computer (as `GET /v1/live`) |
| `add_session` | admin | `session_id` | puts one of them on the deck, watched (read-only) |
| `list_projects` | view | – | the projects: `id`, `name`, `folders` (full paths), `tool` and `account` their agents start with, and `agents` (how many on the deck work in them now) |
| `create_project` | admin | `name`, `folders` (full paths or `~/…`, at most 20), `tool`, `account` | adds a project, with the same checks as Settings: the folders exist, and a folder belongs to one project |
| `update_project` | admin | `project` (name or id), `name`, `add_folders`, `remove_folders`, `tool`, `account` | renames it, adds or removes folders, changes what its agents start with; what is left out stays. The id stays the same |
| `remove_project` | admin | `project` (name or id) | takes it off the list; its folders and agents stay, with no project |
| `restart_agent` | admin | `agent_id`, `force` (optional) | restarts the agent **on its own conversation** (`claude --resume`), so its connectors and MCP tools load again: same id, title, folder, account and hat, context and history kept. It never starts a new conversation: no session to resume fails before anything is touched. Idle agents only unless `force`; shells, Codex and sessions the deck didn't start are skipped. It starts a second after the answer, so an agent can restart itself. Result: `{"id", "title", "result", "reason"}`, `result` `restarting`, `skipped` or `failed` |
| `restart_idle_agents` | admin | `dry_run` (optional) | the same for every idle Claude agent the deck started, one at a time: `{"results": [{"id", "title", "result", "reason"}]}`, with `would restart` in a dry run |
| `get_hierarchy` | view | `agent_id` (default: the agent calling; when the deck can't tell who is calling, every agent with no link above it, highest rank first) | the agents below it, all the way down, as a short plain-text tree: an agent is below another when they are linked and it ranks lower. One line per agent (`id`, `"title"`, status, `rank`, how long it has waited, `stuck`); an agent reached twice is named the second time as `(again)`. Then, for one agent at the top, the agents linked with it at the same or a higher rank, under `connected`. About 15 tokens per agent |
| `link_agents` | admin | `agent_id`, `other_id` | links two agents (`PUT /v1/links/{a}/{b}`): the agent map draws a line between them, from the tile higher on the map, whatever the ranks. See [who may change what](#links-and-ranks) |
| `unlink_agents` | admin | `agent_id`, `other_id` | removes the link |
| `set_rank` | admin | `agent_id`, `rank` (0 to 100) | sets the agent's rank; every agent is 50 until it is set |
| `set_project` | admin | `agent_id`, `project` (name or id; `""` for none) or `from_folder` | puts the agent in a project whatever its folder, in none, or back in the project of its folder |

### Links and ranks

Agents can be linked; each has a rank, 0 to 100 (50 until set). The agent map draws a line per link,
from the tile higher on the map, and `get_hierarchy` reads the links down the ranks as a tree. An
orchestrating agent can arrange its own agents:

- it changes the links, rank and project of agents ranked below it, and ranks them below itself;
- for itself, it may lower its own rank, set its own project and link itself with any agent;
- the deck must be able to tell which agent is calling ([Which agent sent a call](#which-agent-sent-a-call)),
  else these tools change nothing. The dashboard and `agentctl` change anything.

The rule keeps agents from tripping over each other; it is advisory, not a security check. The sender
is what the call says, so the token's scope is what really limits a call.

## What can take a prompt

`send_prompt` types into a terminal, so it reaches only terminals the deck can type into:

- **Agents the deck started** (`agentctl new`, the deck's **+**, `start_agent`): they run in the
  deck's own tmux. The text goes in as one paste (bracketed when the program asks for it, as Claude
  Code and Codex do), so newlines stay part of the prompt, then Enter.
- **Agents in herdr, cmux or Orca**: through that app's own interface, as answers already do.
- **Not sessions you started by hand in another terminal**, or Codex app threads. Nothing can type
  into another app's terminal, so these are read-only: you see them and can answer nothing. The tool
  says so; start agents with `start_agent` to give them tasks.

`send_prompt` has four modes:

- **`queue`** (the default): at once when the agent is idle and no prompt sent just before is still
  waiting to start its turn, else when its turn ends, in order. Send five and they go in one after
  another, as if you typed five prompts into its chat. A prompt that starts no turn delays the next
  one by 1 minute. One that can't be typed in at once (tmux doesn't answer, say) is queued too and
  tried again after 30 s. See below.
- **`type`**: typed into the agent's chat now, even while it works, so the tool's own queue holds
  it, as when you type ahead yourself. Claude Code reads it at its next step, during the current
  turn, rather than after it. The deck doesn't list it and it can't be cancelled; refused while the
  agent asks a question, since the text would answer it.
- **`now`**: refused (`409`) while the agent is working on a turn, waiting on a question
  (use `answer`), still starting, or exited, and while a prompt sent just before is still waiting
  to start its turn (use `queue` to have yours go after it).
- **`interrupt`**: a working or asking agent gets Esc first, then the prompt. `interrupt: true` does
  the same, for clients written before `mode`. Esc stops the turn, but text typed ahead with
  `type` that Claude Code hasn't read yet goes first: Claude Code sends it as the next turn, and the
  interrupt's prompt waits for that turn to end. That order is Claude Code's; the deck doesn't drop
  what was typed ahead.

Agents whose status the deck can't see (Codex or a shell started here) take a prompt at any time, in
every mode. Text: up to 4000 bytes, newlines and tabs but no other control characters (an escape
sequence could press keys of its own).

## Queue a prompt for a busy agent

With `mode: queue` (or no mode) you don't have to poll until an agent is idle, or stop it. The deck keeps the
prompt and types it in the moment the agent's turn ends (its status goes `idle`). If the agent is idle
already and nothing is queued for it, the prompt goes in at once and the answer is `sent`.

```json
{"name": "send_prompt", "arguments": {"agent_id": "k3f9a2", "text": "now run the integration tests", "mode": "queue"}}
```

```json
{"status": "queued", "agent_id": "k3f9a2", "queue_id": "q7m2x0d", "position": 1,
 "note": "typed in when k3f9a2's turn ends (status idle); list_queue shows it, cancel_queued takes it back"}
```

- **One per turn, in order.** Queued prompts go in one at a time: each waits until the turn the one
  before it started has ended. `queue_position: front` puts a prompt before the ones queued earlier;
  `back` (the default) after them.
- **A prompt that starts no turn holds the queue.** For a Claude agent (or one in an app), the deck sees each
  turn start. If a queued prompt it typed in starts no turn within a minute, it wasn't taken (it may have
  gone to a question or picker the deck read as idle). It goes back to the front of the queue, and nothing
  more is typed in until the agent's status changes. `list_queue` shows `held` with why; `get_agent` and
  `list_agents` show `queueHeld`; `send_prompt` to that agent says the queue holds. For a tool whose turns
  the deck can't see (Codex, a shell), the next prompt goes a minute after the last.
- **Questions are never answered for you.** While the agent waits on a question or a permission, its
  queue waits too, and the question stays on the deck for you (or the orchestrator, with `answer`).
  Once it is answered and that turn ends, the queue goes on.
- **See and cancel.** `list_agents` and `get_agent` show `queued: n`; `list_queue` lists the prompts
  with their `queue_id`; `cancel_queued` takes one back. The deck shows the count on the agent's tile
  and lists the prompts, each with **Cancel**, on its page.
- **Kept across restarts.** The queue is `prompt-queue.json` in the data folder (0600). A file that
  can't be read is kept as `prompt-queue.json.bad-<unix time>` and the queue starts empty. At most 20
  prompts per agent. An agent that has exited takes no new prompts; one that leaves the deck has its
  queue dropped after 10 minutes.
- **If the deck stops while it types a prompt in.** The file marks a prompt as sent before the first
  key, and as typed once Enter is pressed. After the restart:
  - A prompt marked typed is done. It is not typed again, even if the agent never started on it.
  - A prompt not marked typed is first in the queue again, and the queue holds until the agent's next
    status change, then types it in once. That change is often the deck's own: after a restart its saved
    status may be behind, and the deck corrects it within about 30 s, with nobody touching the agent. If
    the deck stopped after pasting the prompt and before Enter, its text is still in the agent's input
    box: before the next prompt the queue types, whichever it is (this one, one you put in front of it,
    the one after it if you cancel it, or a queue-mode prompt that goes in at once), the deck empties
    the box (Ctrl-E and Ctrl-U on each of the left text's lines), so the agent gets the prompt once. The
    same goes for a prompt whose typing failed after the paste; a send refused before any key leaves the
    box alone. This works for agents the deck runs in tmux and for Orca; herdr and cmux get the prompt
    without it (the deck hasn't checked their names for those keys), so there you may still see the text
    twice: clear the box before the queue goes on.
  - The hold is kept in memory only: if the deck restarts again before it lifts, the prompt is
    typed in as soon as the agent looks idle, without waiting for a status change.
  - Emptying the box is noted in memory only too: if the deck restarts after a failed send, or again
    before the next prompt goes in, that prompt is typed without emptying the box first.
  - One short gap is left: Enter pressed, and the deck stopped before it saved the typed mark (the
    time to write the file, tens of milliseconds). That prompt is typed in a second time, after the
    next status change.
- **Every tool.** The deck keeps the queue itself, so Claude Code, Codex and shells behave the same:
  each queued prompt goes in through the same path as `now`. An agent whose status the deck can't
  see gets it at once.

```json
{"name": "list_queue", "arguments": {"agent_id": "k3f9a2"}}
{"name": "cancel_queued", "arguments": {"agent_id": "k3f9a2", "queue_id": "q7m2x0d"}}
```

## Security

- **Local only.** `POST /mcp` is served on the loopback dashboard (`127.0.0.1`) and the unix socket,
  never on the network listener. The dashboard's `Host` check applies, and a request from a web page
  (an `Origin` other than the dashboard's) is refused, so a site in your browser can't reach it.
- **A token on every transport.** The stdio transport talks to the service over its unix socket, but
  still sends the token, and the service checks it as on HTTP. The dashboard's login cookie is not a
  token.
- **Scopes.** A token may do what its scope allows and nothing more; `start_agent` needs `admin`.
  Queueing and cancelling need `act`, as sending does; `list_queue` needs `view`.
- **Stored as a hash.** `mcp-tokens.json` in the data folder (0600) holds names, scopes and SHA-256
  hashes, never tokens. A revoked token's hash is dropped; only its first 16 hex digits stay, with when and how it was revoked, so whoever still sends it is told it was revoked and where to get a new one. That mark never lets it in.
- **Audited.** Every call that changes something is in `audit.log` under `mcp:<name>` (with
  `/<agent id>` when the deck knows the sender; see above), for example
  `{"device": "mcp:claude-main", "action": "POST /v1/agents/k3f9a2/prompt", "status": 204}`, and
  `"action": "start agent"` for `start_agent`. A queued prompt has its id in `detail`
  (`"status": 202, "detail": "queued q7m2x0d at the back"`; a cancel `"cancelled q7m2x0d"`), and the
  deck logs typing it in under the same name: `{"device": "mcp:claude-main", "action": "deliver queued
  prompt", "status": 204, "detail": "q7m2x0d to k3f9a2"}`. The prompt's text is not logged.
  A refusal is logged too: a call beyond the token's scope as its request
  (`"action": "GET /v1/live", "status": 403, "detail": "refused: act, needs admin"`), and a tool that
  needs admin as `"action": "mcp restart_agent"` (or `restart_idle_agents`, `create_project`,
  `update_project`, `remove_project`); `start_agent` as the route it stands for, `"action": "POST
  /v1/agents"`.
- **What an orchestrator can do.** An `act` token can type anything into your agents, and they act on
  it with the permissions you gave them. Give `admin` only to an agent you would let start new
  agents in any folder, on any machine of the workspace that trusts this one with `admin`.

## Protocol

JSON-RPC 2.0 over Streamable HTTP, protocol version `2025-06-18` (`2025-03-26` and `2024-11-05` are
accepted and echoed). `initialize`, `notifications/initialized`, `ping`, `tools/list`, `tools/call`;
answers are `application/json` (there is no server-sent stream, so `GET /mcp` is `405`). Batches are
answered as batches; a notification gets `202` and no body; an unknown method `-32601`; a missing or
wrong token HTTP `401` with JSON-RPC error `-32001`. The server is `agents-deck` with the service's
version. The `/v1` and admin calls behind it are in [protocol.md](protocol.md).
