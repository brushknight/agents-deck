// The critter and the pet as SVG elements, drawn from the deck's own art
// (art/critter.js, art/pets.js), cached by what they show.

import { NS, h, sv } from './dom.js';
import { spriteSVG, BOT_BODY } from '../art/critter.js';
import { HAT_ART, HAT_COLORS } from '../art/hats.js';
import { petSVG } from '../art/pets.js';
import { poseOf } from '../rules/look.js';

// spriteNode: the deck's critter as an SVG element (parsed from the
// deck's own drawing; the drawing holds no names or text from agents).
const spriteCache = new Map();
export function spriteNode(pose, tool = 'claude', hat = null, opts = {}) {
  const key = `${pose}|${tool}|${hat ? `${hat.shape}/${hat.color}` : ''}|${opts.bubble === false ? 'nb' : ''}`;
  let node = spriteCache.get(key);
  if (!node) {
    const doc = new DOMParser().parseFromString(spriteSVG(pose, tool, hat, opts).replace('<svg ', `<svg xmlns="${NS}" `), 'image/svg+xml');
    node = document.importNode(doc.documentElement, true);
    spriteCache.set(key, node);
  }
  return node.cloneNode(true);
}
// setSprite fills el with a critter, redrawing only when its pose changes.
export function setSprite(el, pose, tool, hat, opts = {}) {
  const key = `${pose}|${tool}|${hat ? `${hat.shape}/${hat.color}` : ''}|${opts.bubble === false ? 'nb' : ''}`;
  if (el.dataset.pose === key) return;
  el.dataset.pose = key;
  el.replaceChildren(spriteNode(pose, tool, hat, opts));
}

// Agent pets (art/pets.js): an agent's pet in place of its critter, while
// Agent pets is on (the service then sends each agent's "pet"). It does the
// critter's poses (art/petPoses.js), bubble and all.
const petCache = new Map();
export function petNode(pet, opts) {
  const k = JSON.stringify([pet.stage, pet.mood, pet.ate >= 30000, !!pet.ready, pet.hat?.shape, pet.hat?.color, opts.hat?.color, opts.pose || '', opts.bubble !== false, !!opts.glow,
    !!opts.waking, !!opts.mystery, !!opts.hatching, !!opts.born, opts.sil || '', !!opts.still]);
  let node = petCache.get(k);
  if (!node) {
    const doc = new DOMParser().parseFromString(petSVG(pet, opts).replace('<svg ', `<svg xmlns="${NS}" `), 'image/svg+xml');
    node = document.importNode(doc.documentElement, true);
    petCache.set(k, node);
  }
  return { k, node: node.cloneNode(true) };
}
// setPet fills el with an agent's pet doing its agent's pose, the ice
// cracking off when it wakes, the egg bursting while it hatches and the new
// pet popping in. more: waking, mystery ("?" where its hat will be),
// bubble (false: the pose without its bubble), hatching (the egg bursts),
// born (the new pet pops in).
export function setPet(el, a, more = {}) {
  const { k, node } = petNode(a.pet, { hat: a.hat, pose: poseOf(a), ...more });
  if (el.dataset.pose === `pet${k}`) return;
  el.dataset.pose = `pet${k}`;
  el.className = `spr pet dk${el.classList.contains('off') ? ' off' : ''}`;
  el.replaceChildren(node);
  watchPet(el);
}
// Pets off screen hold still: their motion pauses until they scroll back.
const petSeen = typeof IntersectionObserver === 'function'
  ? new IntersectionObserver((es) => es.forEach((e) => e.target.classList.toggle('off', !e.isIntersecting))) : null;
const petWatched = new WeakSet();
function watchPet(el) {
  if (!petSeen || petWatched.has(el)) return;
  petWatched.add(el);
  petSeen.observe(el);
}

// critter: the settings' own critter, drawn rect by rect: pose hi (eyes
// open), wait (a question mark beside it) or idle (asleep); spin turns a
// propeller hat. The logo, About, the CPU list and a project's face use it.
function hatCells(f, fill, cls) {
  const g = sv('g', { class: cls });
  f.rows.forEach((row, r) => [...row].forEach((ch, c) => {
    if (fill[ch]) g.append(sv('rect', { x: f.x + c, y: f.top + r, width: 1, height: 1.04, fill: fill[ch] }));
  }));
  for (const [ex, ey, ch] of f.extras || []) g.append(sv('rect', { x: ex, y: ey, width: 1, height: 1, fill: fill[ch] }));
  return g;
}

export function critter({ pose = 'hi', bot = false, hat = null, spin = false, body = '#FF4D00', cut = '#141412', centre = false } = {}) {
  const r = (x, y, w, hh, f) => sv('rect', { x, y, width: w, height: hh, fill: f });
  const g = sv('svg', { viewBox: '0 -4 18 13', 'shape-rendering': 'crispEdges', 'aria-hidden': 'true', focusable: 'false' });
  const fy = bot ? 0 : -0.5;
  if (bot) g.append(sv('path', { d: BOT_BODY, fill: body }), r(4, 5.4, 6, 1.6, cut), r(1, 1, 1, 2, body), r(12, 1, 1, 2, body));
  else g.append(r(1, 0, 12, 6, body), r(0, 2, 1, 2, body), r(13, 2, 1, 2, body));
  if (pose === 'idle') g.append(r(3.5, 3.2 + fy, 2, 0.55, cut), r(8.5, 3.2 + fy, 2, 0.55, cut));
  else { const y = (pose === 'wait' ? 1 : 2) + fy; g.append(r(4, y, 1, 2, cut), r(9, y, 1, 2, cut)); }
  if (bot) g.append(r(3.5, 7, 2, 1.4, body), r(8.5, 7, 2, 1.4, body));
  else for (const x of [2, 4, 9, 11]) g.append(r(x, 6, 1, 1.6, body));
  const pix = (rows, x0, w, hh, y0) => rows.forEach((row, ri) => [...row].forEach((ch, ci) => { if (ch === '#') g.append(r(x0 + ci * w, y0 + ri * hh, w, hh, body)); }));
  if (pose === 'wait') pix(['###', '..#', '.#.', '...', '.#.'], 14.5, 1.1, 0.9, -4);
  if (pose === 'idle') { pix(['###', '..#', '.#.', '#..', '###'], 14.6, 0.55, 0.55, -2.4); pix(['###', '.#.', '###'], 16.8, 0.45, 0.45, -3.8); }
  const art = hat && HAT_ART[hat.shape];
  if (art) {
    const [a, b] = HAT_COLORS[hat.color] || HAT_COLORS.ink;
    const fill = { a, b, c: '#F7F4EC', d: '#0A0A0A' };
    const frames = bot ? art.onigiri : art.critter;
    if (spin && frames.length === 4) frames.forEach((f, i) => g.append(hatCells(f, fill, `hp hp${i}${i ? ' hpo' : ''}`)));
    else g.append(hatCells(bot ? art.onigiriStill : art.critterStill, fill, ''));
  }
  return h('span', { class: `spr${centre ? ' c' : ''}${spin ? ' spin' : ''}`, 'aria-hidden': 'true' }, g);
}

// projectFace: a project's critter, waving, in its hat (a bot for Codex).
export function projectFace(p) {
  const f = h('span', { class: 'face' });
  f.append(critter({ pose: 'hi', bot: p.tool === 'codex', hat: p.hat || null, body: '#FF4D00', cut: '#141412', centre: true }));
  return f;
}
