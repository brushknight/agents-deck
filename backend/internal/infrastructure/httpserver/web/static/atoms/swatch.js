import { h } from './dom.js';
import { HAT_COLORS } from '../art/hats.js';
import { TOOL_COLORS, INK } from '../art/colors.js';

// acctColor: an account's colour, one of the hat colours (ink when it has none).
export const acctColor = (acc) => (HAT_COLORS[acc?.color] || HAT_COLORS.ink)[0];

// chipColor: the colour in a tile's corner: its Claude account's, else its tool's.
export const chipColor = (a) => (a.account ? acctColor(a.account) : TOOL_COLORS[a.tool] || INK);

// acctSwatch: a small square in an account's colour. The colour goes through
// element.style, which the dashboard's CSP allows; a style attribute would be dropped.
export function acctSwatch(acc) {
  const sw = h('i', { class: 'sw' });
  sw.style.setProperty('background', acctColor(acc));
  return sw;
}
