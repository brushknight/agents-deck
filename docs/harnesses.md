# Adding a harness

A harness is an app that runs coding agents itself: Orca, herdr, cmux. The deck doesn't replace it; it
reads the harness, shows its agents next to agentctl's own, and sends what you do on the deck (answer,
interrupt, open, hide) back through the harness. This page says how to add one.

## What the deck needs from a harness

Before writing code, find out what the harness lets other programs see and do. The deck needs:

| need | what for | must have? |
|---|---|---|
| a list of its agents, each with a stable id | one tile per agent; the tile goes when the agent does | yes |
| each agent's state: working, waiting for you, idle or finished | the tile's status | yes |
| the Claude session behind an agent (its session id, or its process) | tokens, context, cost, account, subagents, from the transcript | for Claude agents |
| the agent's screen as text | the question and its options when it waits on you | for answering |
| typing text and pressing keys in the agent's terminal | answers, and Esc to interrupt | for answering |
| showing the agent's terminal | **open in …** | nice to have |

How the three that exist get these:

| | agents and state | Claude session | screen, typing, focus |
|---|---|---|---|
| Orca | `orca worktree ps`, `orca terminal list` (CLI) | the one Claude session in the worktree's folder | `orca terminal read`, `send`, `switch` |
| herdr | `session.snapshot` on its socket; with `"herdrMachines": true` (opt-in), the machines saved in herdr through `herdr --machine <id> api snapshot` | herdr's hook, else the pane's process (none for a herdr machine) | `pane.read`, `pane.send_text`, `pane.send_keys`, `agent.focus`; for a herdr machine the same through `herdr --machine <id> pane read`, `pane send-text`, `pane send-keys`, `agent focus` |
| cmux | its Claude hooks' file, `~/.cmuxterm/claude-hook-sessions.json` | in that file | `surface.read_text`, `send_text`, `send_key`, `focus` on its socket |

Prefer what the harness documents (a CLI, a socket API, a state file) over reading its window or its
private storage. If it only offers part of the list, a read-only integration (tiles with status, answered
in the harness) is still worth having; say so in the docs.

## The pieces

Look at cmux for a small, complete example: `backend/internal/infrastructure/cmux` and
`backend/internal/infrastructure/daemon/cmuxwatch.go`.

### 1. A client package: `backend/internal/infrastructure/<name>/`

