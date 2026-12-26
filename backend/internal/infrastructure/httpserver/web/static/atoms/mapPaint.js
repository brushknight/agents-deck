// The map's canvas painting: a link's line, a traffic route, an edited line, the "?" node and a
// comet, on a 2D context the map has already moved to map units. The geometry is
// rules/mapPipes.js's; the colours are art/mapArt.js's.

import { dim } from '../rules/halfChroma.js';
import { QNODE, pipePath, traceAlong, tracePipe } from '../rules/mapPipes.js';
import { PIPE, PIPE_LIGHT, QMARK, QMARK_LIGHT, ROUTE } from '../art/mapArt.js';

// pipeColor: a line's colour. Half chroma only when both its agents are idle. The pipe is the
// site's neutral grey; a tint, if one comes, goes here.
/** @param {boolean} bothIdle @param {boolean} [light] the light wall */
export const pipeColor = (bothIdle, light = false) => {
  const c = light ? PIPE_LIGHT : PIPE;
  return bothIdle ? dim(c) : c;
};

/** strokePipe strokes a whole pipe. @param {CanvasRenderingContext2D} c @param {Object} p a MapPipe */
function strokePipe(c, p) {
  c.beginPath();
  tracePipe(c, p);
  c.stroke();
}

/** strokeLines strokes the links' lines, one path per colour: lines of one agent that share a
 * run (a tree, see freeRepair) read as one line there, never the sum of them.
 * @param {CanvasRenderingContext2D} c @param {Object[]} pipes @param {(id: string) => boolean} half @param {boolean} light */
export function strokeLines(c, pipes, half, light) {
  /** @type {Map<string, Path2D>} */
  const paths = new Map();
  for (const p of pipes) {
    const col = pipeColor(half(p.a) && half(p.b), light);
    if (!paths.has(col)) paths.set(col, new Path2D());
    tracePipe(paths.get(col), p);
  }
  for (const [col, path] of paths) {
    c.strokeStyle = col;
    c.stroke(path);
  }
}

/** strokeRoute strokes a traffic route: dashed, thin. @param {CanvasRenderingContext2D} c
 * @param {Object} p @param {number} s the zoom @param {boolean} light @param {boolean} dimmed both agents idle */
export function strokeRoute(c, p, s, light, dimmed) {
  c.save();
  c.lineWidth = ROUTE.width / s;
  c.setLineDash(ROUTE.dash.map((d) => d / s));
  c.strokeStyle = dimmed ? dim(light ? ROUTE.light : ROUTE.color) : light ? ROUTE.light : ROUTE.color;
  strokePipe(c, p);
  c.restore();
}

/** strokeLink strokes a pipe in one of the design's line looks. @param {CanvasRenderingContext2D} c
 * @param {Object} p @param {number} s the zoom @param {string} color @param {number} w width in
 * screen pixels @param {number[]} [dash] @param {CanvasLineCap} [cap] */
export function strokeLink(c, p, s, color, w, dash, cap = 'butt') {
  c.save();
  c.strokeStyle = color;
  c.lineWidth = w / s;
  c.lineCap = cap;
  c.setLineDash(dash ? dash.map((d) => d / s) : []);
  strokePipe(c, p);
  c.restore();
}

/** paintUnknown: the dashed line and its "?" node. @param {CanvasRenderingContext2D} c @param {Object} p
 * @param {{ s: number, light: boolean, dimmed: boolean, font: string }} o the zoom, the light wall,
 * the receiver idle, the mono font's family */
export function paintUnknown(c, p, { s, light, dimmed, font }) {
  const q = p.pts[0];
  c.save();
  c.setLineDash([4 / s, 4 / s]);
  c.strokeStyle = pipeColor(dimmed, light);
  c.beginPath();
  const e = p.pts[1], d = Math.hypot(e.x - q.x, e.y - q.y) || 1;
  c.moveTo(q.x + ((e.x - q.x) / d) * QNODE.r, q.y + ((e.y - q.y) / d) * QNODE.r); // from the circle's edge
  c.lineTo(e.x, e.y);
  c.stroke();
  const mark = light ? QMARK_LIGHT : QMARK;
  c.strokeStyle = dimmed ? dim(mark) : mark;
  c.lineWidth = 1.5 / s;
  c.beginPath();
  c.arc(q.x, q.y, QNODE.r, 0, Math.PI * 2);
  c.stroke();
  c.setLineDash([]);
  c.fillStyle = c.strokeStyle;
  c.font = `700 14px ${font || 'monospace'}`;
  c.textAlign = 'center';
  c.textBaseline = 'middle';
  c.fillText('?', q.x, q.y + 1);
  c.restore();
}

// ---- comets ---------------------------------------------------------------------------------

// FILTERS_2D: the canvas takes CSS filters (drop-shadow chains, as the board draws the glow).
const FILTERS_2D = typeof CanvasRenderingContext2D !== 'undefined' && 'filter' in CanvasRenderingContext2D.prototype;

/** dimLook: a comet look at half chroma, for a line between two idle agents. @param {Object} k a CometLook @returns {Object} */
export const dimLook = (k) => ({ ...k, tail: dim(k.tail), head: dim(k.head), glow: k.glow.map((g) => ({ blur: g.blur, color: dim(g.color) })) });

/** strokeAlong strokes the part of a pipe between two distances from its sender, along the same
 * path the pipe is drawn with (its corners included): from a, or from b when rev.
 * @param {CanvasRenderingContext2D} c @param {Object} path a PipePath @param {boolean} rev @param {number} from @param {number} to */
function strokeAlong(c, path, rev, from, to) {
  c.beginPath();
  if (rev) traceAlong(c, path, path.len - to, path.len - from); else traceAlong(c, path, from, to);
  c.stroke();
}

/** paintComet paints one comet in flight, its head's front at head map units from its sender.
 * @param {CanvasRenderingContext2D} c @param {Object} m the MapComet @param {Object} look its CometLook
 * @param {Object} M the comet's motion (art/mapArt.js MOTION.comet) @param {number} head
 * @param {number} s the zoom @param {number} dpr canvas pixels per CSS pixel */
export function paintComet(c, m, look, M, head, s, dpr) {
  const path = pipePath(m.pipe);
  c.save();
  c.lineCap = 'round';
  c.globalAlpha = look.tailAlpha;
  c.strokeStyle = look.tail;
  c.lineWidth = M.width / s;
  strokeAlong(c, path, m.rev, head - M.tail, head);
  c.globalAlpha = look.headAlpha;
  c.strokeStyle = look.head;
  c.lineWidth = M.headWidth / s;
  // The board's glow is a CSS drop-shadow chain; a canvas without filters gets the first as a shadow.
  const glow = look.glow.map((g) => `drop-shadow(0 0 ${g.blur * s * dpr}px ${g.color})`).join(' ');
  if (FILTERS_2D) c.filter = glow || 'none';
  else if (look.glow.length) { c.shadowColor = look.glow[0].color; c.shadowBlur = look.glow[0].blur * s * dpr; }
  strokeAlong(c, path, m.rev, head - M.head, head);
  c.restore();
}
