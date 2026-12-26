// CpuBanner: on Home while the computer is busy: a warning (how busy, for
// how long, where the limit comes from, what waits, Send them now) and a
// link to who uses the CPU, in Settings, Agents.
//
// props:
//   cpu        system.cpu while it is busy (rules/cpu.js cpuOf)
//   agents     the deck's agents (who you slowed yourself)
//   machine    'Mac' or 'computer'
//   onRelease(button)  Send them now: queued prompts go in although it is busy
// update(props) is not needed: Home draws it again.

import { h } from '../atoms/dom.js';
import { icon } from '../atoms/icon.js';
import { Button } from '../atoms/Button.js';
import { say, pct } from '../rules/formats.js';
import { plural } from '../rules/words.js';
import { limitSays, minutesSince } from '../rules/cpu.js';

export function CpuBanner({ cpu: c, agents, machine, onRelease }) {
  const under = `under ${c.limit - 10}% for a minute`;
  let what = `Nothing is held: Hold queued prompts is off in Settings, Agents.`;
  if (c.released) what = `Queued prompts go in anyway until it is ${under}.`;
  else if (c.hold && c.held) what = `${plural(c.held, 'queued prompt')} wait${c.held === 1 ? 's' : ''} until it is ${under}.`;
  else if (c.hold) what = `Queued prompts wait until it is ${under}.`;
  const byYou = (id) => (c.slowedByYou ? c.slowedByYou.includes(id) : !!agents.find((x) => x.id === id)?.slowedByYou);
  const picked = (c.slowed || []).filter((id) => !byYou(id)).length; // the guard's picks, not yours
  if (picked) {
    what += ` ${picked === 1 ? 'The heaviest agent runs' : `The ${say(picked).toLowerCase()} heaviest agents run`} in the background until ${what.endsWith('for a minute.') ? 'then' : `the ${machine} is calm`}.`;
  }
  const el = h('div', { class: 'ask cpuask', role: 'status' },
    h('span', { class: 'af', 'aria-hidden': 'true' }, icon('gauge', 30, 2.2)),
    h('span', { class: 'grow' },
      h('b', {}, h('span', { class: 'sr' }, `${machine === 'Mac' ? 'The Mac' : 'This computer'} is busy. `), `${pct(c.percent)} of the CPU for ${minutesSince(c.since)}. ${limitSays(c)}`),
      h('span', {}, what, ' ', h('a', { href: '#agents/cpu-top', 'data-k': 'cpu-who' }, 'Who uses it'))),
    c.hold && c.held ? Button({ text: 'Send them now', onClick: (e) => onRelease(e.currentTarget), cls: 'dark fix', attrs: { 'data-k': 'cpu-release' } }).el : null);
  return { el };
}
