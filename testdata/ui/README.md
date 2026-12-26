# Status words, one set for every screen

The web dashboard, the Flutter deck and the boards say the same status words: a tile's second line,
the status pill, and on the web map the tooltip's word. These files hold them for one set of agents.

| file | what |
|---|---|
| `agents.json` | a `GET /v1/state` with one agent per case: every status, each kind of prompt (permission with and without context, question with and without options, free text), hungry, lost, resumable, subagents, idle and exited at several ages, error with and without a message, starting, a status the deck doesn't know yet, and an agent asking on another machine that is out of reach (`reachable: false`: it still asks you and stays in Needs you; the web dashboard lays the service's away word over its tile and row), and one running on another machine that can be reached. `server.time` is the fixed "now". Names are made up. |
| `words.json` | for each agent, its tile line (`tile`), its pill (`pill`) and the web map's tooltip (`mapTip`: its state, word and line; `null` where the map shows none) |
| `machines.json` | for each agent that runs on a machine, what its tile shows of it: the machine's letter, its colour, whether it is out of reach (`away`) and its second line (the away word while it is); `away` at the top is the service's word (`node.AwayWord`, checked by a Go test), `multiMachine` whether the deck shows machines at all |
| `needs-you.json` | for each agent, whether it asks you (`asksYou`: the orange count), whether it is on the "Needs you" screen (`onNeedsYouScreen`), and for one that asks, the short question its row shows (`ask`) |

Three tests check that the code says exactly this:

- web: `node --test clients/web/unit/*.test.mjs` (plain Node, no packages; runs in the `web` job in CI)
  checks `tileMeta`, `pillText` (`static/rules/words.js`) and the map's `tipLook`
- Flutter: `flutter test test/status_words_test.dart` in `clients/flutter/agents_ui` checks
  `agentMetaLine` and `agentPillLabel` (`lib/src/rules/status_words.dart`) against the same `tile` and
  `pill`, so both stacks say the same thing word for word
- boards: `firmware/panel-core/tests/run.sh` (`tests/test_words.cpp`) sends each agent through
  `sim/fixture.h` as the deck would, and checks the tile line (`metaLine` in `src/deck_ui.h`) and the
  card pills (`src/layout_big.h`, `src/layout_square.h`) against `tile` and `pill`. What a board can't
  say (an unknown status: Deck Link sends an enum) or says in its own shorter way (the square card's
  pill) is listed in `kGaps` there; that list only shrinks

`machines.json` is written by `UPDATE_MACHINES=1 node --test clients/web/unit/*.test.mjs`
(`machines-contract.test.mjs`) and checked by `test/machines_test.dart` in `clients/flutter/agents_ui`
and by `tests/test_words.cpp` for the boards.

The web's needs-you rules (`static/rules/agent.js`) are checked against `needs-you.json` by the same
`node --test` run.

To change a word, change it in both stacks and in `firmware/panel-core/src/deck_ui.h` for the boards,
write the file again with `UPDATE_WORDS=1 node --test clients/web/unit/*.test.mjs`, and check the Dart
and board tests pass against it (`UPDATE_NEEDS_YOU=1` writes `needs-you.json` the same way).

## Pet and hat pixels

`pet-golden.json` is written by `firmware/deck-link/tools/pet_golden.mjs --json` from the web's
`art/pets.js`, `art/petPoses.js` and `art/hats.js`: a hash of every frame the web draws, so the Flutter deck
can check its copy of the art cell for cell.

- `pets`: each stage (the egg whole, cracked and ready), mood and pose, bare-headed; every hat (and the
  devil horns) in every pose on the kid and on the builder, fed, weak and asleep; every hat colour,
  working and exited; the egg's spots in each colour. The id is stage/mood/pose/hat, the hat as
  shape.colour or `none`. `hash` has one entry per time in `ms`: the cells at that moment in colour,
  with the black stroke round them (the aura and the ice are left out, and a cell the web only dims
  counts as shown).
- `hats`: every hat on its own, in every colour, on the critter and on the onigiri: its still version
  and each working frame (`hatSVG` in `art/hats.js`).
- `box` and `pal` describe a case's first frame: where its cells sit (x, y, width, height) and which
  colours of `palette` it uses, so a mismatch can be told apart without the grid.

Two tests read it:

- web: `node --test clients/web/unit/*.test.mjs` checks the file (and the boards' `pet_golden.h`) is up
  to date with the web's art
- Flutter: `flutter test test/pet_parity_test.dart` in `clients/flutter/agents_ui` draws every case
  and compares; what differs today is on `test/pet_parity_allowlist.txt`, a line and a reason each, and
  that list only shrinks

After a change to the art, from `firmware/deck-link`:

    node tools/pet_golden.mjs --json > ../../testdata/ui/pet-golden.json
    node tools/pet_golden.mjs > test/host/pet_golden.h
