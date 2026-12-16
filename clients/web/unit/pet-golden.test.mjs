// The pet goldens are up to date with the web's pixel art: pets.js,
// pet-poses.js and the hats in deck-core.js. firmware/deck-link/tools/pet_golden.mjs
// writes both from them:
//   testdata/ui/pet-golden.json         the Flutter deck's parity test reads it
//   firmware/deck-link/test/host/pet_golden.h   the board kit's pet test reads it
//
// Plain Node, no packages and no build step: node --test clients/web/unit/*.test.mjs
// After a change to the art, write them again (from firmware/deck-link):
//   node tools/pet_golden.mjs --json > ../../testdata/ui/pet-golden.json
//   node tools/pet_golden.mjs > test/host/pet_golden.h
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const root = new URL('../../../', import.meta.url);
const tool = fileURLToPath(new URL('firmware/deck-link/tools/pet_golden.mjs', root));
const run = (...args) => execFileSync(process.execPath, [tool, ...args], { encoding: 'utf8', maxBuffer: 64 << 20 });

test('testdata/ui/pet-golden.json matches the web art', () => {
  const want = readFileSync(new URL('testdata/ui/pet-golden.json', root), 'utf8');
  assert.ok(run('--json') === want, 'pet-golden.json is out of date: write it again (see the top of this file)');
});

test('firmware/deck-link/test/host/pet_golden.h matches the web art', () => {
  const want = readFileSync(new URL('firmware/deck-link/test/host/pet_golden.h', root), 'utf8');
  assert.ok(run() === want, 'pet_golden.h is out of date: write it again (see the top of this file)');
});
