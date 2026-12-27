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
//   machine    in a workspace of more than one machine, the machine it runs
//              on: { name, color }; its letter goes in the top left corner.
//              Absent on a deck of one machine
//   away       the word for a machine out of reach (the service's). While
//              its machine is (agent.reachable false), the tile is grey and
//              dashed, keeping the rest of its last state, word or not; with
//              the word it says so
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
import { MachineLetter } from '../atoms/MachineLetter.js';
import { awayOf } from '../rules/machines.js';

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
  let mn = null; // the machine's letter, while there is one
  let mood, wakeUntil;

  function update({ agent: a, selected, current: cur, fx, machine, away: awayWord }) {
    const cls = tileClass(a);
    const ready = !!a.pet?.ready && cls !== 'wait' && cls !== 'err';
    const out = outUntil(a) && cls !== 'wait' ? outUntil(a) : '';
    // Grey from the agent alone (reachable false); the away word is only
    // the text, so a failed read of the word still greys the tile.
    const gone = awayOf(a);
    const meta = gone && awayWord ? awayWord : ready ? 'ready to hatch' : out ? `out · ${whenText(out)}` : tileMeta(a, now());
    const mk = machine ? `${machine.name}|${machine.color}` : '';
    const pct = a.status === 'running' && !out ? ctxPct(a) : 0;
    const queued = a.queued || 0;
    const next = `${cls}|${agentName(a)}|${meta}|${pct}|${chipColor(a)}|${queued}|${selected ? 'cur' : ''}|${out}|${mk}|${gone}`;
    if (sig !== next) {
      sig = next;
      el.className = `tile ${cls}${ready ? ' hatchy' : ''}${out ? ' uout' : ''}${cur ? ' cur' : ''}${gone ? ' mngone' : ''}`;
      mn?.remove();
      mn = machine ? MachineLetter({ name: machine.name, color: machine.color, off: gone, title: gone ? `on ${machine.name}${awayWord ? `, ${awayWord}` : ''}` : `runs on ${machine.name}` }).el : null;
      if (mn) el.prepend(mn);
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
      el.setAttribute('aria-label', `${agentName(a)}, ${a.status === 'waiting' && !gone ? 'needs you' : meta}${queued ? `, ${queued} queued` : ''}${machine ? `, on ${machine.name}` : ''}`);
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
