// AgentTile: one agent on the deck (Home, Panel view, the map): its critter
// or pet, its name and its state in a line; the corner in its account's or
// tool's colour; the border as the context used while it runs; "+2" for
// prompts queued. It is kept per agent and updated in place, so its critter
// keeps moving. The tile opens the agent (#home/<id>), or closes it again
// when it is the one open.
//
// props (each update gets them all again):
//   agent      the agent from /v1/state
//   selected   it is the agent the address names (#home/<id>, #map/<id>)
//   current    selected on Home: outlined, and the tile closes it
//   fx         { hatching, born }: its egg bursting, its pet popping in
//   drag       given once: drag(el, id) makes the tile draggable (Home's
//              drag to rearrange)
// Returns { el, update(props), spr, ch }: the critter's and the corner's
// elements, which the map dims for an idle agent.

import { h } from '../atoms/dom.js';
import { setSprite, setPet } from '../atoms/sprite.js';
import { chipColor } from '../atoms/swatch.js';
import { agentName, outUntil } from '../rules/agent.js';
import { plural, ctxPct, tileMeta } from '../rules/words.js';
import { whenText } from '../rules/time.js';
import { now } from '../rules/clock.js';
import { poseOf, tileClass } from '../rules/look.js';
import { TERM } from '../art/colors.js';

export function AgentTile(props) {
  const a0 = props.agent;
  const ring = h('i', { class: 'ring', 'aria-hidden': 'true' });
  const ch = h('i', { class: 'ch', 'aria-hidden': 'true' });
  const spr = h('span', { class: 'spr c dk', 'aria-hidden': 'true' });
  const tn = h('span', { class: 'tn' });
  const tm = h('span', { class: 'tm' });
  const qb = h('span', { class: 'qb', hidden: true });
  const el = h('a', { class: 'tile', href: `#home/${encodeURIComponent(a0.id)}`, draggable: 'true', 'data-id': a0.id }, ring, ch, qb, spr, tn, tm);
  if (props.drag) props.drag(el, a0.id);
  let sig = '';
  let mood, wakeUntil;

  function update({ agent: a, selected, current: cur, fx }) {
    const cls = tileClass(a);
    const ready = !!a.pet?.ready && cls !== 'wait' && cls !== 'err';
    const out = outUntil(a) && cls !== 'wait' ? outUntil(a) : '';
    const meta = ready ? 'ready to hatch' : out ? `out · ${whenText(out)}` : tileMeta(a, now());
    const pct = a.status === 'running' && !out ? ctxPct(a) : 0;
    const queued = a.queued || 0;
    const next = `${cls}|${agentName(a)}|${meta}|${pct}|${chipColor(a)}|${queued}|${selected ? 'cur' : ''}|${out}`;
    if (sig !== next) {
      sig = next;
      el.className = `tile ${cls}${ready ? ' hatchy' : ''}${out ? ' uout' : ''}${cur ? ' cur' : ''}`;
      el.setAttribute('href', cur ? '#home' : `#home/${encodeURIComponent(a.id)}`);
      if (cur) el.setAttribute('aria-current', 'true'); else el.removeAttribute('aria-current');
      tn.textContent = agentName(a);
      tm.textContent = meta;
      ring.hidden = !pct;
      ring.style.setProperty('--p', `${pct}%`);
      ch.style.background = cls === 'wait' ? TERM : chipColor(a);
      // Prompts waiting for its turn to end: "+2" in the corner.
      qb.hidden = !queued;
      qb.textContent = `+${queued}`;
      qb.title = queued ? `${plural(queued, 'prompt')} queued: ${queued === 1 ? 'it goes' : 'they go'} in when this turn ends` : '';
      el.setAttribute('aria-label', `${agentName(a)}, ${a.status === 'waiting' ? 'needs you' : meta}${queued ? `, ${queued} queued` : ''}`);
    }
    if (a.pet) {
      // Woken from hibernation (it ate): the ice cracks off, once.
      if (mood === 'asleep' && a.pet.mood !== 'asleep') wakeUntil = Date.now() + 2000;
      mood = a.pet.mood;
      setPet(spr, a, { ...fx, waking: Date.now() < (wakeUntil || 0) });
    } else {
      spr.className = 'spr c dk';
      setSprite(spr, poseOf(a), a.tool, a.hat);
    }
  }

  update(props);
  return { el, update, spr, ch };
}
