// SummaryStrip: the strip over Home's deck: the CPU while the guard watches
// it, who needs you, updates ready, boards waiting, and the service.
//
// props: cpu ({ percent, busy, second }: the CPU cell, or null), need (how
// many agents need you), needHref (where that cell goes), updates, onUpdates
// (a click on the updates cell, or null), boards, ok (the service answers),
// version. update(props) draws it again.

import { h, put } from '../atoms/dom.js';
import { pct } from '../rules/formats.js';

export function SummaryStrip(props) {
  const el = h('nav', { class: 'strip', 'aria-label': 'Summary' });
  function update({ cpu: c, need, needHref, updates: nUpd, onUpdates, boards: nBoards, ok, version }) {
    el.className = `strip${c ? ' cpu' : ''}`;
    put(el,
      c ? h('a', { href: '#agents/cpu', class: c.busy ? 'hotc' : '' }, h('span', { class: 'n' }, pct(c.percent)), h('span', { class: 'l' }, 'CPU', h('br'), c.second)) : null,
      h('a', { href: needHref, class: need ? 'hotc' : '' }, h('span', { class: 'n' }, String(need)), h('span', { class: 'l' }, need === 1 ? 'agent' : 'agents', h('br'), need === 1 ? 'needs you' : 'need you')),
      h('a', { href: '#updates', onclick: onUpdates }, h('span', { class: 'n' }, String(nUpd)), h('span', { class: 'l' }, nUpd === 1 ? 'update' : 'updates', h('br'), 'ready')),
      h('a', { href: '#boards' }, h('span', { class: 'n' }, String(nBoards)), h('span', { class: 'l' }, nBoards === 1 ? 'board' : 'boards', h('br'), 'waiting')),
      h('a', { class: 'st', href: '#troubleshoot' },
        h('span', {}, h('span', { class: 'p' }, '$'), ' ', h('span', { class: 'w' }, 'agentctl status')),
        h('span', {}, ok ? h('span', { class: 'okc' }, 'running') : h('span', { class: 'badc' }, 'not answering'), ` ${version || ''}`)));
  }
  update(props);
  return { el, update };
}
