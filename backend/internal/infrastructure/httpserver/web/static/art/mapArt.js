// The agent map's own drawing: the colours its canvas and scripts paint
// (lines, comets, the "?" node, a project's tag, the half oranges), the
// comets' motion, and its icons as SVG parts ([tag, attributes], drawn by
// atoms/mapIcons.js). The stylesheet's colours are tokens (settings.css).

import { ORANGE, PANEL, DIM } from './colors.js';

export const PIPE = 'rgba(255, 255, 255, 0.12)'; // the website's pipe: the site's neutral grey
export const QMARK = '#9A968C'; // the "?" node: the site's muted ink
export const PIPE_LIGHT = 'rgba(10, 10, 10, 0.22)'; // the light wall's pipe
export const QMARK_LIGHT = '#55524B';
export const LINE_PX = 1.5; // a pipe's width on screen

// A traffic route as drawn: dashed and thinner than a pipe, in the comets' pale ink, so it never
// reads as a link's line. Widths and dashes in screen pixels.
export const ROUTE = { width: 1, dash: [3, 4], color: 'rgba(232, 228, 220, 0.5)', light: 'rgba(28, 26, 23, 0.55)' };

/**
 * One comet colouring: the tail, and the head with its glow (CSS drop-shadow blur radius, in map
 * units, so it grows and shrinks with the zoom as the board's does).
 * @typedef {Object} CometLook
 * @property {string} tail
 * @property {number} tailAlpha
 * @property {string} head
 * @property {number} headAlpha
 * @property {MapGlow[]} glow  a drop-shadow chain, in the board's order; empty: no glow
 */
/**
 * One drop-shadow under a comet's head.
 * @typedef {Object} MapGlow
 * @property {number} blur  in map units
 * @property {string} color
 */
/**
 * The comet's motion, from the design. Lengths are in map units, widths in screen pixels.
 * @typedef {Object} CometMotion
 * @property {number} speed  map units a second; a comet takes (line + tail) / speed, linear
 * @property {number} tail  the tail's length
 * @property {number} head  the head's length, at the tail's front
 * @property {number} width  the tail's width on screen
 * @property {number} headWidth  the head's width on screen
 * @property {number} wallFps  frames a second while a comet flies on the wall
 * @property {CometLook} out  along the line (a prompt)
 * @property {CometLook} back  against it (a result)
 * @property {CometLook} backLight  against it, on the light wall
 */
/**
 * Every motion the map draws on its canvas. The CSS animations (the error ring) take theirs from
 * the --map-* custom properties in settings.css.
 * @typedef {Object} MapMotion
 * @property {CometMotion} comet
 */

// MOTION: the map's canvas motion, in one place.
// A comet is one event: it runs its line once, linear, and is gone. Its head starts at the
// sender and runs (line + tail) at MOTION.comet.speed, so the tail leaves the line at the far
// end. A train of n spaces its comets by 1/n of one comet's run, as the board does.
/** @type {MapMotion} */
export const MOTION = {
  comet: {
    speed: 200, tail: 72, head: 16, width: 3, headWidth: 3.25, wallFps: 30,
    out: { tail: '#f97316', tailAlpha: 0.32, head: '#ffe0bd', headAlpha: 0.68,
      glow: [{ blur: 4.5, color: '#fb923c' }, { blur: 11, color: 'rgba(249, 115, 22, 0.75)' }] },
    back: { tail: '#E8E4DC', tailAlpha: 0.32, head: '#ffffff', headAlpha: 0.68, glow: [{ blur: 4.5, color: 'rgba(232, 228, 220, 0.9)' }] },
    backLight: { tail: '#1C1A17', tailAlpha: 0.32, head: '#1C1A17', headAlpha: 0.68, glow: [] },
  },
};

// LINK_LOOK: how an edited line looks (the design), widths and dashes in screen pixels.
export const LINK_LOOK = {
  hover: '#E8E4DC', halo: 'rgba(232, 228, 220, 0.14)', haloW: 9, w: 2.5, sel: '#FF4D00',
  ghost: 'rgba(255, 77, 0, 0.35)', ghostW: 2, ghostDash: [4, 6], dash: [7, 6],
};

// A project's colour: its agents' hat colour (ink lifted so it reads on the dark map), the
// hats' set without ink, in the hats' order: teal, blue, yellow, green, purple, pink, sky.
export const TAG_COLORS = ['#4FB3A6', '#6F8FD8', '#E8B94A', '#6DBE6A', '#A68BD8', '#E58BB0', '#5EC4D6'];

// The deck's oranges a half tile shows at half chroma (atoms/halfTint.js halfVars).
export const HALF = { orange: ORANGE, orange2: '#FF6A2E', stripe: [255, 77, 0] };

// The legend's "?" node: the panel's fill and the dim ink's dashed ring.
export const LEGEND_QNODE = { fill: PANEL, stroke: DIM };

// ---- icons: SVG parts, each [tag, attributes] in the order they are written --------------

// The clock of a stuck agent, on its tile and in the legend.
export const CLOCK = {
  svg: { viewBox: '0 0 16 16', width: '100%', height: '100%', fill: 'none', stroke: '#0A0A0A', 'stroke-width': '2', 'aria-hidden': 'true' },
  parts: [['circle', { cx: '8', cy: '8', r: '5.5' }], ['path', { d: 'M8 5v3.4l2.2 1.4' }]],
};

