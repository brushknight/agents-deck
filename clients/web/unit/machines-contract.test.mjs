// What a tile shows of its machine, for every agent in
// testdata/ui/agents.json that runs on one: its letter, its colour, whether
// its machine is out of reach, and its second line then (the service's away
// word in place of its status). It must match testdata/ui/machines.json,
// which the Flutter deck's test (machines_test.dart) and the boards' test
// (firmware/panel-core/tests/test_words.cpp) read too, and the away word
// there is the service's (node.AwayWord; checked by a Go test). See
// testdata/ui/README.md.
//
// Plain Node, no packages and no build step: node --test clients/web/unit/*.test.mjs
// After a deliberate change, write the file again with
//   UPDATE_MACHINES=1 node --test clients/web/unit/*.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, writeFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const root = new URL('../../../', import.meta.url);
const statics = new URL('backend/internal/infrastructure/httpserver/web/static/', root);
const fixture = JSON.parse(readFileSync(new URL('testdata/ui/agents.json', root), 'utf8'));
const file = new URL('testdata/ui/machines.json', root);

const NOW = Date.parse(fixture.server.time);
Date.now = () => NOW;

const m = await import(new URL('rules/machines.js', statics).href);
const words = await import(new URL('rules/words.js', statics).href);

// The service's word, as /admin/v1/machines sends it in words.away.
const ms = { words: { away: 'out of reach' }, machines: [] };

function machinesNow() {
  const agents = {};
  for (const a of fixture.agents) {
    if (!a.machine) continue;
    const away = m.awayOf(a);
    agents[a.id] = {
      letter: m.letterOf(a.machine),
      color: m.colorOf(a.machineColor),
      away,
      tile: away ? m.awayWord(ms) : words.tileMeta(a, NOW),
    };
  }
  return { away: m.awayWord(ms), multiMachine: m.multiMachine(null, fixture.agents), agents };
}

test('what tiles show of their machine matches testdata/ui/machines.json', () => {
  const got = machinesNow();
  if (process.env.UPDATE_MACHINES) {
    writeFileSync(file, JSON.stringify(got, null, 2) + '\n');
    console.log(`wrote ${fileURLToPath(file)}`);
  }
  assert.deepEqual(got, JSON.parse(readFileSync(file, 'utf8')));
});
