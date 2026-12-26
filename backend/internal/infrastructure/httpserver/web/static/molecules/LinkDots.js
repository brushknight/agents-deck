// LinkDots: how a board reaches this computer, small, on one line: a glyph
// and a dot for USB, Wi-Fi and Bluetooth, and the Wi-Fi's name.
//
// props: device. update(props) redraws it for another state of it.

import { h, put } from '../atoms/dom.js';
import { icon, dot } from '../atoms/icon.js';
import { VIA, VIA_ICON, linkStates } from '../rules/links.js';

export function LinkDots({ device }) {
  const el = h('span', { class: 'ldots', role: 'list', 'aria-label': 'Connections' });
  function update({ device: d }) {
    put(el, Object.entries(linkStates(d)).map(([k, [kind, word, sub]]) =>
      h('span', { class: `ld ${kind}`, role: 'listitem', title: `${VIA[k]}: ${word}${sub ? ` · ${sub}` : ''}` }, icon(VIA_ICON[k], 13, 1.8), dot(kind, `${VIA[k]} ${word}`), k === 'wifi' && sub ? h('span', { class: 'ssid' }, sub) : null)));
  }
  update({ device });
  return { el, update };
}
