// Half chroma on the page (rules/halfChroma.js): an idle agent's drawing, and the deck's oranges
// a half tile shows, at half vibrancy, never faded.

import { dim, halfRGB } from '../rules/halfChroma.js';
import { HALF } from '../art/mapArt.js';

/** dimDrawing: an SVG drawing's own colours at half chroma, and no fading. @param {Element} svg */
export function dimDrawing(svg) {
  for (const el of [svg, ...svg.querySelectorAll('*')]) {
    for (const at of ['fill', 'stroke', 'stop-color']) {
      const v = el.getAttribute(at);
      if (v) el.setAttribute(at, dim(v));
    }
    if (el.classList?.contains('hat')) el.removeAttribute('opacity'); // the deck fades an idle hat; the map doesn't
  }
}

// halfVars: the deck's CSS oranges at half chroma, as variables settings.css uses for a half
// tile (the drawing's own colours go through dimDrawing). Set through the CSSOM: the page's
// Content Security Policy allows no inline styles.
/** @param {HTMLElement} e */
export function halfVars(e) {
  const [r, g, b] = halfRGB(HALF.stripe);
  e.style.setProperty('--half-orange', dim(HALF.orange));
  e.style.setProperty('--half-orange2', dim(HALF.orange2));
  e.style.setProperty('--half-stripe', `rgba(${r}, ${g}, ${b}, 0.18)`);
}
