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
