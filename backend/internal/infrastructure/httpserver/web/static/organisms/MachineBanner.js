// MachineBanner: over Home, one per machine, when a machine of the
// workspace goes out of reach and when it is back. Away: since when and
// for how long, that its agents keep running there and nothing restarts by
// itself, who was waiting on you there, and the calls that wait to go out.
// Back: when, and how many waiting calls went out.
//
// props:
//   kind       'away' or 'back'
//   machine    { name, color, awaySince, waiting } (/admin/v1/machines)
//   word       the service's word for a machine that can't be reached
//   now        the time now (ms), for "· 12 min"
//   asking     away: how many of its agents were waiting on you
//   at         back: when it came back (ISO); waited: the calls that went out
//   onDismiss  away: Do nothing (hidden until its next absence; absent:
//              no button, as with "Do nothing" in Settings); back: OK
// Returns { el }: Home draws it again.

import { h } from '../atoms/dom.js';
import { Button } from '../atoms/Button.js';
import { MachineLetter } from '../atoms/MachineLetter.js';
import { plural } from '../rules/words.js';
import { whenAt } from '../rules/time.js';
import { awayFor } from '../rules/machines.js';

export function MachineBanner({ kind, machine: m, word, now, asking = 0, at, waited = 0, onDismiss }) {
  const letter = MachineLetter({ name: m.name, color: m.color, off: kind === 'away', size: 'sm' }).el;
  let title, line, btn = null;
  if (kind === 'back') {
    title = `${m.name} is back · ${whenAt(at)}`;
    line = ['', waited ? `${plural(waited, 'waiting call')} went out` : 'nothing was waiting', 'nothing was restarted'].join(' · ');
    btn = Button({ text: 'OK', onClick: () => onDismiss(), attrs: { 'data-k': `mn-back-${m.name}` } }).el;
  } else {
    const since = m.awaySince ? ` since ${whenAt(m.awaySince)} · ${awayFor(m.awaySince, now)}` : '';
    title = `${m.name} is ${word}${since}`;
    const bits = ['', 'its agents keep running there, nothing restarts by itself'];
    if (asking) bits.push(`${asking === 1 ? 'one is' : `${asking} are`} waiting on you`);
    if (m.waiting) bits.push(`${plural(m.waiting, 'call')} ${m.waiting === 1 ? 'waits' : 'wait'} and ${m.waiting === 1 ? 'goes' : 'go'} out once it is back`);
    line = bits.join(' · ');
    if (onDismiss) btn = Button({ text: 'Do nothing', onClick: () => onDismiss(), attrs: { 'data-k': `mn-away-${m.name}`, title: 'Hide this until the next time it is out of reach' } }).el;
  }
  const el = h('div', { class: `blk mnban ${kind}`, role: 'status', 'data-machine': m.name },
    h('div', { class: 'row thin' }, letter,
      h('span', { class: 'grow' }, h('b', {}, title), h('span', { class: 'mono sub' }, line)),
      btn ? h('span', { class: 'r' }, btn) : null));
  return { el };
}
