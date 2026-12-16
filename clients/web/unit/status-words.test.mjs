// The web dashboard's status words today, for every agent in
// testdata/ui/agents.json: the tile line and the pill (deck-core.js) and the
// map tooltip (map.js). They must match testdata/ui/words-web.json, which
// documents today's words next to Flutter's (words-flutter.json). See
// testdata/ui/README.md.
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
const wordsFile = new URL('testdata/ui/words-web.json', root);

// The dashboard reads the clock through Date.now (deck-core.js now()); pin it
// to the fixture's server time.
const NOW = Date.parse(fixture.server.time);
Date.now = () => NOW;

const core = await import(new URL('deck-core.js', statics).href);

// map.js keeps tipLook to itself. Load a copy of the file as a module with
// one export added; its import of map-router.js points at the real file.
// Nothing in map.js touches the DOM until an AgentMap is made.
async function loadTipLook() {
  let src = readFileSync(new URL('map.js', statics), 'utf8');
  const router = new URL('map-router.js', statics).href;
  assert.ok(src.includes("from './map-router.js'"), 'map.js imports map-router.js');
  assert.match(src, /^function tipLook\(a\) \{/m, 'map.js still has tipLook');
  src = src.replace("from './map-router.js'", `from '${router}'`) + '\nexport { tipLook };\n';
  const mod = await import('data:text/javascript;base64,' + Buffer.from(src).toString('base64'));
  return mod.tipLook;
}
const tipLook = await loadTipLook();

// MapTip.refresh shows no tooltip for an exited agent (map.js); mirror that
// rule here and check it is still there.
const mapSrc = readFileSync(new URL('map.js', statics), 'utf8');
const mapTip = (a) => {
  if (a.status === 'exited') return null;
  const t = tipLook(a);
  return { state: t.state, word: t.word, line: t.line };
};

function wordsNow() {
  const agents = {};
  for (const a of fixture.agents) {
    agents[a.id] = { tileMeta: core.tileMeta(a), pillText: core.pillText(a), mapTip: mapTip(a) };
  }
  return { now: fixture.server.time, agents };
}

test('map.js still hides the tooltip of an exited agent', () => {
  assert.ok(mapSrc.includes("if (!a || !tile || a.status === 'exited' || this.busy())"));
});

test('the web status words match testdata/ui/words-web.json', () => {
  const got = wordsNow();
  if (process.env.UPDATE_WORDS) {
    writeFileSync(wordsFile, JSON.stringify(got, null, 2) + '\n');
    console.log(`wrote ${fileURLToPath(wordsFile)}`);
  }
  const want = JSON.parse(readFileSync(wordsFile, 'utf8'));
  assert.deepEqual(Object.keys(got.agents), fixture.agents.map((a) => a.id));
  assert.deepEqual(got, want);
});
