# Status words, as each stack says them today

The web dashboard and the Flutter deck each write their own status words, and they don't always agree.
These files write down what each says today for the same agents, so the differences are plain to see.

| file | what |
|---|---|
| `agents.json` | a `GET /v1/state` with one agent per case: every status, each kind of prompt (permission with and without context, question with and without options, free text), hungry, lost, resumable, subagents, idle and exited at several ages, error with and without a message, starting, and a status the deck doesn't know yet. `server.time` is the fixed "now". Names are made up. |
| `words-web.json` | for each agent, the web's tile line (`tileMeta`) and pill (`pillText`) from `deck-core.js`, and the map tooltip (`tipLook` in `map.js`: its state, word and line; `null` where the map shows none) |
| `words-flutter.json` | for each agent, Flutter's tile line (`agentMetaLine`) and pill (`agentPillLabel`) from `rules/status_words.dart` |

Two tests check that the code still says exactly this:

- web: `node --test clients/web/unit/*.test.mjs` (plain Node, no packages; runs in the `web` job in CI)
- Flutter: `flutter test test/status_words_test.dart` in `clients/flutter/agents_ui`

They document today, not what the words should be. When a change to the words is meant, write the file
again with `UPDATE_WORDS=1` before either command and commit it with the change.

Next: once the words are picked case by case, one pull request makes both stacks say the same thing,
and these two files become one `words.json` that both tests read.

## Pet and hat pixels

`pet-golden.json` is written by `firmware/deck-link/tools/pet_golden.mjs --json` from the web's
`pets.js`, `pet-poses.js` and `deck-core.js`: a hash of every frame the web draws, so the Flutter deck
can check its copy of the art cell for cell.

- `pets`: each stage (the egg whole, cracked and ready), mood and pose, bare-headed; every hat (and the
  devil horns) in every pose on the kid and on the builder, fed, weak and asleep; every hat colour,
  working and exited; the egg's spots in each colour. The id is stage/mood/pose/hat, the hat as
  shape.colour or `none`. `hash` has one entry per time in `ms`: the cells at that moment in colour,
  with the black stroke round them (the aura and the ice are left out, and a cell the web only dims
  counts as shown).
- `hats`: every hat on its own, in every colour, on the critter and on the onigiri: its still version
  and each working frame (`hatSVG` in `deck-core.js`).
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
