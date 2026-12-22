# Self-check: restart is easy to find (22 Dec 2026)

Branch `arch-restart-find` into `arch-0.8.0`.

## What I asked for, and where it is

| ask | done | where |
|---|---|---|
| an Agents group near the top of `agentctl help` with new, restart, resume, handoff | yes: `new`, `restart`, `resume`, `restore` (both forms), `handoff`, moved, not copied | `backend/cmd/agentctl/main.go` |
| no duplicate long text | yes: each entry is written once; `TestHelpAgentsFirst` checks the group and that none comes again below | `backend/cmd/agentctl/help_test.go` |
| Restart on the agent page | yes: under More, first row | `organisms/AgentDetails.js` |
| the restart API the CLI uses, no new endpoint | yes: `POST` and `GET /admin/v1/agents/{id}/restart`; no `link.proto` change needed | `data/commands.js`, `data/queries.js` |
| the kit button and confirm pattern | yes: `TwoStepButton`, like Continue on and Stop | `atoms/TwoStepButton.js` (unchanged) |
| working or asking: disabled or confirm | confirm: a second click, sent as `force: true`; starting: disabled; ended, watched, in another app, Codex, shells: no button (the CLI's rule) | `rules/agent.js` `restartOf` |
| progress and result | the note says "Restarting on its own conversation…", then restarted, or skipped / failed with the service's reason; it survives the details redrawing as the agent ends and starts again (the page keeps it) | `pages/AgentPage.js`, `rules/agent.js` `restartSaid` |
| web layers | `main.js` untouched, nothing in `pages/app.js`, `layers_allowlist.txt` still empty | |
| Playwright | `agent-page.png` made again on CI for w1440, w1024 and settings (temporary step, then removed); two new tests: an idle agent restarts at one click, an asking one wants a second click | `clients/web/e2e` |
| docs | `docs/features.md`: Restart on the agent page, the Home row | |

## Tests

- `go vet ./...`: clean (fenced).
- `go test ./...` (fenced): the same 23 failures as on `origin/arch-0.8.0` before my change, by name; nothing new. All 23 are tmux or process tests the fence stops. The given known-fails list was not in the scratchpad, so I ran the base first to get the list.
- `TestLayers`, `TestNoInlineCode`, `TestConceptOwners`, `TestHelpAgentsFirst`: pass.
- `node --test clients/web/unit/*.test.mjs`: 29 pass (two new).
- Playwright, locally on a `--demo` deck: the two restart tests pass. Baselines: compared on CI only.

## Deviations

- The help has no `start` command; `new` is the one that starts an agent.
- Restart asks for a second click rather than being disabled while the agent works or asks, so the
  `--force` case is reachable from the page too.
- Restart is on the agent's page only, not in the narrow sidebar beside Home (its Full page link now
  mentions Restart).
