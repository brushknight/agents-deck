// Prints the expected looks for test/host/test_pet.c from the web deck's
// art/pets.js and art/petPoses.js, so the kit's pets (src/deck_pet.c) stay
// the same pixels:
//
//   node tools/pet_golden.mjs [the web's static folder] > test/host/pet_golden.h
//
// Each line is one pet in one pose: its inputs and an FNV-1a hash of its
// cells ("x,y,key;" in rows, top to bottom, left to right) at each of the
// times in MS, one after another. The motion classes become whole-cell moves
// as docs/pet-poses.md times them.
//
//   node tools/pet_golden.mjs --json [folder] > ../../testdata/ui/pet-golden.json
//
// writes the same pets in colour for the Flutter deck instead (its parity
// test, clients/flutter/agents_ui/test/pet_parity_test.dart), and the hats
// of art/hats.js. See testdata/ui/README.md. (The two files' headers keep
// the old file names, pets.js, pet-poses.js and deck-core.js, so they stay
// byte for byte what the boards and the Flutter test read.)
import { pathToFileURL } from 'node:url';
import { resolve, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { readFileSync } from 'node:fs';

const here = dirname(fileURLToPath(import.meta.url));
const args = process.argv.slice(2);
const json = args.includes('--json');
const dir = resolve(args.find((a) => !a.startsWith('--')) || resolve(here, '../../../backend/internal/infrastructure/httpserver/web/static'));
const { petLook } = await import(pathToFileURL(`${dir}/art/pets.js`).href);
const { posePet } = await import(pathToFileURL(`${dir}/art/petPoses.js`).href);
const { HAT_ART } = await import(pathToFileURL(`${dir}/art/hats.js`).href);
const { WORKING_POSES } = await import(pathToFileURL(`${dir}/art/critter.js`).href);

const STAGES = ['egg', 'baby', 'kid', 'grown', 'strong', 'mighty', 'legend'];
const MOODS = ['fed', 'hungry', 'weak', 'asleep'];
const SHAPES = ['hard hat', 'cap', 'beanie', 'helmet', 'wizard', 'beret', 'chef', 'crown', 'headphones',
  'propeller', 'top hat', 'cowboy', 'bandana', 'devil horns'];
// In the order of deck_pet_pose_t (after NONE).
const POSES = ['think', 'read', 'write', 'bash', 'web', 'plan', 'delegate', 'compact', 'run', 'wait', 'err',
  'idle', 'start', 'exit', 'celebrate', 'hungry'];
const MS = [0, 130, 260, 410, 610, 890, 1210, 1730];

const key = (x, y) => `${x},${y}`;
const at = (k) => k.split(',').map(Number);
const rnd = (v) => { const f = Math.floor(v); const d = v - f; return d > 0.5 ? f + 1 : d < 0.5 ? f : (f % 2 ? f + 1 : f); };

// One motion class string at ms: [visible, dx, dy]. zz2: the second "z".
// The boards hide what the web only dims (the "…" and the "?"); with
// dimShows (--json) a dimmed cell counts as shown, as the Flutter deck has it.
let dimShows = false;
function move(cls, ms, zz2) {
  const c = new Set(cls.split(' ').filter(Boolean));
  const per = c.has('fast') ? 200 : c.has('slow') ? 800 : 500;
  let dx = 0, dy = 0, vis = true;
  const q = (p) => [0, -1, 0, 1][Math.floor((ms % p) * 4 / p)];
  if (c.has('la')) vis = ms % per < per / 2;
  if (c.has('lb')) vis = ms % per >= per / 2;
  if (c.has('bob')) dy = ms % per >= per / 2 ? -1 : 0;
  if (c.has('pjog')) dy = ms % (c.has('pjf') ? 400 : 500) >= (c.has('pjf') ? 200 : 250) ? -1 : 0;
  if (c.has('hop')) dy = ms % 400 >= 200 ? -2 : 0;
  if (c.has('prock')) dx = q(c.has('prk2') ? 600 : 1200);
  if (c.has('scan')) dx = q(1200);
  if (c.has('glance')) dx = ms % 1200 < 600 ? -1 : 1;
  if (c.has('t2')) vis = ms % 1200 >= 300;
  if (c.has('t3')) vis = ms % 1200 >= 600;
  if (c.has('cursor')) vis = ms % 1000 < 500;
  for (const i of [0, 1, 2]) if (c.has(`tick${i}`)) vis = ms % 2000 < (i + 1) * 500;
  if (c.has('dots')) vis = dimShows || (ms % 1200 >= 400 && ms % 1200 < 800);
  if (c.has('press2')) vis = ms % 1200 < 400;
  if (c.has('press1')) vis = ms % 1200 < 800;
  if (c.has('bobc')) dy = ms % 600 >= 300 ? 1 : 0;
  if (c.has('blink')) vis = dimShows || ms % 1000 < 600;
  if (c.has('zz')) dy = (ms + (zz2 ? 1200 : 0)) % 2400 >= 1200 ? -1 : 0;
  return [vis, dx, dy];
}

// The hat's working frames on an art (art/pets.js hatFrames), as cell maps.
const HAT_AT = { kid: [5, 7.5, true], builder: [3, 7.5, false], weak: [5, 8, false] };
const HAT_KEY = { a: 'h', b: 'H', c: 'c', d: 'K' };
function hatFrames(name, hat) {
  const art = HAT_ART[hat?.shape];
  if (!art || !HAT_AT[name] || HAT_AT[name][2]) return null;
  const [top, cx] = HAT_AT[name];
  const ox = 1 + rnd(cx - 7.5);
  return { ms: art.ms, frames: art.critter.map((f) => {
    const m = new Map();
    f.rows.forEach((r, i) => [...r].forEach((ch, j) => { if (HAT_KEY[ch]) m.set(key(f.x + ox + j, f.top + top + i), HAT_KEY[ch]); }));
    for (const [x, y, ch] of f.extras) m.set(key(x + ox, y + top), HAT_KEY[ch]);
    if (hat.shape === 'headphones') for (const dy of [0, 1]) { m.set(key(ox - 1, top + dy), 'H'); m.set(key(ox + 14, top + dy), 'H'); }
    return m;
  }) };
}

// The pet's cells at ms, drawn in the order petSVG draws them.
function frame(pet, pose, ms) {
  const look = petLook(pet, { pose });
  const p = posePet(look, pose, { bubble: true });
  const pix = new Map(p.pix);
  let hatLayers = [];
  const hf = WORKING_POSES.has(pose) && !look.asleep && hatFrames(look.name, pet.hat);
  if (hf) {
    for (const k of look.hatKeys) { if (look.base.has(k)) pix.set(k, look.base.get(k)); else pix.delete(k); }
    const keys = new Set(hf.frames.flatMap((m) => [...m.keys()]));
    for (const k of keys) { const ch = hf.frames[0].get(k); if (ch && hf.frames.every((m) => m.get(k) === ch)) pix.set(k, ch); }
    const i = Math.floor(ms / hf.ms) % hf.frames.length;
    hatLayers = [[[...hf.frames[i]].filter(([k, ch]) => !hf.frames.every((o) => o.get(k) === ch)).map(([k, ch]) => [...at(k), ch]), '']];
  }
  const out = new Map();
  const [, gx, gy] = move(p.grp, ms);
  const [, sx, sy] = p.top ? [true, 0, p.squeeze === 1 ? (ms % 1200 >= 400 ? 1 : 0) : Math.floor((ms % 1200) / 400)] : [true, 0, 0];
  const put = (x, y, ch, cls, inTop, inGroup, zz2) => {
    const [vis, dx, dy] = move(cls, ms, zz2);
    if (!vis) return;
    out.set(key(x + dx + (inGroup ? gx : 0) + (inTop ? sx : 0), y + dy + (inGroup ? gy : 0) + (inTop ? sy : 0)), ch);
  };
  const top = (k) => p.top && p.top.has(k);
  // squeezed: the rows it drops over first, then the part that drops, face and hat on top
  if (p.top) for (const [k, ch] of pix) if (!top(k)) put(...at(k), ch, '', false, true);
  for (const [k, ch] of pix) if (!p.top || top(k)) put(...at(k), ch, '', !!p.top, true);
  for (const [cells, cls] of [...p.inner, ...hatLayers]) for (const [x, y, ch] of cells) put(x, y, ch, cls, !!p.top, true);
  let z = 0;
  for (const [cells, cls] of p.outer) {
    const zz2 = cls.split(' ').includes('zz') && z++ > 0;
    for (const [x, y, ch] of cells) put(x, y, ch, cls, false, false, zz2);
  }
  return out;
}

function fnv(h, str) {
  for (let i = 0; i < str.length; i++) {
    h ^= str.charCodeAt(i);
    h = Math.imul(h, 0x01000193) >>> 0;
  }
  return h >>> 0;
}

function hashOf(cells) {
  const list = [...cells].map(([k, ch]) => [...at(k), ch]).sort((a, b) => a[1] - b[1] || a[0] - b[0]);
  return fnv(0x811c9dc5, list.map(([x, y, ch]) => `${x},${y},${ch};`).join(''));
}

// The pets: stage, mood, cracked, ready, the pet's own hat (1 + shape, 0 none).
const PETS = [
  [0, 0, 0, 0, 0], [0, 0, 1, 1, 0], [1, 0, 0, 0, 0], [1, 1, 0, 0, 0], [2, 0, 0, 0, 3], [2, 2, 0, 0, 14],
  [3, 0, 0, 0, 11], [3, 1, 0, 0, 9], [4, 0, 0, 0, 2], [5, 0, 0, 0, 14], [6, 2, 0, 0, 10], [3, 3, 0, 0, 5],
  [0, 3, 0, 0, 0], [6, 0, 0, 0, 13],
];
// --json: testdata/ui/pet-golden.json, for the Flutter deck's parity test.
// The pets are the same frames as above, in colour and with the black stroke
// round every cell (what petSVG paints, without the aura and the ice); the
// hats are hatSVG's rects. Each case hashes its cells the same way:
// "x,y,#RRGGBB;" (hats: "x,y,w,h,#RRGGBB;"), rows top to bottom, left to
// right, FNV-1a. box and pal (indices into palette) describe the first frame,
// so a mismatch can be told apart without the grid.
async function goldenJSON() {
  dimShows = true;
  // art/pets.js keeps its colours to itself: load a copy with one export
  // added, its imports pointed at the real files.
  let src = readFileSync(`${dir}/art/pets.js`, 'utf8');
  for (const f of ['hats.js', 'critter.js', 'petPoses.js']) {
    if (!src.includes(`from './${f}'`)) throw new Error(`art/pets.js no longer imports ./${f}`);
    src = src.replace(`from './${f}'`, `from '${pathToFileURL(`${dir}/art/${f}`).href}'`);
  }
  const pets = await import(`data:text/javascript;base64,${Buffer.from(`${src}\nexport { colours, darker };\n`).toString('base64')}`);
  const { hatSVG, HAT_COLORS, HAT_SHAPES, HAT_COLOR_NAMES } = await import(pathToFileURL(`${dir}/art/hats.js`).href);

  const palette = new Map();
  const ix = (hex) => { if (!palette.has(hex)) palette.set(hex, palette.size); return palette.get(hex); };
  const hex8 = (v) => v.toString(16).padStart(8, '0');
  const sortCells = (list) => list.sort((a, b) => a[1] - b[1] || a[0] - b[0]);
  const describe = (list) => {
    const xs = list.map((c) => c[0]), ys = list.map((c) => c[1]);
    const ends = list.map((c) => [c[0] + (c.length > 3 ? c[2] : 1), c[1] + (c.length > 3 ? c[3] : 1)]);
    const x0 = Math.min(...xs), y0 = Math.min(...ys);
    return {
      box: [x0, y0, Math.max(...ends.map((e) => e[0])) - x0, Math.max(...ends.map((e) => e[1])) - y0],
      pal: [...new Set(list.map((c) => ix(c[c.length - 1])))].sort((a, b) => a - b),
    };
  };

  // A pet at ms: the stroke under it, then its cells in paint order.
  function petCells(pet, pose, ms) {
    const cells = frame(pet, pose, ms);
    const look = petLook(pet, { pose });
    const c = pets.colours(pet.hat, undefined, look.weak, undefined);
    if (posePet(look, pose, { bubble: true }).shade) { c.h = c.H; c.H = pets.darker(c.H); }
    c.P = '#FFFFFF';
    const out = new Map();
    for (const k of cells.keys()) {
      const [x, y] = at(k);
      for (const [dx, dy] of [[0, 0], [1, 0], [-1, 0], [0, 1], [0, -1]]) out.set(key(x + dx, y + dy), '#000000');
    }
    for (const [k, ch] of cells) out.set(k, (c[ch] || c.b).toUpperCase());
    return sortCells([...out].map(([k, hex]) => [...at(k), hex]));
  }
  const petHash = (list) => hex8(fnv(0x811c9dc5, list.map(([x, y, hx]) => `${x},${y},${hx};`).join('')));

  const petCases = [];
  const addPet = (stage, egg, mood, pose, hat) => {
    const pet = { stage, mood, ate: stage === 'egg' ? (egg === 'cracked' ? 40000 : 100) : 1000000, ready: egg === 'ready', hat };
    const frames = MS.map((ms) => petCells(pet, pose, ms));
    // stage (egg-whole, egg-cracked, egg-ready), mood, pose, hat shape.colour or none
    const id = [egg ? `${stage}-${egg}` : stage, mood, pose, hat ? `${hat.shape}.${hat.color}` : 'none'].join('/');
    petCases.push({ id, ...describe(frames[0]), hash: frames.map(petHash) });
  };
  const STAGE_CASES = [['egg', 'whole'], ['egg', 'cracked'], ['egg', 'ready'], ...STAGES.slice(1).map((s) => [s, ''])];
  // Every stage, mood and pose, bare-headed.
  for (const [stage, egg] of STAGE_CASES) for (const mood of MOODS) for (const pose of POSES) addPet(stage, egg, mood, pose);
  // Every hat (and the devil horns) in every pose, on the kid (its small cuts)
  // and the builder: fed, weak and asleep.
  const WEARERS = [['kid', 'fed'], ['grown', 'fed'], ['grown', 'weak'], ['grown', 'asleep']];
  for (const shape of SHAPES) for (const [stage, mood] of WEARERS) for (const pose of POSES) addPet(stage, '', mood, pose, { shape, color: 'blue' });
  // Every colour of every hat, working (it animates) and exited (the shade).
  for (const shape of SHAPES) for (const color of HAT_COLOR_NAMES) {
    if (color === 'blue') continue;
    for (const [stage, mood] of WEARERS.slice(0, 3)) for (const pose of ['run', 'exit']) addPet(stage, '', mood, pose, { shape, color });
  }
  // The egg's spots take its hat's colour.
  for (const color of HAT_COLOR_NAMES) addPet('egg', 'whole', 'fed', 'idle', { shape: 'cap', color });

  // A hat's rects from hatSVG: the still one, or each working frame (the
  // ear cups, outside the frames, belong to every frame).
  const rects = (markup) => [...markup.matchAll(/<rect x="([^"]+)" y="([^"]+)" width="([^"]+)" height="([^"]+)" fill="([^"]+)"\/>/g)]
    .map((m) => [+m[1], +m[2], +m[3], +m[4], m[5].toUpperCase()]);
  const flatten = (list) => {
    const m = new Map();
    for (const r of list) m.set(r.slice(0, 4).join(','), r);
    return sortCells([...m.values()]);
  };
  const hatCases = [];
  for (const shape of HAT_SHAPES) for (const color of HAT_COLOR_NAMES) for (const oni of [false, true]) {
    const hat = { shape, color };
    const add = (frameName, list) => {
      const cells = flatten(list);
      hatCases.push({ id: `${shape}/${color}/${oni ? 'onigiri' : 'critter'}/${frameName}`, ...describe(cells),
        hash: hex8(fnv(0x811c9dc5, cells.map(([x, y, w, h, hx]) => `${x},${y},${w},${h},${hx};`).join(''))) });
    };
    add('still', rects(hatSVG(hat, oni, false, false)));
    const anim = hatSVG(hat, oni, false, true);
    const groups = [...anim.matchAll(/<g class="hf-\d+-\d+-(\d+)[^"]*">(.*?)<\/g>/g)];
    const shared = rects(anim.replace(/<g class="hf-[^"]*">.*?<\/g>/g, ''));
    for (const g of groups) add(g[1], [...rects(g[2]), ...shared]);
  }

  const line = (o) => JSON.stringify(o);
  return `{
  "about": "Generated by firmware/deck-link/tools/pet_golden.mjs --json from pets.js, pet-poses.js and deck-core.js: do not edit. See testdata/ui/README.md.",
  "ms": ${line(MS)},
  "hatColors": ${line(HAT_COLORS)},
  "palette": ${line([...palette.keys()])},
  "pets": [
    ${petCases.map(line).join(',\n    ')}
  ],
  "hats": [
    ${hatCases.map(line).join(',\n    ')}
  ]
}`;
}

if (json) console.log(await goldenJSON());
else {
  const lines = [];
  for (const [stage, mood, cracked, ready, hat] of PETS) {
    const pet = { stage: STAGES[stage], mood: MOODS[mood], ate: stage === 0 ? (cracked ? 40000 : 100) : 1000000, ready: !!ready,
      hat: hat ? { shape: SHAPES[hat - 1], color: 'blue' } : undefined };
    POSES.forEach((pose, i) => {
      const h = MS.map((ms) => hashOf(frame(pet, pose, ms)));
      lines.push(`\t{${stage}, ${mood}, ${cracked}, ${ready}, ${hat}, ${i + 1}, {${h.map((v) => `0x${v.toString(16).padStart(8, '0')}u`).join(', ')}}},`);
    });
  }

  console.log(`/* Generated by tools/pet_golden.mjs from pets.js and pet-poses.js: do not edit. */
/* stage, mood, cracked, ready, hat (1 + shape), pose, hash of the cells at each of pet_golden_ms */
static const uint32_t pet_golden_ms[] = {${MS.join(', ')}};
static const struct { int stage, mood, cracked, ready, hat, pose; uint32_t hash[${MS.length}]; } pet_golden[] = {
${lines.join('\n')}
};`);
}
