# The agent status machine

Back to [architecture.md](../architecture.md). The statuses are the wire's (`model.Status` in
`backend/internal/domain/model/model.go`, the `status` field in [protocol.md](../protocol.md)); the
events and the rule are in `backend/internal/domain/agent/status.go`.

An adapter (a hook, a line in a transcript, a screen, an app's report) or a service says **what
happened**: an `agent.Event`. The status machine, `agent.Apply(from, ev)`, says **what status
follows**. Every status change in the deck goes through `sessions.Entry.Apply`
(`application/ports/out/sessions/entry.go`), which calls `agent.Apply` and then `SetStatus`;
`SetStatus` on its own is only for building test fixtures.

## The machine

Every event leads to its status from **any** status: the deck refuses no change, it says why one
happens. An unknown event changes nothing. So the machine is six arrows out of "any status".

```mermaid
stateDiagram-v2
  direction LR
  state "any status" as any
  any --> starting : launched
  any --> running : working
  any --> waiting : asked
  any --> idle : done
  any --> error : failed
  any --> exited : ended
```

| event | status after | means |
|---|---|---|
| `launched` | `starting` | the deck starts it, restarts it, resumes it or hands it to another account |
| `working` | `running` | a turn begins or goes on: a prompt, a tool, an answered question, a subagent at work |
| `asked` | `waiting` | it waits on a question or a permission |
| `done` | `idle` | its turn is over (it finished, was stopped, or a permission was declined) and it waits for a prompt |
| `failed` | `error` | its turn stopped on an error |
| `ended` | `exited` | its process or session is gone |

`SetStatus` also clears what belongs to the old status: the open question and its form when the agent
leaves `waiting`, the error when it leaves `error`. It stamps `statusSince` only on a real change, and
the queue reads that stamp (see [sequences.md](sequences.md#queue-delivery)). The stamp is now, or with
`ApplyAt` the time the change happened by the clock of the app or transcript that reports it (Orca's
state time, cmux's hooks, a Codex log read from its start), never later than now. An agent another app
runs is taken on again after a restart with that time too (`Store.AddSince`), so its "idle since"
stays what it was. Right after a restart, an Orca or cmux agent that has been waiting or running for a
long time shows as stuck at once. A running Codex or cmux agent shows "running since" its last write
(Codex's last update, cmux's last hook report), not since its turn started. An app's time never takes
the stamp back before the current one. The deck's own changes are stamped now, and a `statusSince` saved
ahead of the clock is read back as now (`Store.Load`), so a clock that stepped back can't hold the queue.

## The first status

An agent gets its first status when its entry is made, not from an event:

- an agent the deck starts: `agent.FirstStatus(tool)` (`domain/agent/record.go`), `idle` for a shell and
  `starting` for anything else (`services/agent/agent_create.go`);
- a hand over to another account: `starting` (`services/agent/agent_handoff.go`);
- a session the deck finds already running (a Claude session started by hand, Codex, Orca, herdr,
  cmux): `idle` (`infrastructure/daemon`: `live.go`, `codexwatch.go`, `orcawatch.go`, `herdrwatch.go`,
  `cmuxwatch.go`);
- an agent read back from `agents.json` at start keeps the status it was saved with, until `Adopt`
  checks its tmux session (below). If tmux doesn't answer at start (it hangs, the listing fails),
  `Adopt` changes nothing and the daemon's ticks try it again, doing nothing else, until a listing
  answers.

## A usual life

The same machine, drawn as the arrows that happen most, each one an event from the table above. A
test checks every arrow on this page against `agent.Apply`.

```mermaid
stateDiagram-v2
  [*] --> starting : launched
  starting --> idle : done
  idle --> running : working
  running --> waiting : asked
  waiting --> running : working
  waiting --> idle : done
  running --> idle : done
  running --> error : failed
  error --> running : working
  idle --> exited : ended
  running --> exited : ended
  exited --> starting : launched
  exited --> [*]
```

## Who raises each event

| event | raised by (file, function) |
|---|---|
| `launched` | `services/agent`: `Lifecycle.Resume` (`agent_lifecycle.go`), a restart (`restart.go`), a hand over (`agent_handoff.go`); `infrastructure/daemon/daemon.go`: an arrow-key menu answered (`agent.AfterAnswer` gives `launched`) or gone from the screen while the agent waits (`scanMenu`) |
| `working` | Claude hooks (`infrastructure/claude/hooks.go`: a prompt, a tool, a subagent), the transcript (`claude/transcript.go`), Claude's live report and forms (`claude/livereport.go`, `claude/form.go`), subagents (`claude/subagents.go`), Codex (`infrastructure/codex/codex.go`), Orca, herdr and cmux reports (`orca/report.go`, `herdr/report.go`, `cmux/report.go`); an answer that goes on (`agent.AfterAnswer` in `daemon/daemon.go` and `daemon/harness.go`); a start of a tool without hooks, which shows `running` until it exits (`services/agent/agent_create.go`); a restore of a tool without hooks (`services/agent/restore.go`) |
| `asked` | Claude hooks (a question, a permission), its live report and forms, Codex, Orca, herdr and cmux reports; `daemon/daemon.go` (an arrow-key menu on the screen, `scanMenu`) |
| `done` | Claude hooks (Stop), the transcript, the live report, forms, subagents; Codex and its watcher (`daemon/codexwatch.go`); Orca, herdr and cmux reports; an answer that declines (`agent.AfterAnswer`) and Esc on a working or asking agent (`agent.EscapeStops`, `daemon/daemon.go`); `daemon/daemon.go` when an agent marked exited still runs in tmux (the deck started while tmux didn't answer; a tmux listing that fails while the deck runs changes no status, however long it lasts); a restore of a shell (`services/agent/restore.go`) |
| `failed` | the transcript: a turn that stopped on an API error (`claude/transcript.go`) |
| `ended` | Claude's SessionEnd hook (`claude/hooks.go`); `daemon/daemon.go` when an agent's tmux session is gone (when the tmux server is gone with two or more of them, they are marked lost too, also the Claude agents whose SessionEnd hook came first, `MarkLost` in `restore.go`); `Lifecycle.Adopt` at start for every agent whose tmux session is gone (`agent_lifecycle.go`; with the whole tmux server gone it is also marked lost, `MarkLost` in `restore.go`); a resume that failed (`resumeFailed` in `restart.go`) |

The demo deck (`infrastructure/demo`, `infrastructure/scripted`) raises the same events from its script;
it has no rules of its own.

## What reads the status

- `agent.CanTakePrompt` (`domain/agent/rules.go`): `exited` refuses, `starting` refuses, `waiting` refuses
  unless the prompt interrupts, `running` refuses unless it interrupts or types ahead, `idle` takes it. A
  tool the deck can't see (no hooks, no app) shows `running` until it exits, so only `exited` counts.
- `queuerule.Decide` (`domain/queue/deliver.go`): only `idle` takes the next queued prompt.
- `agent.EscapeStops`: Esc ends a turn only from `running` or `waiting`.
- The screens: every status has its own colour and words on the deck, the boards (`decklink/convert.go`
  maps each to its `linkpb.Status`) and Telegram.

The test is `TestStatusMachineDiagram` in `backend/internal/domain/agent/status_diagram_test.go`. It
fails when a status in `domain/model` or an event in `domain/agent` is missing from the first diagram,
when the diagram names one the code doesn't have, or when any arrow on this page isn't what
`agent.Apply` does.
