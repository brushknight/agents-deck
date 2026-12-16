import { h } from './dom.js';
import { HAT_COLORS } from '../deck-core.js';

// acctColor: an account's colour, one of the hat colours (ink when it has none).
export const acctColor = (acc) => (HAT_COLORS[acc?.color] || HAT_COLORS.ink)[0];

// acctSwatch: a small square in an account's colour. The colour goes through
// element.style, which the dashboard's CSP allows; a style attribute would be dropped.
export function acctSwatch(acc) {
  const sw = h('i', { class: 'sw' });
  sw.style.setProperty('background', acctColor(acc));
  return sw;
}
