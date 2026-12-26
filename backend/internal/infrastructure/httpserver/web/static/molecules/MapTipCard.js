// MapTipCard: what the map's hover tooltip shows for an agent: its state glyph, its full name and
// its state; then one line (what it runs, asks or last said), cut to fit by the stylesheet. The
// agent's words go in as text.
//
// props: el (the tooltip's box). update({ name, tip }) draws it for an agent: tip is
// rules/mapLook.js tipLook's answer.

import { h } from '../atoms/dom.js';
import { tipGlyph, tipIcon } from '../atoms/mapIcons.js';

export function MapTipCard({ el }) {
  function update({ name, tip }) {
    el.className = `maptip st-${tip.state}`;
    const parts = [h('div', { class: 'tp-hd' },
      h('span', { class: 'tp-gl' }, tipGlyph(tip.state)),
      h('span', { class: 'tp-name', text: name }),
      h('span', { class: 'tp-st', text: tip.word }))];
    if (tip.line) {
      parts.push(h('div', { class: `tp-now ${tip.cls}`.trim() },
        h('span', { class: 'tp-ic' }, tipIcon(tip.icon)),
        h('span', { class: 'tp-tx', text: tip.line })));
    }
    el.replaceChildren(...parts);
  }
  return { el, update };
}
