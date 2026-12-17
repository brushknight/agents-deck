// The map's icons as SVG elements, from its drawings (art/mapArt.js): built with the DOM, never
// from a string.

import { sv } from './dom.js';
import { CLOCK, LEGEND_ICON, TOOL_ICONS, TIP_GLYPH, TIP_ICON, LINK_ICONS } from '../art/mapArt.js';

const parts = (list) => list.map(([tag, attrs]) => sv(tag, attrs));

// A stroked line icon on the 24 grid, in the text colour.
const stroked = (size, width, list) => sv('svg', { width: size, height: size, viewBox: '0 0 24 24', fill: 'none', stroke: 'currentColor',
  'stroke-width': width, 'stroke-linecap': 'round', 'stroke-linejoin': 'round', 'aria-hidden': 'true' }, parts(list));

/** toolIcon: a tool's icon, 18 px. @param {keyof typeof TOOL_ICONS} name */
export const toolIcon = (name) => stroked(18, 1.8, TOOL_ICONS[name]);

/** legendIcon: the legend's help glyph. @param {number} size */
export const legendIcon = (size) => stroked(size, 1.8, LEGEND_ICON);

/** linkIcon: the link bar's delete, or the "can't link" badge. @param {keyof typeof LINK_ICONS} name */
export const linkIcon = (name) => stroked(LINK_ICONS[name].size, LINK_ICONS[name].width, LINK_ICONS[name].parts);

/** clockIcon: a stuck agent's clock. */
export const clockIcon = () => sv('svg', CLOCK.svg, parts(CLOCK.parts));

/** tipGlyph: the tooltip's state glyph, 18 px, in its state's colour. @param {string} state */
export const tipGlyph = (state) => sv('svg', { width: 18, height: 18, viewBox: '0 0 24 24', 'aria-hidden': 'true' }, parts(TIP_GLYPH[state] || []));

/** tipIcon: the tooltip line's icon, 16 px. @param {string} name */
export const tipIcon = (name) => sv('svg', { width: 16, height: 16, viewBox: '0 0 24 24', 'aria-hidden': 'true', fill: 'none', stroke: 'currentColor',
  'stroke-width': '1.9', 'stroke-linecap': 'round', 'stroke-linejoin': 'round' }, parts(TIP_ICON[name] || []));
