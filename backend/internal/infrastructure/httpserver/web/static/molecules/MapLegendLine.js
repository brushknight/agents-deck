// MapLegendLine: one sample line in the map's legend, 64 x 20: a link's line, or a traffic route
// with comets held still in the map's colours (art/mapArt.js MOTION). The board draws its sample
// lines 3x and shows them at a third.
//
// props: kind: "pipe", "sent", "back", "unknown", or a train of 1, 2 or 3 comets.

import { sv } from '../atoms/dom.js';
import { MOTION, PIPE, QMARK, LINE_PX, ROUTE, LEGEND_QNODE } from '../art/mapArt.js';

export const LEGEND_K = 3;

export function MapLegendLine({ kind }) {
  const K = LEGEND_K, M = MOTION.comet, w = 64 * K, h = 20 * K, y = h / 2;
  const x0 = kind === 'unknown' ? 18 * K : 2 * K, len = w - 2 * K - x0;
  const d = `M${x0} ${y}H${w - 2 * K}`;
  const gap = Math.ceil(len) + M.tail + 40;
  // A comet with its head's front at distance at along the line.
  const comet = (at) => [
    sv('path', { d, fill: 'none', 'stroke-linecap': 'round', stroke: M.out.tail, 'stroke-width': M.width * K, opacity: M.out.tailAlpha, 'stroke-dasharray': `${M.tail} ${gap}`, 'stroke-dashoffset': -(at - M.tail) }),
    sv('path', { class: 'mlg-out', d, fill: 'none', 'stroke-linecap': 'round', stroke: M.out.head, 'stroke-width': M.headWidth * K, opacity: M.out.headAlpha, 'stroke-dasharray': `${M.head} ${gap}`, 'stroke-dashoffset': -(at - M.head) }),
  ];
  let marks = [];
  if (kind === 'sent' || kind === 'unknown') marks = comet(len * 0.85);
  else if (kind === 'back') { // a result runs back toward the line's start: held near the left end, head first
    const from = (len * 0.15).toFixed(1);
    marks = [
      sv('path', { d, fill: 'none', 'stroke-linecap': 'round', stroke: M.back.tail, 'stroke-width': M.width * K, opacity: M.back.tailAlpha, 'stroke-dasharray': `0 ${from} ${M.tail} 999` }),
      sv('path', { class: 'mlg-back', d, fill: 'none', 'stroke-linecap': 'round', stroke: M.back.head, 'stroke-width': M.headWidth * K, opacity: M.back.headAlpha, 'stroke-dasharray': `0 ${from} ${M.head} 999` }),
    ];
  } else if (typeof kind === 'number') for (let q = 0; q < kind; q++) marks.push(...comet((len * (q + 0.9)) / kind));
  const qn = kind !== 'unknown' ? [] : [
    sv('circle', { cx: 8 * K, cy: y, r: 7 * K, fill: LEGEND_QNODE.fill, stroke: LEGEND_QNODE.stroke, 'stroke-width': 1.5 * K, 'stroke-dasharray': `${3 * K} ${2 * K}` }),
    sv('text', { x: 8 * K, y: y + 3.5 * K, 'font-family': 'Roboto Mono', 'font-weight': '700', 'font-size': 9 * K, fill: QMARK, 'text-anchor': 'middle' }, '?'),
  ];
  // A link's line is a solid pipe; every traffic sample sits on a route as the map draws it (ROUTE).
  const base = kind === 'pipe' ? sv('path', { d, fill: 'none', stroke: PIPE, 'stroke-width': LINE_PX * K })
    : sv('path', { d, fill: 'none', stroke: ROUTE.color, 'stroke-width': ROUTE.width * K, 'stroke-dasharray': ROUTE.dash.map((v) => v * K).join(' ') });
  const el = sv('svg', { width: 64, height: 20, viewBox: `0 0 ${w} ${h}`, overflow: 'visible', 'aria-hidden': 'true' }, base, marks, qn);
  return { el };
}
