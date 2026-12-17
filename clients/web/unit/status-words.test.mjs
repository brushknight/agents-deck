// The web dashboard's status words, for every agent in
// testdata/ui/agents.json: the tile line and the pill (rules/words.js) and
// the map tooltip (rules/mapLook.js). They must
// match testdata/ui/words.json, which the Flutter deck's test reads too
// (status_words_test.dart). See testdata/ui/README.md.
//
// Plain Node, no packages and no build step: node --test clients/web/unit/*.test.mjs
// After a deliberate change, write the file again with
//   UPDATE_WORDS=1 node --test clients/web/unit/*.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, writeFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const root = new URL('../../../', import.meta.url);
const statics = new URL('backend/internal/infrastructure/httpserver/web/static/', root);
const fixture = JSON.parse(readFileSync(new URL('testdata/ui/agents.json', root), 'utf8'));
const wordsFile = new URL('testdata/ui/words.json', root);

// The dashboard reads the clock through Date.now (rules/clock.js now()); pin
// it to the fixture's server time.
const NOW = Date.parse(fixture.server.time);
Date.now = () => NOW;

const words = await import(new URL('rules/words.js', statics).href);

// The map tooltip's words and whether it shows at all: rules/mapLook.js
// (tipLook, tipShown), which the tooltip (organisms/MapTip.js) draws from.
const { tipLook, tipShown } = await import(new URL('rules/mapLook.js', statics).href);
const mapTip = (a) => {
  if (!tipShown(a)) return null;
  const t = tipLook(a);
  return { state: t.state, word: t.word, line: t.line };
};

function wordsNow() {
  const agents = {};
  for (const a of fixture.agents) {
    agents[a.id] = { tile: words.tileMeta(a, NOW), pill: words.pillText(a, NOW), mapTip: mapTip(a) };
  }
  return { now: fixture.server.time, agents };
}

test('the map tooltip hides for an exited agent, and organisms/MapTip.js asks', () => {
  assert.equal(tipShown({ status: 'exited' }), false);
  assert.equal(tipShown(undefined), false);
  assert.equal(tipShown({ status: 'idle' }), true);
  const tip = readFileSync(new URL('organisms/MapTip.js', statics), 'utf8');
  assert.ok(tip.includes('if (!tipShown(a) || !tile || this.busy())'));
});

test('the web status words match testdata/ui/words.json', () => {
  const got = wordsNow();
  if (process.env.UPDATE_WORDS) {
    writeFileSync(wordsFile, JSON.stringify(got, null, 2) + '\n');
    console.log(`wrote ${fileURLToPath(wordsFile)}`);
  }
  const want = JSON.parse(readFileSync(wordsFile, 'utf8'));
  assert.deepEqual(Object.keys(got.agents), fixture.agents.map((a) => a.id));
  assert.deepEqual(got, want);
});
