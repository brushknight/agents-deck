// AgentFace: an agent where a small face of it goes (the Needs you list, the
// mini deck, the CPU list): its pet while it has one, else its critter.
// Pets everywhere: never a critter for an agent with a pet.
//
// props: cls (the span's classes), agent, pose, fx ({ hatching, born }: an
// egg bursting, a pet popping in). setFace draws one into a span you have.

import { h } from './dom.js';
import { setSprite, setPet } from './sprite.js';

export function setFace(el, a, pose, fx = {}) {
  if (a?.pet) {
    setPet(el, a, { ...fx, pose, bubble: false });
    el.style.setProperty('--pb', petFloor(el));
  } else setSprite(el, pose, a?.tool || 'claude', a?.hat || null, { bubble: false });
}

// petFloor: the lowest row the pet's art reaches, in pet pixels (13 for a
// grown-up, 14 for a baby, 15 for a cracked egg), so a face can stand every
// pet on the same floor. Measured once per drawing.
const petFloors = new Map();
function petFloor(el) {
  const k = el.dataset.pose;
  if (!petFloors.has(k)) {
    let b = 13;
    for (const p of el.querySelectorAll('path'))
      for (const m of (p.getAttribute('d') || '').matchAll(/M(-?[\d.]+) (-?[\d.]+)h(-?[\d.]+)v(-?[\d.]+)/g)) b = Math.max(b, +m[2] + +m[4]);
    petFloors.set(k, b);
  }
  return petFloors.get(k);
}

export function AgentFace(props) {
  const el = h('span', { class: props.cls });
  const update = ({ agent, pose, fx }) => setFace(el, agent, pose, fx);
  update(props);
  return { el, update };
}
