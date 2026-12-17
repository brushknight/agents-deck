// The critter and the pet as SVG elements, drawn from the deck's own art
// (art/critter.js, art/pets.js), cached by what they show.

import { NS } from './dom.js';
import { spriteSVG } from '../art/critter.js';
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