It speaks the harness's interface and nothing else: list agents, read a screen, send text, press keys,
focus. Use the Go standard library only (see `AGENTS.md`). Keep the calls short (a few seconds' timeout)
and turn the harness's errors into ones a person can act on; cmux's `ErrDenied` says which setting to
change.

The backend follows the layers in [architecture.md](architecture.md). A new harness client goes under
`backend/internal/infrastructure/<name>`: the layer test (`internal/archtest`) does not accept a package
outside the layer folders, and it has no list of exceptions.

Test it against a fake: a socket in a temp folder (`herdr_test.go`, `cmux_test.go`) or a fake CLI on
`PATH`. Test data uses made-up paths and names.

### 2. A watcher: `backend/internal/infrastructure/daemon/<name>watch.go`

- `Watch<Name>()` polls every 2 seconds. It returns at once when `config.json` has `"<name>": false`:
  add the switch to `Config` in `daemon.go` and start the watcher in `internal/app/agents.go` next to the
  others.
- `sync<Name>()` puts the harness's agents on the board and takes off the ones that are gone. Each agent
  is a `sessions.Entry` (`application/ports/out/sessions`) with `External: true` and `A.App` set to the
  harness's name (11 characters at most: Deck Link carries it in 12 bytes). Its id is a letter plus the
  start of a SHA-256 of the agent's stable key; the letters in use are `h` herdr, `l` sessions added by
  hand, `m` cmux, `o` Orca.
- Read the harness before the store's lock and apply what you read under it, through the sessions
  port (`backend/internal/application/ports/out/sessions`). Give the client package a `Report` that
  implements `sessions.Report`: one per agent, holding what the watcher read (the harness's state, the
  Claude session, what its transcript gained, the screen). Its `Apply` folds it into the agent, and
  `sync<Name>()` calls it with `d.Store.Update(id, report.Apply)`. `cmux/report.go` is the example.
- `Apply` maps the harness's state onto the agent:
  - working: `model.Running`, with `A.Activity` set to the tool call from the transcript;
  - waiting for you: `model.Waiting`, with `A.Waiting` set to the prompt. `claude.ScreenPrompt` builds
    it from a Claude Code dialog on the screen: the question and numbered options.
    For a question form (several questions, tabs on screen) it shows the tab on screen, and "next" on
    a pick-any tab is typed as Tab. Build it once per question, not on every poll, so its id stays the
    same while you answer it;
  - idle: `model.Idle`. Set `A.Unseen` when a turn finished while the deck watched (the hungry tile).
- For a Claude agent, `Apply` sets `SessionID` and `Transcript`, and starts the transcript over
  (`TranscriptTail.Reset`) when the session is new. The watcher reads the transcript through
  `d.source()` (model, context, tokens, cost, title) for the session the agent will have, from offset 0
  when it is new, and the report folds that read in. Read the subagents with `claude.Subagents` (pass
  when the session's Claude Code process started, or zero if you don't know). `syncLive` then leaves
  the session alone, so it doesn't show up twice.
- Background subagents: while they work and the main thread is between turns, the agent is running
  with `Background` set and the activity "N subagents working" (`claude.FollowSubagents` does this).
  If the harness reports "running" for that (its hooks hear subagents too), don't map it onto a turn
  of the main thread: check the main transcript's turn (`claude.TranscriptTurn`) first, as
  `cmux.Report` and `claude.LiveReport` do. Read the subagents only while the session's process is
  alive.
- Keep what the actions need (a socket path, a terminal id) in a part of `sessions.Session` for the
  harness, its fields tagged
  `json:"-"`: mirrored agents are never saved.

### 3. The actions: an adapter of the terminal port

What you do on the deck reaches the harness through the terminal port
(`backend/internal/application/ports/out/terminal`). Give the client package an `Adapter` that
implements `terminal.App`:

| method | does |
|---|---|
| `Paste(h, text)` | types a prompt as one paste: bracketed when it has newlines (`terminal.Bracketed`), so they don't submit it |
| `Send(h, text, keys...)` | types an answer's key ("1", "2" …) as it is, then presses keys by name (`Enter`, `Escape` to interrupt, `Tab`, `Up`, `Down`) |
| `Capture(h, back)` | the agent's screen as text |
| `Kill(h)` | refuses with `terminal.ErrAppRuns`: the harness runs the agent |
| `List()` | the agents running in the harness |
| `Focus(h)` | shows the agent's terminal in the harness |

The handle (`terminal.Handle`) is read from the agent's record. Then add a case for the harness's name
in `appOf`, `focusInApp` and `hideInApp` (`backend/internal/infrastructure/daemon/harness.go`): bringing the harness
forward after focus, and taking the agent off the deck until its state changes (it keeps running in the
harness), are the daemon's.

Record the harness's answers in `terminaltest/testdata/<name>.json` beside the port, and run
`terminaltest.Run` on the adapter, as `cmux/terminal_test.go` does. Tests never talk to the real harness.

The web dashboard, the menu bar app, the desk panel and the boards need no changes: they show
**open in &lt;name&gt;** for any agent with `app` set.

### 4. Contract and docs

- `proto/agentsdeck/link/v1/link.proto`: add the name to the comment on `Agent.app`, then regenerate
  both sides (`go generate ./internal/infrastructure/decklink` and `firmware/deck-link/tools/generate.sh`). Only the comment
  changes.
- `docs/protocol.md`: add the name to the `app` field.
- `README.md`: a row in the harness table.
- `docs/features.md`: a section under "Agents in other harnesses": what shows up, where its state comes
  from, anything to set up in the harness, which calls the daemon makes, and the `config.json` switch.

## Testing

The contract suite covers the adapter (section 3). Unit tests with a fake client cover the mapping (`cmuxwatch_test.go`): a working agent, a question with
its options, an answer that types the key, a stale or wrong answer refused, interrupt, hide and come back,
and the tile leaving when the agent does.

Then try it for real:

1. Install the harness and start a Claude session in it.
2. Run your build of `agentctl` as the daemon and open the web dashboard.
3. Check, from the deck: the tile appears and shows working; a question (ask Claude to use
   AskUserQuestion) shows its options and your answer reaches the agent; **interrupt** stops a long
   turn and the tile goes idle; **open in …** shows the right terminal; **hide** keeps it off until it
   works again; closing the session takes the tile away.

## Rules

- Never weaken the security model in `docs/protocol.md`, and don't change the harness's own settings from
  the daemon. If the harness needs a setting turned on (cmux's socket access), say in the docs what it
  allows, and leave the choice to the person.
- No host names, user names or personal paths in code, tests or docs.
- Keep `docs/` in step with the code in the same PR.
