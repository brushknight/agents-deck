// PageBars: the deck's pages under the grid: a button per page (orange when
// an agent there asks you), ‹ and › on either side, and in Panel view the
// "Needs you" mark at the left: how many are there, solid orange while you
// are on it.
//
// PageBars({ cls }): the bar's classes. update(props) draws it again:
//   lead, tail   what goes before and after the buttons (labels, the View
//                switch); with pages null, only they show
//   pages        how many numbered buttons
//   current      the page shown (NEEDS: the "Needs you" screen)
//   max          ‹ › stop before this page (defaults to pages)
//   hot(p)       an agent on page p asks you
//   sayHot       the hot page's label says so
//   needsYou     the "Needs you" mark's count; leave it out for no mark
//   onPage(p)    turn to page p

import { h } from '../atoms/dom.js';
import { NEEDS } from '../rules/deckPages.js';

export function PageBars({ cls = 'pager' } = {}) {
  const el = h('div', { class: cls });
  function update({ lead = [], tail = [], pages = null, current: cur = 0, max = pages, hot = () => false, sayHot = false, needsYou, onPage }) {
    if (pages === null) { el.replaceChildren(...lead, ...tail); return; }
    const btns = [];
    if (needsYou !== undefined) {
      btns.push(h('button', { type: 'button', class: 'pg ny', 'aria-current': cur === NEEDS ? 'page' : null, 'aria-label': `Needs you: ${needsYou} ${needsYou === 1 ? 'agent' : 'agents'} (←)`,
        title: 'Needs you: the agents at work, asking you or hungry', onclick: () => onPage(NEEDS) }, cur === NEEDS ? '' : String(needsYou)));
    }
    for (let p = 0; p < pages; p++) {
      const on = hot(p);
      btns.push(h('button', { type: 'button', class: `pg${on ? ' hot' : ''}`, 'aria-current': p === cur ? 'page' : null, 'aria-label': `Page ${p + 1}${on && sayHot ? ', an agent there needs you' : ''}`,
        onclick: () => onPage(p) }, String(p + 1)));
    }
    const min = needsYou !== undefined ? NEEDS : 0;
    const arr = (dir, label, glyph) => h('button', { type: 'button', class: 'pg arr', 'aria-label': label, disabled: cur + dir < min || cur + dir >= max, onclick: () => onPage(cur + dir) }, glyph);
    el.replaceChildren(...lead, arr(-1, 'Previous page (←)', '‹'), ...btns, arr(1, 'Next page (→)', '›'), ...tail);
  }
  return { el, update };
}
