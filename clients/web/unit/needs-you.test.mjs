// Who needs you on the web dashboard, for every agent in
// testdata/ui/agents.json (rules/agent.js): asksYou (the orange count),
// onNeedsYouScreen (the "Needs you" screen in Panel view) and, for an agent
// that asks, the short question its row shows (askOf). They must match
// testdata/ui/needs-you.json. See testdata/ui/README.md.
//
// Plain Node, no packages and no build step: node --test clients/web/unit/*.test.mjs
// After a deliberate change, write the file again with
//   UPDATE_NEEDS_YOU=1 node --test clients/web/unit/*.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, writeFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const root = new URL('../../../', import.meta.url);
const statics = new URL('backend/internal/infrastructure/httpserver/web/static/', root);
const fixture = JSON.parse(readFileSync(new URL('testdata/ui/agents.json', root), 'utf8'));
const file = new URL('testdata/ui/needs-you.json', root);

const { asksYou, onNeedsYouScreen, askOf } = await import(new URL('rules/agent.js', statics).href);

function needsYouNow() {
  const agents = {};
  for (const a of fixture.agents) {
    agents[a.id] = { asksYou: asksYou(a), onNeedsYouScreen: onNeedsYouScreen(a), ask: asksYou(a) ? askOf(a).q : null };
  }
  return { agents };
}

test('the web needs-you rules match testdata/ui/needs-you.json', () => {
  const got = needsYouNow();
  if (process.env.UPDATE_NEEDS_YOU) {
    writeFileSync(file, JSON.stringify(got, null, 2) + '\n');
    console.log(`wrote ${fileURLToPath(file)}`);
  }
  const want = JSON.parse(readFileSync(file, 'utf8'));
  assert.deepEqual(Object.keys(got.agents), fixture.agents.map((a) => a.id));
  assert.deepEqual(got, want);
});
