# End-to-end tests: decks side by side

`backend/test/e2e` starts real `agentctl` decks on one computer and checks what they do together, the
way two or three machines of a workspace would. Each deck is its own `agentctl serve` process with
its own data folder, home folder, tmux server, ports and certificate authority. They join over the
real TLS listener on `127.0.0.1`, and every check goes through the CLI or the API, as a user's
would.

## Running it

```sh
backend/test/e2e/run.sh                                 # every scenario
backend/test/e2e/run.sh -run 'TestScenarios/join$'      # one
backend/test/e2e/run.sh -args -keep                     # keep the decks' folders to look at
```

It builds `agentctl` from the tree, needs `tmux` for the scenarios with agents (they are skipped
without it), and takes a few minutes: some scenarios wait out the link's real timeouts (40 s before a
machine counts as out of reach, up to 60 s before it is dialled again). CI runs it in the `e2e` job
on Linux; that job may fail without failing the run while the tests are new.

Flags (after `-args`), each also an environment variable:

| flag | variable | what |
|---|---|---|
| `-agentctl PATH` | `E2E_AGENTCTL` | test this binary instead of building one |
| `-before PATH` | `E2E_AGENTCTL_BEFORE` | an earlier build, started first on an old data folder (`migrate-dirty-feed`) |
| `-nofeed PATH` | `E2E_AGENTCTL_NOFEED` | a build without the shared feed, for a machine that gains it (`gain-the-feed`) |
| `-dir PATH` | `E2E_DIR` | put the decks' folders here (kept) |
| `-keep` | `E2E_KEEP` | keep the decks' folders after the run |

## What keeps it off your own deck

- Every deck runs with `AGENTSTERM_TEST_GUARD` set to a value of the run: it stops rather than touch
  the default tmux server or the macOS Keychain. Its data folder holds `.e2e-test-deck` with that
  value, and only then does it keep its keys (the CA's key, the Wi-Fi password, bot tokens) in files
  there ([install.md](install.md)); it logs `keys: files in <folder> (test deck)`.
- Each deck has its own tmux server (`tmux -L e2e-<n>`) under its own `TMUX_TMPDIR` in the run's
  folder. Its tmux is a stub (`AGENTSTERM_TMUX_BIN`, honoured under the test guard only) that refuses
  any server outside the run's folder, a path with `..`, `-S/path`, bundled flags and any flag but
  `-L`, `-S` and `-V`, and notes each call it lets
  through; a deck that starts an agent without going through it fails the run. An `-before` binary
  from before the stub existed runs the real tmux, still inside its own `TMUX_TMPDIR`.
- `HOME` is the deck's own folder, `TMUX` is unset, `updates` is off, and agents are shell agents
  only (no Claude login needed).
- Each deck runs in a process group of its own. The run writes down every deck's pid and tmux server
  under its folder; the tests stop them, a timer stops them a minute before `-timeout` would panic,
  and `run.sh`'s exit trap stops whatever is still written down. Nothing else is ever stopped.

## The scenarios

| scenario | needs | checks |
|---|---|---|
| `join` | | a one-time code joins two decks, both list each other; the code works once |
| `introduce-third` | members | a third deck joins one member; the other trusts it without a code |
| `remove` | | both forget each other; joining again takes a new code |
| `leave` | | the leaving machine and the other both forget the pair |
| `asleep-and-back` | tmux | a deck's process paused: out of reach, a prompt now and an interrupt are refused, queued prompts wait in the outbox and reach it in order, once; local agents go on |
| `crash-and-back` | | a deck killed and started again: seen going and coming back, its agents shown again |
| `poke-both-ways` | tmux | each deck prompts, answers and interrupts the other's shell agent; the prompt runs there; the other's audit log has the calls; `agentctl ls` lists both |
| `remote-start` | tmux, remote-start | `agentctl new --on` starts an agent on the other deck |
| `migrate-old-folder` | | a data folder from before (projects under `~`, links, dragged tiles, zoom and centre, `onAway`) comes through whole; a second start changes nothing |
| `migrate-dirty-feed` | feed, `-before` | an earlier build's feed is put right, once |
| `migrate-then-join` | feed | two decks upgrade their own old folders (overlapping projects, each other's agents placed by the deck), join and pull: dragged tiles stay, a drag after the join wins on both |
| `feed-flows` | feed | two decks with the feed join; one's project reaches the other |
| `gain-the-feed` | feed, `-nofeed` | a deck without the feed joins, then upgrades: the other's records reach it within a minute |
| `clock-offset` | clock-offset | waits for a way to run a deck with its clock off (no build has one yet) |

"needs" names what the build must do (`Feature` in `cluster_test.go`). The run finds it out once with
a deck of its own and skips a scenario whose build can't do it yet, saying why. `E2E_REQUIRE`
(comma-separated, such as `tmux,feed`) makes a missing feature fail the run instead: CI sets it to
what the branch must do, and a PR that adds a feature adds its name there.

The run ends with a list: each scenario, whether it ran, skipped or failed, and why it skipped
(`e2e: 12 ran, 3 skipped, 0 failed`). On CI each skip is also a warning on the run and a row in the
job's summary, so a scenario that didn't run is seen rather than passing quietly.

## Adding a scenario

1. Make a file `backend/test/e2e/scenario_<topic>_test.go` with `//go:build e2e` on top.
2. Register each scenario in an `init`:

   ```go
   func init() {
       Add(Scenario{Name: "my-story", Needs: []Feature{Tmux}, Run: scenarioMyStory})
   }

   func scenarioMyStory(t *testing.T) {
       a, b := NewDeck(t, "attic", nil), NewDeck(t, "basement", nil)
       a.Start()
       b.Start()
       Join(t, a, b)
       id := b.StartShell("worker")
       // act with a.CLI(...), a.API(...); wait with Eventually(...)
   }
   ```

3. If it needs something a build may not have yet, add a `Feature` and find it out in `probe`.

The tools: `NewDeck` (a deck, not started; a `Config` adds to its `config.json`), `Start`, `Stop`,
`Kill`, `Pause` and `Resume` (its process stopped and woken: a machine asleep), `CLI` and `MustCLI`,
`API` (on its socket), `Machines`, `Agents`, `StartShell`, `Map`, `ProjectFolders`, `Audit`; `Join`,
`WaitReachable`, `WaitAgentOn`, `WaitFile` and `Eventually`. `OldFolder` writes a data folder as an
older deck left it. Scenarios run side by side, each with decks of its own, and a failing one prints
its decks' logs. Use made-up names and `127.0.0.1` only.