// The board's help button glyph (the legend's button).
export const LEGEND_ICON = [['circle', { cx: '12', cy: '12', r: '8.5' }], ['path', { d: 'M9.6 9.6a2.5 2.5 0 1 1 3.4 2.3c-.6.3-1 .8-1 1.5v.6M12 16.6v.4' }]];

// The tools' icons, 18 px, stroked.
export const TOOL_ICONS = {
  arrow: [['path', { d: 'M6 3.5l12 7.5-5.2 1.3 3.2 6.2-2.4 1.2-3.2-6.2L6 17z', fill: 'currentColor', stroke: 'none' }]],
  hand: [['path', { d: 'M8 12V6.5a1.5 1.5 0 0 1 3 0V11M11 10.5V5a1.5 1.5 0 0 1 3 0v5.5M14 10.5V6.5a1.5 1.5 0 0 1 3 0V14a6 6 0 0 1-6 6h-.5a6 6 0 0 1-4.6-2.2L4 15.5a1.6 1.6 0 0 1 2.3-2.2L8 15' }]],
  fit: [['path', { d: 'M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5' }]],
  stuck: [['circle', { cx: '12', cy: '12', r: '8' }], ['path', { d: 'M12 7.5V12l3 2' }]],
  error: [['rect', { x: '5', y: '5', width: '14', height: '14', 'stroke-width': '2.4' }]],
  arrangeAll: [['rect', { x: '3.5', y: '3.5', width: '7', height: '7' }], ['rect', { x: '13.5', y: '3.5', width: '7', height: '7' }], ['rect', { x: '3.5', y: '13.5', width: '7', height: '7' }], ['path', { d: 'M13.5 17a3.5 3.5 0 1 0 1-2.5M13.5 12.5v2.5h2.5' }]],
  arrange: [['rect', { x: '3.5', y: '3.5', width: '7', height: '7' }], ['rect', { x: '13.5', y: '3.5', width: '7', height: '7' }], ['rect', { x: '3.5', y: '13.5', width: '7', height: '7' }], ['rect', { x: '13.5', y: '13.5', width: '7', height: '7' }]],
  wall: [['rect', { x: '3', y: '4.5', width: '18', height: '12', rx: '1' }], ['path', { d: 'M8.5 20h7M12 16.5V20' }]],
  light: [['circle', { cx: '12', cy: '12', r: '4' }], ['path', { d: 'M12 3v2M12 19v2M3 12h2M19 12h2M5.6 5.6l1.4 1.4M17 17l1.4 1.4M5.6 18.4 7 17M17 7l1.4-1.4' }]],
  minus: [['path', { d: 'M6 12h12' }]],
  plus: [['path', { d: 'M6 12h12M12 6v12' }]],
};

// The tooltip's state glyphs (the design's GLY), each drawn in its state's colour (settings.css).
export const TIP_GLYPH = {
  working: [['path', { d: 'M7 5l11 7-11 7z', fill: 'currentColor' }]],
  idle: [['path', { d: 'M15.5 4.5a7.5 7.5 0 1 0 4 12.6 6 6 0 0 1-4-12.6z', fill: 'none', stroke: 'currentColor', 'stroke-width': '2.2', 'stroke-linejoin': 'round' }]],
  waiting: [['circle', { cx: '12', cy: '12', r: '9', fill: 'none', stroke: 'currentColor', 'stroke-width': '2.4' }],
    ['path', { d: 'M9.4 9.4a2.7 2.7 0 1 1 3.8 2.5c-.8.4-1.2 1-1.2 1.9v.6', fill: 'none', stroke: 'currentColor', 'stroke-width': '2.4', 'stroke-linecap': 'round' }],
    ['circle', { cx: '12', cy: '17.4', r: '1.4', fill: 'currentColor' }]],
  check: [['circle', { cx: '12', cy: '12', r: '6', fill: 'currentColor' }]],
  error: [['rect', { x: '4.5', y: '4.5', width: '15', height: '15', rx: '2', fill: 'none', stroke: 'currentColor', 'stroke-width': '2.6' }]],
};

// The tooltip line's icons (the design's IC).
export const TIP_ICON = {
  term: [['rect', { x: '3.5', y: '4.5', width: '17', height: '15', rx: '1' }], ['path', { d: 'M7.5 9.5l3 2.5-3 2.5M12.5 15h4' }]],
  ask: [['circle', { cx: '12', cy: '12', r: '8.5' }], ['path', { d: 'M9.6 9.6a2.5 2.5 0 1 1 3.4 2.3c-.6.3-1 .8-1 1.5v.6M12 16.6v.4' }]],
  answer: [['path', { d: 'M4 5.5h16v10H9l-5 4z' }]],
  prompt: [['path', { d: 'M4 12l16-7-5 15-3-6z' }], ['path', { d: 'M12 14l8-9' }]],
};

// Editing a link: the action bar's delete, and the badge of an agent a line can't go to.
export const LINK_ICONS = {
  delete: { size: 18, width: 1.9, parts: [['path', { d: 'M4.5 7h15M9.5 7V4.5h5V7M6.5 7l1 13h9l1-13' }]] },
  no: { size: 16, width: 2.4, parts: [['circle', { cx: '12', cy: '12', r: '8.5' }], ['path', { d: 'M6 18L18 6' }]] },
};
