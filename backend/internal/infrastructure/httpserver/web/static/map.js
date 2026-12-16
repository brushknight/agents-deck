// The agent map (Deck > Map): every agent as its deck tile on one layer that
// a single CSS transform pans and zooms, and one canvas underneath for the
// lines. Positions come from GET /v1/map and go back, once a drag ends, to
// PUT /v1/map/positions. Dragging never changes a link: there is one line per
// link between two agents, from the tile higher on the map, laid out by map-router.js.
// Nothing is drawn while nothing changes.

import { T, GRID, R0, TAG_H, mkPipe, Grid, gapOf, route, mark, pipeRouter } from './map-router.js';

/**
 * A spot on the map, in map units.
 * @typedef {Object} MapPoint
 * @property {number} x
 * @property {number} y
 */
/**
 * Where the map is looking: screen = map * s + (tx, ty), in CSS pixels.
 * @typedef {Object} MapCamera
 * @property {number} s
 * @property {number} tx
 * @property {number} ty
 */
/**
 * One agent on the map (GET /v1/map "nodes"): its tile's top-left corner.
 * @typedef {Object} MapNode
 * @property {string} id
 * @property {number} x
 * @property {number} y
 */
/**
 * Traffic between two agents (GET /v1/map "traffic"), kept for 24 hours after its last message.
 * @typedef {Object} MapTraffic
 * @property {string} from
 * @property {string} to
 * @property {number} count1h
 * @property {string} last
 */
/**
 * GET /v1/map's body.
 * @typedef {Object} MapData
 * @property {number} zoom  where the map opens
 * @property {MapPoint} center
 * @property {MapNode[]} nodes
 * @property {string[][]} lines  one per link, a pair of ids (the page orients it by position)
 * @property {MapTraffic[]} traffic
 */
/**
 * An agent from /v1/state, as the service sends it (docs/protocol.md).
 * @typedef {Object<string, any>} DeckAgent
 */
/**
 * What the map needs from the page around it.
 * @typedef {Object} MapDeps
 * @property {(a: DeckAgent, look: string) => HTMLElement} tile  the agent's deck tile, drawn in a look (lookOf)
 * @property {() => DeckAgent[]} agents  the deck's agents now
 * @property {(method: string, path: string, body?: any) => Promise<any>} api
 * @property {(id: string) => void} open  opens an agent's sidebar
 * @property {(on: boolean) => void} wall  the wall came on or went off
 * @property {(msg: string, bad?: boolean) => void} toast
 * @property {() => boolean} hasProjects
 * @property {() => void} reload  asks for GET /v1/map again (an agent the map doesn't have yet)
 */

const PIPE = 'rgba(255, 255, 255, 0.12)'; // the website's pipe: the site's neutral grey
const QMARK = '#9A968C'; // the "?" node: the site's muted ink
const PIPE_LIGHT = 'rgba(10, 10, 10, 0.22)'; // the light wall's pipe
const QMARK_LIGHT = '#55524B';
const LINE_PX = 1.5; // a pipe's width on screen
const MIN_ZOOM = 0.125; // the server's floor (agentmap.MaxZoom 8)
const ZOOMS = [0.125, 0.15, 0.25, 0.35, 0.5, 0.67, 0.8, 1, 1.25, 1.5, 2];
// Wheel zoom, as in Figma: scale *= exp(-deltaY * WHEEL_K), at most WHEEL_STEP per event. A
// trackpad pinch (ctrl + small pixel deltas) zooms in proportion; a mouse notch (100 px or 3
// lines) is capped at a 10% step.
const WHEEL_K = 0.01;
const WHEEL_STEP = Math.log(1.1);
const SETTLE_MS = 150; // a wheel gesture ends this long after its last event

// ---- half chroma: idle, and (later) outside a filter ----------------------------------------
// Grigorii's rule: such an agent keeps its colours at half vibrancy, chroma ×0.5 in OKLCH, never
// opacity, blur or grey. dim is the one function every such colour goes through.

const lin = (c) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4);
const gam = (c) => { c = Math.min(1, Math.max(0, c)); return c <= 0.0031308 ? 12.92 * c : 1.055 * c ** (1 / 2.4) - 0.055; };

/** @param {number[]} rgb 0..255 @returns {number[]} the same colour at half chroma */
function halfRGB([r8, g8, b8]) {
  const [r, g, b] = [r8, g8, b8].map((v) => lin(v / 255));
  const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b);
  const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b);
  const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
  const L = 0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s;
  const A = (1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s) / 2;
  const B = (0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s) / 2;
  const l3 = (L + 0.3963377774 * A + 0.2158037573 * B) ** 3;
  const m3 = (L - 0.1055613458 * A - 0.0638541728 * B) ** 3;
  const s3 = (L - 0.0894841775 * A - 1.291485548 * B) ** 3;
  return [4.0767416621 * l3 - 3.3077115913 * m3 + 0.2309699292 * s3,
    -1.2684380046 * l3 + 2.6097574011 * m3 - 0.3413193965 * s3,
    -0.0041960863 * l3 - 0.7034186147 * m3 + 1.707614701 * s3].map((v) => Math.round(gam(v) * 255));
}

const HEX = /(?<!url\(\s*)#([0-9a-f]{3}|[0-9a-f]{6})\b/gi; // a colour, never a url(#id)
const RGB = /rgba?\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)\s*(,\s*[\d.]+\s*)?\)/gi;

/** dim: every colour in s (hex or rgb[a]) at half chroma; anything else as it is. @param {string} s */
export function dim(s) {
  return String(s)
    .replace(HEX, (_, x) => {
      const h = x.length === 3 ? [...x].map((c) => c + c).join('') : x;
      return '#' + halfRGB([0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16))).map((v) => v.toString(16).padStart(2, '0')).join('').toUpperCase();
    })
    .replace(RGB, (m, r, g, b, a) => `${m.startsWith('rgba') ? 'rgba' : 'rgb'}(${halfRGB([+r, +g, +b]).join(', ')}${a ? a.replace(/\s+/g, ' ') : ''})`);
}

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

// lookOf: how an agent is drawn on the map. "half" (idle: finished and checked), "gone" (exited:
// the deck's own grey look, for now) or "vivid" (working, waiting, error, and finished but not
// checked yet, which stays vivid because it is unread). Filters (later) make agents outside them half.
/** @param {DeckAgent} a @returns {string} */
export function lookOf(a) {
  if (a.status === 'exited') return 'gone';
  if (a.status === 'idle' && !a.unseen) return 'half';
  return 'vivid';
}

// FILTERS: the problems a view can show alone. Agents outside every filter that is on are drawn
// half (lookOf's half chroma), not hidden: the map keeps its shape.
/** @type {Object<string, (a?: DeckAgent) => boolean>} */
const FILTERS = {
  stuck: (a) => !!a?.stuck,
  error: (a) => a?.status === 'error',
};

// pipeColor: a line's colour. Half chroma only when both its agents are idle. The pipe is the
// site's neutral grey; a tint, if one comes, goes here.
/** @param {boolean} bothIdle */
/** @param {boolean} bothIdle @param {boolean} [light] the light wall */
export const pipeColor = (bothIdle, light = false) => {
  const c = light ? PIPE_LIGHT : PIPE;
  return bothIdle ? dim(c) : c;
};

// halfVars: the deck's CSS oranges at half chroma, as variables settings.css uses for a half
// tile (the drawing's own colours go through dimDrawing). Set through the CSSOM: the page's
// Content Security Policy allows no inline styles.
/** @param {HTMLElement} e */
function halfVars(e) {
  const [r, g, b] = halfRGB([255, 77, 0]);
  e.style.setProperty('--half-orange', dim('#FF4D00'));
  e.style.setProperty('--half-orange2', dim('#FF6A2E'));
  e.style.setProperty('--half-stripe', `rgba(${r}, ${g}, ${b}, 0.18)`);
}

// A project's colour: its agents' hat colour (ink lifted so it reads on the dark map).
const HAT_TAG = { teal: '#4FB3A6', blue: '#6F8FD8', yellow: '#E8B94A', green: '#6DBE6A', purple: '#A68BD8', pink: '#E58BB0', sky: '#5EC4D6', ink: '#9A968C' };

// tagOf: the tag above an agent's tile: its project's name. With no project: nothing, or, on a
// deck with no projects set up at all, its folder's name. The colour comes from the name (tagColor).
/** @param {DeckAgent} [a] @param {boolean} [projects] the deck has projects
 * @returns {string[]} the name, then its colour */
function tagOf(a, projects = false) {
  if (!a) return ['', ''];
  if (a.project?.name) return [a.project.name, tagColor(a.project.name)];
  const name = projects ? '' : a.folder || String(a.cwd || '').replace(/[/\\]+$/, '').split(/[/\\]/).pop() || '';
  return name ? [name, tagColor(name)] : ['', ''];
}

/** tagColor: a name's tag colour, from the hats' set, the same for the same name everywhere
 * (so one project's tags match). @param {string} name */
function tagColor(name) {
  const cols = Object.values(HAT_TAG).filter((c) => c !== HAT_TAG.ink);
  let h = 0;
  for (const ch of name.toLowerCase()) h = (h * 31 + ch.codePointAt(0)) >>> 0;
  return cols[h % cols.length];
}

const CLOCK = '<svg viewBox="0 0 16 16" width="100%" height="100%" fill="none" stroke="#0A0A0A" stroke-width="2" aria-hidden="true"><circle cx="8" cy="8" r="5.5"/><path d="M8 5v3.4l2.2 1.4"/></svg>';

/** @param {string} tag @param {Object<string, any>} attrs @param {...(Node|string)} kids */
function el(tag, attrs = {}, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v === undefined || v === null || v === false) continue;
    if (k === 'class') e.className = v; else if (k === 'text') e.textContent = v; else if (k === 'html') e.innerHTML = v;
    else if (k === 'vars') for (const [n, c] of Object.entries(v)) e.style.setProperty(n, c); // CSSOM: no inline styles under the CSP
    else if (k.startsWith('on')) e.addEventListener(k.slice(2), v); else e.setAttribute(k, v === true ? '' : String(v));
  }
  e.append(...kids);
  return e;
}

// ---- pipes ----------------------------------------------------------------------------------

/**
 * A pipe: corner points, and the corner radius at each inner point.
 * @typedef {Object} MapPipe
 * @property {MapPoint[]} pts
 * @property {number[]} radii
 * @property {string} a  one agent's id
 * @property {string} b  the other's
 * @property {boolean} [unknown]  from a "?" node: a sender the deck couldn't name
 * @property {boolean} [traffic]  a route two agents' messages took (trafficPipes), not a link's line
 * @property {PipePath} [path]  how it is drawn (pipePath), built once
 */

// QNODE: the "?" node, in map units: how far from its agent, and its radius.
const QNODE = { off: 70, r: 13 };

/** qnodeSpot: where an agent's "?" node goes, and the edge its line meets: to the right, else
 * the left, else below, whichever no tile covers; in a full grid, just under the tile, in the gap
 * above the next row's tags. @param {MapNode} n @param {Map<string, MapNode>} at
 * @returns {MapPoint[]} the node's centre, then the tile's edge */
function qnodeSpot(n, at) {
  const sides = [
    [{ x: n.x + T + QNODE.off, y: n.y + T / 2 }, { x: n.x + T, y: n.y + T / 2 }],
    [{ x: n.x - QNODE.off, y: n.y + T / 2 }, { x: n.x, y: n.y + T / 2 }],
    [{ x: n.x + T / 2, y: n.y + T + QNODE.off }, { x: n.x + T / 2, y: n.y + T }],
    [{ x: n.x + T / 2, y: n.y + T + QNODE.r + 8 }, { x: n.x + T / 2, y: n.y + T }],
  ];
  const r = QNODE.r + 6;
  const free = ([c]) => ![...at.values()].some((o) => c.x + r > o.x && c.x - r < o.x + T && c.y + r > o.y - 30 && c.y - r < o.y + T);
  return sides.find(free) || sides[3];
}


/**
 * The last pipes hierarchyPipes laid out, and what for: comets draw a frame at a time, and the
 * pipes change only when the lines or the tiles do.
 * @typedef {Object} PipeMemo
 * @property {string} key
 * @property {Router|null} router
 * @property {MapPipe[]} pipes
 */
/** @type {PipeMemo} */
const hierMemo = { key: '', router: null, pipes: [] };

/** hierarchyPipes: a pipe for every link. @param {MapData} m @param {Map<string, MapNode>} at
 * @param {Router} router @param {Map<string, string>} groups an agent's project @returns {MapPipe[]} */
function hierarchyPipes(m, at, router, groups) {
  const key = JSON.stringify(m.lines) + [...at.values()].map((n) => `${n.id}:${n.x}:${n.y}:${groups.get(n.id) || ''}`).join(',');
  if (hierMemo.key === key && hierMemo.router === router) return hierMemo.pipes;
  hierMemo.key = key;
  hierMemo.router = router;
  hierMemo.pipes = router.layPipes(m.lines, at, groups);
  return hierMemo.pipes;
}

/**
 * The last traffic routes, and what for.
 * @typedef {Object} RouteMemo
 * @property {string} key
 * @property {MapPipe[]|null} hier
 * @property {MapPipe[]} pipes
 */
/** @type {RouteMemo} */
const trafficMemo = { key: '', hier: null, pipes: [] };

// trafficPipes: the way the messages between two agents travel. A comet flies from the sender's
// tile to the receiver's (AgentMap.comet). Two linked agents' comets fly along their link's line,
// so nothing here. Two agents that aren't linked get a route of their own, from the sender, laid
// on the same grid as the links' lines and round them; it is drawn only while a comet runs on it,
// or while one of its agents is hovered or selected, dashed and thinner (strokeRoute). A sender
// the deck couldn't name gets a "?" beside the receiver.
/** @param {MapData} m @param {Map<string, MapNode>} at @param {MapPipe[]} hier
 * @param {Map<string, string>} [groups] an agent's project @returns {MapPipe[]} */
export function trafficPipes(m, at, hier, groups) {
  const key = JSON.stringify((m.traffic || []).map((t) => [t.from, t.to])) + [...at.values()].map((n) => `${n.id}:${n.x}:${n.y}`).join(',');
  if (trafficMemo.key === key && trafficMemo.hier === hier) return trafficMemo.pipes;
  const has = new Set(hier.flatMap((p) => [`${p.a}>${p.b}`, `${p.b}>${p.a}`]));
  const out = [], own = [];
  for (const t of m.traffic || []) {
    if (t.from === UNKNOWN && at.has(t.to)) {
      const id = unknownID(t.to);
      if (has.has(id)) continue;
      has.add(id);
      out.push({ pts: qnodeSpot(at.get(t.to), at), radii: [], a: id, b: t.to, unknown: true, traffic: true });
      continue;
    }
    if (has.has(`${t.from}>${t.to}`) || !at.has(t.from) || !at.has(t.to) || t.from === t.to) continue;
    has.add(`${t.from}>${t.to}`); has.add(`${t.to}>${t.from}`);
    own.push([t.from, t.to]);
  }
  if (own.length) {
    // The links' lines go on the grid first, as they were laid, so routes keep off them and
    // their lanes.
    const grid = new Grid(at, groups);
    for (const p of hier) mark(grid, p);
    for (const [from, to] of [...own].sort((x, y) => gapOf(at)(x) - gapOf(at)(y))) out.push({ ...mkPipe(from, to, route(grid, from, to)), traffic: true });
  }
  Object.assign(trafficMemo, { key, hier, pipes: out });
  return out;
}

/**
 * One piece of a pipe as drawn: a straight run, or a round corner (an arc).
 * @typedef {Object} PipeSeg
 * @property {MapPoint} a  where it starts
 * @property {MapPoint} b  where it ends
 * @property {number} len  its length along the pipe
 * @property {MapPoint} [c]  a corner's centre
 * @property {number} [r]  a corner's radius
 * @property {number} [a0]  the angle the corner starts at
 * @property {number} [turn]  the angle it turns through, signed as canvas angles go (positive: clockwise on screen)
 */
/**
 * A pipe as drawn, from its a to its b: the one geometry its line and its comets both use.
 * @typedef {Object} PipePath
 * @property {PipeSeg[]} segs
 * @property {number} len  the drawn length, corners included
 */

/** pipePath: a pipe's drawn path, the website's rounded pipe: straight runs and a
 * round corner at each inner point, its radius cut to the runs beside it (a whole first or last
 * run, half of any other). Built once per pipe. @param {MapPipe} p @returns {PipePath} */
function pipePath(p) {
  if (p.path) return p.path;
  const pts = p.pts.filter((q, i) => i === 0 || Math.hypot(q.x - p.pts[i - 1].x, q.y - p.pts[i - 1].y) > 0.5);
  /** @type {PipeSeg[]} */
  const segs = [];
  let prev = pts[0];
  const run = (b) => {
    const len = Math.hypot(b.x - prev.x, b.y - prev.y);
    if (len > 1e-6) segs.push({ a: prev, b, len });
    prev = b;
  };
  for (let i = 1; i < pts.length - 1; i++) {
    const a = pts[i - 1], q = pts[i], b = pts[i + 1];
    const l1 = Math.hypot(q.x - a.x, q.y - a.y), l2 = Math.hypot(b.x - q.x, b.y - q.y);
    const ux = (q.x - a.x) / l1, uy = (q.y - a.y) / l1, vx = (b.x - q.x) / l2, vy = (b.y - q.y) / l2;
    const cross = ux * vy - uy * vx;
    const th = Math.atan2(Math.abs(cross), ux * vx + uy * vy); // how far it turns
    if (th < 1e-3) continue;
    const tan = Math.tan(th / 2);
    // The corner's reach along each run (the radius, on a square corner), cut to the runs.
    const d = Math.max(0, Math.min((p.radii[i - 1] ?? R0) * tan, l1 / (i > 1 ? 2 : 1), l2 / (i < pts.length - 2 ? 2 : 1)));
    const r = d / tan;
    const s1 = { x: q.x - ux * d, y: q.y - uy * d }, s2 = { x: q.x + vx * d, y: q.y + vy * d };
    run(s1);
    if (r < 1e-6) { run(q); continue; }
    const sg = cross > 0 ? 1 : -1; // 1: a turn clockwise on screen
    const c = { x: s1.x - sg * uy * r, y: s1.y + sg * ux * r };
    segs.push({ a: s1, b: s2, len: r * th, c, r, a0: Math.atan2(s1.y - c.y, s1.x - c.x), turn: sg * th });
    prev = s2;
  }
  run(pts[pts.length - 1]);
  p.path = { segs, len: segs.reduce((s, g) => s + g.len, 0) };
  return p.path;
}

/** traceAlong adds to a path (the canvas's, or a Path2D) the part of a pipe's path between two
 * distances from its start. @param {CanvasRenderingContext2D|Path2D} c @param {PipePath} path
 * @param {number} from @param {number} to */
function traceAlong(c, path, from, to) {
  from = Math.max(0, from);
  to = Math.min(path.len, to);
  if (to <= from) return;
  let walked = 0, started = false;
  for (const g of path.segs) {
    const s0 = Math.max(from, walked) - walked, s1 = Math.min(to, walked + g.len) - walked;
    if (s1 > s0) {
      if (g.c) {
        const ang = (s) => g.a0 + (g.turn * s) / g.len;
        const t0 = ang(s0);
        if (!started) { c.moveTo(g.c.x + g.r * Math.cos(t0), g.c.y + g.r * Math.sin(t0)); started = true; }
        c.arc(g.c.x, g.c.y, g.r, t0, ang(s1), g.turn < 0);
      } else {
        const at = (s) => ({ x: g.a.x + ((g.b.x - g.a.x) * s) / g.len, y: g.a.y + ((g.b.y - g.a.y) * s) / g.len });
        const p0 = at(s0), p1 = at(s1);
        if (!started) { c.moveTo(p0.x, p0.y); started = true; }
        c.lineTo(p1.x, p1.y);
      }
    }
    walked += g.len;
    if (walked >= to) break;
  }
}

/** tracePipe adds a whole pipe to a path. @param {CanvasRenderingContext2D|Path2D} c @param {MapPipe} p */
function tracePipe(c, p) {
  const path = pipePath(p);
  traceAlong(c, path, 0, path.len);
}

/** strokePipe strokes a whole pipe. @param {CanvasRenderingContext2D} c @param {MapPipe} p */
function strokePipe(c, p) {
  c.beginPath();
  tracePipe(c, p);
  c.stroke();
}

// A traffic route as drawn: dashed and thinner than a pipe, in the comets' pale ink, so it never
// reads as a link's line. Widths and dashes in screen pixels.
const ROUTE = { width: 1, dash: [3, 4], color: 'rgba(232, 228, 220, 0.5)', light: 'rgba(28, 26, 23, 0.55)' };

/** strokeRoute strokes a traffic route: dashed, thin. @param {CanvasRenderingContext2D} c
 * @param {MapPipe} p @param {number} s the zoom @param {boolean} light @param {boolean} dimmed both agents idle */
function strokeRoute(c, p, s, light, dimmed) {
  c.save();
  c.lineWidth = ROUTE.width / s;
  c.setLineDash(ROUTE.dash.map((d) => d / s));
  c.strokeStyle = dimmed ? dim(light ? ROUTE.light : ROUTE.color) : light ? ROUTE.light : ROUTE.color;
  strokePipe(c, p);
  c.restore();
}

// ---- comets ---------------------------------------------------------------------------------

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
/**
 * A comet in flight.
 * @typedef {Object} MapComet
 * @property {MapPipe} pipe
 * @property {boolean} rev  runs from the pipe's b to its a
 * @property {number} t0  when it leaves the sender (performance.now)
 * @property {number} ms  its run, from cometMs
 */

// MOTION: the map's canvas motion, in one place.
// A comet is one event: it runs its line once, linear, and is gone. Its head starts at the
// sender and runs (line + tail) at MOTION.comet.speed, so the tail leaves the line at the far
// end. A train of n spaces its comets by 1/n of one comet's run, as the board does.
/** @type {MapMotion} */
const MOTION = {
  comet: {
    speed: 200, tail: 72, head: 16, width: 3, headWidth: 3.25, wallFps: 30,
    out: { tail: '#f97316', tailAlpha: 0.32, head: '#ffe0bd', headAlpha: 0.68,
      glow: [{ blur: 4.5, color: '#fb923c' }, { blur: 11, color: 'rgba(249, 115, 22, 0.75)' }] },
    back: { tail: '#E8E4DC', tailAlpha: 0.32, head: '#ffffff', headAlpha: 0.68, glow: [{ blur: 4.5, color: 'rgba(232, 228, 220, 0.9)' }] },
    backLight: { tail: '#1C1A17', tailAlpha: 0.32, head: '#1C1A17', headAlpha: 0.68, glow: [] },
  },
};

// FILTERS_2D: the canvas takes CSS filters (drop-shadow chains, as the board draws the glow).
const FILTERS_2D = typeof CanvasRenderingContext2D !== 'undefined' && 'filter' in CanvasRenderingContext2D.prototype;

/** cometMs: how long one comet takes on a line of len map units. @param {number} len */
const cometMs = (len) => ((len + MOTION.comet.tail) / MOTION.comet.speed) * 1000;

/** dimLook: a comet look at half chroma, for a line between two idle agents. @param {CometLook} k @returns {CometLook} */
const dimLook = (k) => ({ ...k, tail: dim(k.tail), head: dim(k.head), glow: k.glow.map((g) => ({ blur: g.blur, color: dim(g.color) })) });

// UNKNOWN: the sender of a message the deck couldn't tie to an agent (an MCP call without one).
// Such messages come from a small "?" node beside the agent that got them.
const UNKNOWN = 'unknown';
/** @param {string} to */
const unknownID = (to) => `?>${to}`;

/** busyness: the pair's messages in the last hour, both ways. @param {MapTraffic[]} traffic @param {string} a @param {string} b */
function busyness(traffic, a, b) {
  let n = 0;
  for (const t of traffic || []) if ((t.from === a && t.to === b) || (t.from === b && t.to === a)) n += t.count1h || 0;
  return n;
}

/** trainOf: comets per message, 1, 2 or 3, from the pair's last hour (1, 2 to 5, 6 or more). @param {number} n */
const trainOf = (n) => (n >= 6 ? 3 : n >= 2 ? 2 : 1);

/** strokeAlong strokes the part of a pipe between two distances from its sender, along the same
 * path the pipe is drawn with (its corners included): from a, or from b when rev.
 * @param {CanvasRenderingContext2D} c @param {PipePath} path @param {boolean} rev @param {number} from @param {number} to */
function strokeAlong(c, path, rev, from, to) {
  c.beginPath();
  if (rev) traceAlong(c, path, path.len - to, path.len - from); else traceAlong(c, path, from, to);
  c.stroke();
}

// ---- the legend: what the tiles, lines and marks mean (the design) -----------------

/**
 * One agent state in the legend: a made-up agent in that state, drawn as the map draws it.
 * @typedef {Object} LegendTile
 * @property {string} label  the state, as the board words it
 * @property {DeckAgent} agent
 */
/**
 * One sample line in the legend.
 * @typedef {Object} LegendLink
 * @property {string} label
 * @property {string|number} kind  "pipe", "sent", "back", "unknown", or a train of 1, 2 or 3 comets
 */
/**
 * One problem mark in the legend.
 * @typedef {Object} LegendMark
 * @property {string} label
 * @property {string} html  the mark (the board's fglyph)
 */

const LEGEND_K = 3; // the board draws its sample lines 3x and shows them at a third
const LEGEND_TILE = 64; // a sample tile's width (the design)
// The board's help button glyph, 20 px on the button.
const LEGEND_ICON = (s) => `<svg width="${s}" height="${s}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="8.5"/><path d="M9.6 9.6a2.5 2.5 0 1 1 3.4 2.3c-.6.3-1 .8-1 1.5v.6M12 16.6v.4"/></svg>`;

/** legendAgent: the board's sample agent (a made-up name, a propeller hat) in one state.
 * @param {string} id @param {Object<string, any>} state @returns {DeckAgent} */
const legendAgent = (id, state) => ({ id: `legend:${id}`, title: 'Harbor Engineer', tool: 'claude', hat: { shape: 'propeller', color: 'ink' },
  statusSince: new Date(Date.now() - 10 * 60000).toISOString(), ...state });

/** @returns {LegendTile[]} the board's six states, in its order */
const legendTiles = () => [
  { label: 'working', agent: legendAgent('working', { status: 'running', activity: { tool: 'Bash' } }) },
  { label: 'waiting', agent: legendAgent('waiting', { status: 'waiting', waiting: { kind: 'permission' } }) },
  { label: 'idle', agent: legendAgent('idle', { status: 'idle' }) },
  { label: 'hungry', agent: legendAgent('hungry', { status: 'idle', unseen: true }) },
  { label: 'error', agent: legendAgent('error', { status: 'error' }) },
  { label: 'exited', agent: legendAgent('exited', { status: 'exited' }) },
];

/** @type {LegendLink[]} */
const LEGEND_LINKS = [
  { label: 'linked with', kind: 'pipe' }, { label: 'sent', kind: 'sent' }, { label: 'back', kind: 'back' },
  { label: 'unknown sender', kind: 'unknown' }, { label: '1 an hour', kind: 1 }, { label: '2–5 an hour', kind: 2 }, { label: '6+ an hour', kind: 3 },
];

/** @type {LegendMark[]} */
const LEGEND_MARKS = [
  { label: 'stuck', html: `<span class="mlg-fg">${CLOCK}</span>` },
  { label: 'error', html: '<span class="mlg-fg ring"></span>' },
];

/** legendLink: one sample line, 64 x 20: a link's line, or a traffic route with comets held still
 * in the map's colours (MOTION). @param {string|number} kind @returns {string} SVG markup */
function legendLink(kind) {
  const K = LEGEND_K, M = MOTION.comet, w = 64 * K, h = 20 * K, y = h / 2;
  const x0 = kind === 'unknown' ? 18 * K : 2 * K, len = w - 2 * K - x0;
  const d = `M${x0} ${y}H${w - 2 * K}`;
  const gap = Math.ceil(len) + M.tail + 40;
  // A comet with its head's front at distance at along the line.
  const comet = (at) => `<path d="${d}" fill="none" stroke-linecap="round" stroke="${M.out.tail}" stroke-width="${M.width * K}" opacity="${M.out.tailAlpha}" stroke-dasharray="${M.tail} ${gap}" stroke-dashoffset="${-(at - M.tail)}"/>`
    + `<path class="mlg-out" d="${d}" fill="none" stroke-linecap="round" stroke="${M.out.head}" stroke-width="${M.headWidth * K}" opacity="${M.out.headAlpha}" stroke-dasharray="${M.head} ${gap}" stroke-dashoffset="${-(at - M.head)}"/>`;
  let marks = '';
  if (kind === 'sent' || kind === 'unknown') marks = comet(len * 0.85);
  else if (kind === 'back') { // a result runs back toward the line's start: held near the left end, head first
    const from = (len * 0.15).toFixed(1);
    marks = `<path d="${d}" fill="none" stroke-linecap="round" stroke="${M.back.tail}" stroke-width="${M.width * K}" opacity="${M.back.tailAlpha}" stroke-dasharray="0 ${from} ${M.tail} 999"/>`
      + `<path class="mlg-back" d="${d}" fill="none" stroke-linecap="round" stroke="${M.back.head}" stroke-width="${M.headWidth * K}" opacity="${M.back.headAlpha}" stroke-dasharray="0 ${from} ${M.head} 999"/>`;
  } else if (typeof kind === 'number') for (let q = 0; q < kind; q++) marks += comet((len * (q + 0.9)) / kind);
  const qn = kind !== 'unknown' ? '' : `<circle cx="${8 * K}" cy="${y}" r="${7 * K}" fill="#141412" stroke="#7A776F" stroke-width="${1.5 * K}" stroke-dasharray="${3 * K} ${2 * K}"/>`
    + `<text x="${8 * K}" y="${y + 3.5 * K}" font-family="Roboto Mono" font-weight="700" font-size="${9 * K}" fill="${QMARK}" text-anchor="middle">?</text>`;
  // A link's line is a solid pipe; every traffic sample sits on a route as the map draws it (ROUTE).
  const base = kind === 'pipe' ? `<path d="${d}" fill="none" stroke="${PIPE}" stroke-width="${LINE_PX * K}"/>`
    : `<path d="${d}" fill="none" stroke="${ROUTE.color}" stroke-width="${ROUTE.width * K}" stroke-dasharray="${ROUTE.dash.map((v) => v * K).join(' ')}"/>`;
  return `<svg width="64" height="20" viewBox="0 0 ${w} ${h}" overflow="visible" aria-hidden="true">${base}${marks}${qn}</svg>`;
}

// MapLegend: the board's legend popover, opened from the help button at the bottom right. On the
// wall (which hides that button) it opens from a button at the end of the top right tools, and
// starts closed each time the wall comes on.
class MapLegend {
  /** @param {HTMLElement} cv the map's canvas element @param {MapDeps['tile']} tile */
  constructor(cv, tile) {
    this.tile = tile;
    this.pop = el('div', { class: 'maplegend', role: 'note', 'aria-label': 'Legend', hidden: true });
    // The comet heads' glow, from MOTION: the board blurs the sent head by its own px, the
    // result's by 3x (it is drawn in the sample's 3x units).
    const glow = (k, f) => k.glow.map((g) => `drop-shadow(0 0 ${g.blur * f}px ${g.color})`).join(' ') || 'none';
    this.pop.style.setProperty('--mlg-out-glow', glow(MOTION.comet.out, 1));
    this.pop.style.setProperty('--mlg-back-glow', glow(MOTION.comet.back, LEGEND_K));
    this.pop.style.setProperty('--mlg-scale', String(LEGEND_TILE / T));
    const label = 'Legend: what the tiles, lines and marks mean';
    this.btn = el('button', { type: 'button', class: 'mapbar maphbtn', 'aria-label': label, title: label, 'aria-expanded': 'false', html: LEGEND_ICON(20), onclick: () => this.toggle() });
    this.wallBtn = el('button', { type: 'button', class: 'maptb maplgd', 'aria-label': label, title: label, 'aria-expanded': 'false', html: LEGEND_ICON(18), onclick: () => this.toggle() });
    cv.append(this.btn, this.pop);
    cv.querySelector('.maptools')?.append(this.wallBtn);
    let wall = cv.classList.contains('wall');
    new MutationObserver(() => { if (cv.classList.contains('wall') !== wall) { wall = !wall; this.toggle(false); } }).observe(cv, { attributes: true, attributeFilter: ['class'] });
  }

  /** @param {boolean} [open] */
  toggle(open = this.pop.hidden) {
    if (open) this.fill();
    this.pop.hidden = !open;
    for (const b of [this.btn, this.wallBtn]) { b.classList.toggle('on', open); b.setAttribute('aria-expanded', String(open)); }
  }

  // fill draws the legend; the tiles again on each opening, through the map's own tile drawing.
  fill() {
    const tiles = legendTiles().map(({ label, agent }) => {
      const look = lookOf(agent);
      return el('div', { class: 'mlg-it' }, el('div', { class: 'mlg-tile', inert: true }, el('div', { class: `mnode ${look}` }, this.tile(agent, look))), label);
    });
    const row = (swatch, label) => [el('span', { class: 'mlg-sw', html: swatch }), el('span', { text: label })];
    this.pop.replaceChildren(
      el('span', { class: 'mlg-k', text: 'Agents' }), el('div', { class: 'mlg-gr' }, ...tiles), el('hr'),
      el('span', { class: 'mlg-k', text: 'Links' }), el('div', { class: 'mlg-ln' }, ...LEGEND_LINKS.flatMap((l) => row(legendLink(l.kind), l.label))), el('hr'),
      el('span', { class: 'mlg-k', text: 'Problems' }), el('div', { class: 'mlg-ln' }, ...LEGEND_MARKS.flatMap((m) => row(m.html, m.label))));
  }
}

// ---- the hover tooltip ------------------------------------------------------------------------

// MapTip: who the hovered agent is and what it is on now, for every agent on the map. From the
// design. A small
// window above the tile (below it when the map's top edge is too near): its state glyph, its full
// name and its state; then one line, cut to fit. It has nothing to press (a click opens the
// sidebar, which holds the actions), so it never takes the pointer, and it hides while a drag, a
// pan, a marquee, a wheel gesture or a menu is on.

/**
 * What the tooltip says for an agent now.
 * @typedef {Object} TipLook
 * @property {'working' | 'waiting' | 'check' | 'idle' | 'error'} state  the design's state: its glyph and colour
 * @property {string} word  the state as written in the corner
 * @property {keyof typeof TIP_ICON} icon  the line's icon
 * @property {string} line  the line ("" leaves it out)
 * @property {string} cls  the line's look: "tp-cmd" a command, "tp-ask" a question, "tp-bad" an error
 */

// The state glyphs (the design's GLY), each drawn in its state's colour (settings.css).
const TIP_GLYPH = {
  working: '<path d="M7 5l11 7-11 7z" fill="currentColor"></path>',
  idle: '<path d="M15.5 4.5a7.5 7.5 0 1 0 4 12.6 6 6 0 0 1-4-12.6z" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linejoin="round"></path>',
  waiting: '<circle cx="12" cy="12" r="9" fill="none" stroke="currentColor" stroke-width="2.4"></circle><path d="M9.4 9.4a2.7 2.7 0 1 1 3.8 2.5c-.8.4-1.2 1-1.2 1.9v.6" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round"></path><circle cx="12" cy="17.4" r="1.4" fill="currentColor"></circle>',
  check: '<circle cx="12" cy="12" r="6" fill="currentColor"></circle>',
  error: '<rect x="4.5" y="4.5" width="15" height="15" rx="2" fill="none" stroke="currentColor" stroke-width="2.6"></rect>',
};
// The line's icons (the design's IC).
const TIP_ICON = {
  term: '<rect x="3.5" y="4.5" width="17" height="15" rx="1"></rect><path d="M7.5 9.5l3 2.5-3 2.5M12.5 15h4"></path>',
  ask: '<circle cx="12" cy="12" r="8.5"></circle><path d="M9.6 9.6a2.5 2.5 0 1 1 3.4 2.3c-.6.3-1 .8-1 1.5v.6M12 16.6v.4"></path>',
  answer: '<path d="M4 5.5h16v10H9l-5 4z"></path>',
  prompt: '<path d="M4 12l16-7-5 15-3-6z"></path><path d="M12 14l8-9"></path>',
};
const TIP = {
  above: 32, // from the tooltip's bottom to the tile's top, past the project tag, at zoom 1
  below: 14, // from the tile's bottom to the tooltip's top when it flips, at zoom 1
  margin: 8, // kept clear of the map's edges
};

/** tipLook: the design's state and line for an agent, from GET /v1/state. @param {DeckAgent} a @returns {TipLook} */
function tipLook(a) {
  const first = (s) => String(s || '').split('\n')[0].trim();
  if (a.status === 'running') {
    const act = a.activity || {};
    return { state: 'working', word: 'working', icon: 'term', line: first(act.detail) || String(act.tool || 'thinking').toLowerCase(), cls: 'tp-cmd' };
  }
  if (a.status === 'waiting') {
    const w = a.waiting || {};
    // A permission: its question, then what it asks about ("Run this command? make deploy").
    const q = w.kind === 'permission' ? [first(w.title), first(w.detail)].filter(Boolean).join(' ')
      : w.kind === 'question' ? first(w.detail) || first(w.title) : first(w.title) || first(w.detail);
    return { state: 'waiting', word: 'waiting', icon: 'ask', line: q.charAt(0).toUpperCase() + q.slice(1), cls: 'tp-ask' };
  }
  if (a.status === 'error') return { state: 'error', word: 'error', icon: 'term', line: first(a.error?.message), cls: 'tp-bad' };
  if (a.status === 'idle' && a.unseen) return { state: 'check', word: 'check', icon: 'answer', line: first(a.lastAnswer), cls: '' };
  return { state: 'idle', word: a.status === 'starting' ? 'starting' : 'idle', icon: 'prompt', line: first(a.lastPrompt), cls: '' };
}

/** @param {string} paths @param {number} s @param {string} [attrs] */
const tipSvg = (paths, s, attrs = '') => `<svg width="${s}" height="${s}" viewBox="0 0 24 24" aria-hidden="true"${attrs}>${paths}</svg>`;

class MapTip {
  /** @param {AgentMap} map */
  constructor(map) {
    this.map = map;
    this.id = '';
    this.sig = '';
    this.box = el('div', { class: 'maptip', role: 'tooltip', hidden: true });
    map.cv.append(this.box);
    const cv = map.cv;
    cv.addEventListener('pointermove', (e) => {
      if (e.pointerType === 'touch') return;
      const n = this.busy() ? null : e.target.closest?.('.mnode');
      this.show(n && cv.contains(n) && !n.closest('.maplegend') ? n.dataset.id : '');
    });
    cv.addEventListener('pointerleave', () => this.show(''));
    for (const ev of ['pointerdown', 'wheel', 'contextmenu']) cv.addEventListener(ev, () => this.show(''), { passive: true });
  }

  /** busy: a drag, pan, marquee, wheel gesture or menu is on. */
  busy() {
    const m = this.map;
    return !!m.drag || m.moving || !m.menu.hidden || !m.picker.hidden;
  }

  /** show turns the tooltip to an agent ("" hides it). @param {string} id */
  show(id) {
    if (id === this.id) return;
    this.map.nodes.get(this.id)?.classList.remove('tiphov');
    this.id = id;
    this.refresh();
  }

  // refresh draws the tooltip again for the agent's state now (the map calls it after each render).
  refresh() {
    const a = this.id ? this.map.deps.agents().find((x) => x.id === this.id) : null;
    const tile = this.map.nodes.get(this.id);
    // Exited agents get none: the design draws no exited state.
    if (!a || !tile || a.status === 'exited' || this.busy()) {
      tile?.classList.remove('tiphov');
      this.box.hidden = true;
      this.sig = '';
      return;
    }
    tile.classList.add('tiphov');
    const name = a.title || a.folder || 'agent';
    const t = tipLook(a);
    const sig = JSON.stringify([this.id, name, t]);
    if (sig === this.sig && !this.box.hidden) { this.place(); return; }
    this.sig = sig;
    this.box.className = `maptip st-${t.state}`;
    const parts = [el('div', { class: 'tp-hd' },
      el('span', { class: 'tp-gl', html: tipSvg(TIP_GLYPH[t.state], 18) }),
      el('span', { class: 'tp-name', text: name }),
      el('span', { class: 'tp-st', text: t.word }))];
    if (t.line) {
      parts.push(el('div', { class: `tp-now ${t.cls}`.trim() },
        el('span', { class: 'tp-ic', html: tipSvg(TIP_ICON[t.icon], 16, ' fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"') }),
        el('span', { class: 'tp-tx', text: t.line })));
    }
    this.box.replaceChildren(...parts);
    this.box.hidden = false;
    this.place();
  }

  // place puts the tooltip above its tile, centred on it (the map calls it after each frame). It
  // flips below the tile when the map's top edge is too near, and stays inside the map, its arrow
  // still on the tile's middle.
  place() {
    if (this.box.hidden) return;
    const tile = this.map.nodes.get(this.id);
    if (!tile || this.busy()) { this.show(''); return; }
    const r = tile.getBoundingClientRect(), c = this.map.cv.getBoundingClientRect();
    const w = this.box.offsetWidth, h = this.box.offsetHeight, s = Math.min(1, this.map.s);
    const mid = r.left + r.width / 2 - c.left;
    const left = Math.max(TIP.margin, Math.min(mid - w / 2, c.width - TIP.margin - w));
    let top = r.top - c.top - Math.max(10, TIP.above * s) - h;
    const flip = top < TIP.margin;
    if (flip) top = r.bottom - c.top + Math.max(8, TIP.below * s);
    this.box.classList.toggle('dn', flip);
    this.box.style.setProperty('left', `${Math.round(left)}px`);
    this.box.style.setProperty('top', `${Math.round(top)}px`);
    this.box.style.setProperty('--tp-cx', `${Math.round(Math.max(14, Math.min(w - 14, mid - left)))}px`);
  }
}

// ---- links: editing them on the map (the design) ------------------------------------------

/**
 * One link, as its line is drawn: the upper tile's agent, and the other (a link's MapPipe's a and b).
 * @typedef {Object} LinkRef
 * @property {string} a  the top end (for two level tiles, the end the line starts from)
 * @property {string} b  the other end
 */
/**
 * A spot on a tile's edge where a connector dot sits, in map units from the tile's corner, and
 * the way a line leaves it.
 * @typedef {Object} DotSpot
 * @property {number} x
 * @property {number} y
 * @property {number} nx
 * @property {number} ny
 */
/**
 * A line being drawn from a connector dot or a selected line's handle: the agent it is dropped on
 * gets linked with src.
 * @typedef {Object} LinkWire
 * @property {string} kind  "wire"
 * @property {string} src  the agent the line starts from
 * @property {string} side  the dot it leaves by: t, r, b or l
 * @property {MapPoint} from  where it starts
 * @property {MapPoint} at  the pointer
 * @property {string} over  the valid agent under the pointer ("" for none)
 * @property {string} hot  that agent's dot nearest the pointer, or the one the line would go into
 * @property {string} [lit]  the dot of src the line would leave by, once it has an agent to go to
 * @property {Set<string>} bad  the agents it can't be dropped on
 * @property {LinkRef} [old]  the line being moved, when re-targeting
 * @property {string} [end]  which end of old moves: "a" or "b"
 */
/**
 * A change to the links: a and b linked (on) or no longer linked.
 * @typedef {Object} LinkChange
 * @property {string} a
 * @property {string} b
 * @property {boolean} on
 */
/**
 * A short message for an agent about its links.
 * @typedef {Object} LinkNote
 * @property {string} to  the agent's id
 * @property {string} text
 */
/**
 * The agents a message couldn't reach, and why (the first error).
 * @typedef {Object} LinkMissed
 * @property {string[]} ids
 * @property {string} why
 */
/**
 * The confirm route for two agents, kept while they stay put.
 * @typedef {Object} SnapMemo
 * @property {string} key
 * @property {MapPipe|null} pipe
 */

// LINK: how an edited line looks (the design), widths and dashes in screen pixels; hit is how
// near the pointer must come to a line to hover it, stub how far a drawn line leaves its dot
// before it turns (map units).
const LINK = {
  hover: '#E8E4DC', halo: 'rgba(232, 228, 220, 0.14)', haloW: 9, w: 2.5, sel: '#FF4D00',
  ghost: 'rgba(255, 77, 0, 0.35)', ghostW: 2, ghostDash: [4, 6], dash: [7, 6], hit: 6, stub: 24,
};

/** @type {Object<string, DotSpot>} */
const DOT_AT = {
  t: { x: T / 2, y: 0, nx: 0, ny: -1 },
  r: { x: T, y: T / 2, nx: 1, ny: 0 },
  b: { x: T / 2, y: T, nx: 0, ny: 1 },
  l: { x: 0, y: T / 2, nx: -1, ny: 0 },
};

// TELL: what both agents are told when a link changes, typed in through the deck
// (POST /v1/agents/{id}/prompt, mode queue: when the agent is idle, never in the middle of a turn).
// Every message an agent gets about its links is worded here.
const TELL = {
  // A title is cut at 60 characters, so a long one doesn't flood the prompt.
  name: (title, id) => `${title.length > 60 ? `${title.slice(0, 59)}…` : title} (agent ${id})`,
  linked: (other) => `You are now linked with ${other}. You can message them through the agents deck.`,
  unlinked: (other) => `You are no longer linked with ${other}.`,
};

const lkSvg = (d, s, sw) => `<svg width="${s}" height="${s}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="${sw}" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${d}</svg>`;
const LK_ICON = {
  delete: lkSvg('<path d="M4.5 7h15M9.5 7V4.5h5V7M6.5 7l1 13h9l1-13"/>', 18, 1.9),
  no: lkSvg('<circle cx="12" cy="12" r="8.5"/><path d="M6 18L18 6"/>', 16, 2.4),
};

/** sameLink: the same link, either way round (the router lays a line from the upper tile, whatever
 * order it came in). @param {LinkRef|null} x @param {LinkRef|null} y */
const sameLink = (x, y) => !!x && !!y && (x.a === y.a && x.b === y.b || x.a === y.b && x.b === y.a);

/** linkedLines: the lines as the server has them once x and y are linked (and old, a line being
 * moved, is gone): each pair smaller id first, in order. The router lays lines in the order it
 * gets them, so a preview laid in any other order can differ from the line it becomes.
 * @param {string[][]} lines @param {string} x @param {string} y @param {LinkRef|null} [old] @returns {string[][]} */
export function linkedLines(lines, x, y, old) {
  const out = lines.filter((l) => !sameLink({ a: l[0], b: l[1] }, { a: x, b: y }) && !sameLink({ a: l[0], b: l[1] }, old));
  out.push(x < y ? [x, y] : [y, x]);
  return out.sort((u, v) => (u[0] < v[0] ? -1 : u[0] > v[0] ? 1 : u[1] < v[1] ? -1 : u[1] > v[1] ? 1 : 0));
}

/** sideAt: the edge of tile n a pipe's end q is on: t, r, b or l. @param {MapPoint} q @param {MapNode} n @returns {string} */
export function sideAt(q, n) {
  if (Math.abs(q.y - n.y) < 0.5) return 't';
  if (Math.abs(q.y - n.y - T) < 0.5) return 'b';
  return Math.abs(q.x - n.x) < 0.5 ? 'l' : 'r';
}

/** pipeDist: how far a point is from a pipe as drawn, corners included. @param {MapPipe} p
 * @param {MapPoint} q @returns {number} */
function pipeDist(p, q) {
  let best = Infinity;
  for (const g of pipePath(p).segs) {
    let d;
    if (g.c) {
      let t = (Math.atan2(q.y - g.c.y, q.x - g.c.x) - g.a0) * Math.sign(g.turn);
      t = ((t % (2 * Math.PI)) + 2 * Math.PI) % (2 * Math.PI);
      d = t <= Math.abs(g.turn) ? Math.abs(Math.hypot(q.x - g.c.x, q.y - g.c.y) - g.r)
        : Math.min(Math.hypot(q.x - g.a.x, q.y - g.a.y), Math.hypot(q.x - g.b.x, q.y - g.b.y));
    } else {
      const vx = g.b.x - g.a.x, vy = g.b.y - g.a.y;
      const k = Math.max(0, Math.min(1, ((q.x - g.a.x) * vx + (q.y - g.a.y) * vy) / (vx * vx + vy * vy || 1)));
      d = Math.hypot(q.x - g.a.x - k * vx, q.y - g.a.y - k * vy);
    }
    if (d < best) best = d;
  }
  return best;
}

// SNAP_ANCHOR: the point of a tile that lands on the grid when it is dragged: 'centre' puts tile
// centres on grid points, so ports and pipes run on grid lines; 'corner' puts top-left corners there
// (a tile is 5 grid steps wide, so its centre then sits half a step off). One line to switch; the
// server's arranged positions must follow the same anchor.
/** @type {'centre' | 'corner'} */
const SNAP_ANCHOR = 'centre';
const ANCHOR = SNAP_ANCHOR === 'centre' ? T / 2 : 0; // from a tile's top-left to its anchor, both axes

/** onGrid: where a tile's top-left goes so its anchor sits on the nearest grid point, on one axis.
 * @param {number} v a top-left coordinate @returns {number} */
const onGrid = (v) => Math.round((v + ANCHOR) / GRID) * GRID - ANCHOR;

// A dropped tile keeps at least this much air to every other tile and its tag: a grid step, the
// gap of a cluster's cells (144 apart), so a pipe can still pass between them.
const DROP_AIR = GRID;

/** freeSpot: the move nearest d, on the grid steps round it, that puts none of the tiles moved on
 * or against another tile or its tag (DROP_AIR); d itself when it already does.
 * @param {MapNode[]} moved @param {MapNode[]} others @param {MapPoint} d @returns {MapPoint} */
function freeSpot(moved, others, d) {
  const clear = (dx, dy) => moved.every((m) => others.every((o) => {
    const x = m.x + dx, y = m.y + dy;
    return x + T + DROP_AIR <= o.x || o.x + T + DROP_AIR <= x || y + T + DROP_AIR <= o.y - TAG_H || o.y + T + DROP_AIR <= y - TAG_H;
  }));
  if (clear(d.x, d.y)) return d;
  let best = d, dist = Infinity;
  // Rings of grid steps outwards, until no spot further in can be nearer than the best found.
  for (let r = 1; r <= 40 && r <= dist; r++) {
    for (let i = -r; i <= r; i++) {
      for (let j = -r; j <= r; j++) {
        if (Math.max(Math.abs(i), Math.abs(j)) !== r) continue;
        const e = Math.hypot(i, j);
        if (e < dist && clear(d.x + i * GRID, d.y + j * GRID)) { best = { x: d.x + i * GRID, y: d.y + j * GRID }; dist = e; }
      }
    }
  }
  return best;
}

/** freeRoute: a line being drawn, from its dot to the pointer: out of the dot, then square
 * corners, as a pipe turns. @param {MapPoint} from @param {string} side @param {MapPoint} to @returns {MapPipe} */
function freeRoute(from, side, to) {
  const s = DOT_AT[side] || DOT_AT.b;
  const o = { x: from.x + s.nx * LINK.stub, y: from.y + s.ny * LINK.stub };
  return mkPipe('', '', [from, o, s.nx ? { x: o.x, y: to.y } : { x: to.x, y: o.y }, to]);
}

/** strokeLink strokes a pipe in one of the design's line looks. @param {CanvasRenderingContext2D} c
 * @param {MapPipe} p @param {number} s the zoom @param {string} color @param {number} w width in
 * screen pixels @param {number[]} [dash] @param {CanvasLineCap} [cap] */
function strokeLink(c, p, s, color, w, dash, cap = 'butt') {
  c.save();
  c.strokeStyle = color;
  c.lineWidth = w / s;
  c.lineCap = cap;
  c.setLineDash(dash ? dash.map((d) => d / s) : []);
  strokePipe(c, p);
  c.restore();
}

// ---- the map ----------------------------------------------------------------------------------

export class AgentMap {
  /** @param {HTMLElement} root @param {MapDeps} deps */
  constructor(root, deps) {
    this.deps = deps;
    /** @type {MapData} */
    this.data = { zoom: 1, center: { x: 0, y: 0 }, nodes: [], lines: [], traffic: [] };
    this.s = 1; this.tx = 0; this.ty = 0; // the transform: screen = map * s + t
    /** @type {MapCamera} the camera the canvas was last drawn at */
    this.drawn = { s: 1, tx: 0, ty: 0 };
    this.moving = false; // a wheel gesture is on: frames only move the layers
    /** @type {Router} how the map lays out its pipes: every pipe it draws or previews comes from here */
    this.router = pipeRouter;
    this.fitted = false;
    this.refit = false; // Tidy up or Re-arrange all ran: fit the next map
    /** @type {Set<string>} */
    this.sel = new Set();
    this.selTag = ''; // the project whose tag was pressed: its tags light while it is the selection
    this.tool = 'arrow';
    /** @type {Map<string, HTMLElement>} */
    this.nodes = new Map();
    this.queued = false;
    this.cv = el('div', { class: 'mapcv', tabindex: '0', 'aria-label': 'The agent map: drag to move agents, scroll to pan, ctrl and scroll to zoom' });
    this.canvas = el('canvas', { class: 'mappipes', 'aria-hidden': 'true' });
    this.world = el('div', { class: 'mapworld' });
    this.marq = el('div', { class: 'mapmarq', hidden: true });
    this.selbox = el('div', { class: 'mapselbox', hidden: true }, el('i'), el('i'), el('i'), el('i'));
    this.hint = el('div', { class: 'maphint', hidden: true }, el('b', { text: 'No projects yet' }),
      el('span', { text: 'Agents group by project. Add your project folders, and each agent gets its project\'s tag.' }),
      el('a', { class: 'btn', href: '#agents/projects', text: 'Set up projects' }));
    this.pct = el('span', { class: 'mappct', text: '100%' });
    const btn = (label, icon, on) => el('button', { type: 'button', class: 'maptb', 'aria-label': label, title: label, html: icon, onclick: on });
    this.arrowBtn = btn('Select and move (V)', ICON.arrow, () => this.setTool('arrow'));
    this.handBtn = btn('Pan (H, or hold space)', ICON.hand, () => this.setTool('hand'));
    /** @type {Set<string>} */
    this.filters = new Set();
    /** @type {Map<string, string>} id -> how it is drawn now (lookOf, or half outside a filter) */
    this.looks = new Map();
    /** @type {Map<string, MapPoint>} each tile's spot in the last data, to see which ones the server moved */
    this.placed = new Map();
    /** @type {Map<HTMLElement, number>} the timer that ends each gliding tile's transition */
    this.glides = new Map();
    const filt = (key, label, icon) => {
      const b = btn(label, icon, () => {
        if (this.filters.has(key)) this.filters.delete(key); else this.filters.add(key);
        b.classList.toggle('on', this.filters.has(key));
        b.setAttribute('aria-pressed', String(this.filters.has(key)));
        this.render();
      });
      b.classList.add(`f-${key}`);
      b.setAttribute('aria-pressed', 'false');
      return b;
    };
    const tools = el('div', { class: 'mapbar maptools', role: 'toolbar', 'aria-label': 'Tools' }, this.arrowBtn, this.handBtn,
      el('span', { class: 'mapsep' }),
      filt('stuck', 'Show stuck agents', ICON.stuck), filt('error', 'Show agents in error', ICON.error),
      el('span', { class: 'mapsep' }),
      this.arrangeBtn = btn('Tidy up: every tile you haven\'t moved goes back in order', ICON.arrange, () => this.arrange()),
      this.arrangeAllBtn = btn('Re-arrange all: every tile, including ones you placed', ICON.arrangeAll, () => this.askArrangeAll()),
      this.wallBtn = btn('Wall: full screen, for a screen on the wall (Esc leaves)', ICON.wall, () => this.setWall(!this.wall)));
    this.wallBtn.setAttribute('aria-pressed', 'false');
    this.arrangeBtn.classList.add('maparr');
    this.arrangeAllBtn.classList.add('maparr');
    this.lightBtn = btn('Light wall', ICON.light, () => this.setLight(!this.light));
    this.lightBtn.classList.add('maplight');
    tools.append(this.lightBtn);
    const zoom = el('div', { class: 'mapbar mapzoom', role: 'toolbar', 'aria-label': 'Zoom' },
      btn('Zoom out', ICON.minus, () => this.zoomStep(-1)), this.pct, btn('Zoom in', ICON.plus, () => this.zoomStep(1)),
      el('span', { class: 'mapsep' }), btn('Fit every agent', ICON.fit, () => this.fit()));
    this.linkSvg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    this.linkSvg.setAttribute('class', 'maplink');
    this.linkSvg.setAttribute('aria-hidden', 'true');
    this.linkLine = document.createElementNS('http://www.w3.org/2000/svg', 'line');
    this.linkSvg.append(this.linkLine);
    this.linkSvg.classList.add('off');
    this.menu = el('div', { class: 'mapmenu', role: 'menu', hidden: true });
    this.picker = el('div', { class: 'mappick', role: 'dialog', 'aria-label': 'Who it is linked with', hidden: true });
    this.menu.addEventListener('keydown', (e) => { if (e.key === 'Escape') { e.preventDefault(); this.closeMenus(); this.cv.focus({ preventScroll: true }); } });
    // Editing a link (the design): the selected line's handles and action bar. Screen pixels, over
    // the tiles.
    /** @type {LinkRef|null} the line under the pointer */
    this.lkHover = null;
    /** @type {LinkRef|null} the selected line */
    this.lkSel = null;
    /** @type {SnapMemo} */
    this.snapMemo = { key: '', pipe: null };
    /** @type {Map<string, string>} each agent's project as last drawn, for the router's project blocks */
    this.groups = new Map();
    this.lkA = el('i', { class: 'lkh', 'data-end': 'a', title: 'Drag this end to another agent: the link moves to it', hidden: true });
    this.lkB = el('i', { class: 'lkh', 'data-end': 'b', title: 'Drag this end to another agent: the link moves to it', hidden: true });
    this.lkDel = el('button', { type: 'button', class: 'lkb del', 'aria-label': 'Delete the link', title: 'Delete the link', html: LK_ICON.delete, onclick: () => this.unlink() });
    this.lkBar = el('div', { class: 'lkbar', role: 'toolbar', 'aria-label': 'Link', hidden: true }, this.lkDel);
    this.lk = el('div', { class: 'maplk' }, this.lkA, this.lkB, this.lkBar);
    this.lk.addEventListener('keydown', (e) => { if (e.key === 'Escape') { e.preventDefault(); this.lkSel = null; this.schedule(); this.cv.focus({ preventScroll: true }); } });
    this.cv.append(this.canvas, this.world, this.marq, this.selbox, this.linkSvg, this.lk, tools, zoom, this.hint, this.menu, this.picker);
    this.legend = new MapLegend(this.cv, deps.tile);
    root.replaceChildren(this.cv);
    halfVars(this.cv);
    this.setTool('arrow');
    this.wire();
    new ResizeObserver(() => { if (this.autoFit && this.data?.nodes.length) this.fit(); else this.schedule(); }).observe(this.cv);
  }

  /** @param {MapData} m */
  setData(m) {
    if (!m || !Array.isArray(m.nodes)) return;
    if (this.drag) { this.pending = m; return; } // after the drop
    // Spots just dropped hold until the server's answer has them (or for 5 s): a map read
    // before the save would put them back.
    if (this.held && Date.now() - this.held.at < 5000) {
      for (const n of m.nodes) {
        const h = this.held.spots[n.id];
        if (!h) continue;
        if (n.x === h.x && n.y === h.y) delete this.held.spots[n.id]; else { n.x = h.x; n.y = h.y; }
      }
    }
    this.data = m;
    if (this.refit && m.nodes.length) {
      this.refit = false;
      this.fitted = true;
      this.fit();
    } else if (!this.fitted && m.nodes.length) {
      this.fitted = true;
      if (m.zoom && m.center && (m.center.x || m.center.y || m.zoom !== 1)) this.center(m.center, m.zoom); else this.fit();
    }
    this.render();
  }

  // render brings the tiles in line with the data and the deck's agents, then the pipes.
  render() {
    const agents = new Map(this.deps.agents().map((a) => [a.id, a]));
    const seen = new Set();
    const at = this.positions(); // a drag in progress keeps its tiles where the pointer has them
    for (const n of this.data.nodes) {
      seen.add(n.id);
      let box = this.nodes.get(n.id);
      if (!box) {
        box = el('div', { class: 'mnode', 'data-id': n.id });
        // Connector dots at the edge midpoints, shown on hover (the design), and the badge of an agent a line can't go to.
        for (const side of Object.keys(DOT_AT)) box.append(el('i', { class: `mdot ${side}`, 'data-side': side, 'aria-hidden': 'true' }));
        box.append(el('span', { class: 'lknob', 'aria-hidden': 'true', html: LK_ICON.no }));
        this.nodes.set(n.id, box);
        this.world.append(box);
      }
      this.fill(box, n, agents.get(n.id));
      const q = at.get(n.id);
      // A tile the server moved (Tidy up, or an agent whose project changed) glides to its new spot; nothing else does.
      const was = this.placed.get(n.id);
      if (was && (was.x !== n.x || was.y !== n.y) && !this.drag) this.glide(box);
      this.placed.set(n.id, { x: n.x, y: n.y });
      box.style.transform = `translate(${q.x}px, ${q.y}px)`;
    }
    for (const [id, box] of this.nodes) {
      if (!seen.has(id)) { box.remove(); this.nodes.delete(id); this.sel.delete(id); this.looks.delete(id); this.placed.delete(id); }
    }
    this.markWire();
    this.hint.hidden = this.deps.hasProjects() || !this.data.nodes.length;
    const known = new Set(this.data.nodes.map((n) => n.id));
    if ([...agents.keys()].some((id) => !known.has(id))) this.deps.reload();
    this.tip?.refresh();
    this.schedule();
  }

  /** glide lets one tile move to its next spot in a short transition. @param {HTMLElement} box */
  glide(box) {
    box.classList.add('glide');
    clearTimeout(this.glides.get(box));
    this.glides.set(box, setTimeout(() => { box.classList.remove('glide'); this.glides.delete(box); }, 300));
  }

  /** fill draws one node: its tile in its look, its project tag and its marks. @param {HTMLElement} box @param {MapNode} n @param {DeckAgent} [a] */
  fill(box, n, a) {
    let look = !a ? 'gone' : lookOf(a);
    if (look === 'vivid' && this.filters.size && ![...this.filters].some((f) => FILTERS[f](a))) look = 'half';
    if (look === 'vivid' && this.drag?.kind === 'wire' && this.drag.bad.has(n.id) && n.id !== this.drag.src) look = 'half'; // a line can't go to it
    this.looks.set(n.id, look);
    const [tagName, tagColor] = tagOf(a, this.deps.hasProjects());
    const tagsel = !!tagName && tagName === this.selTag;
    const sig = [look, tagName, tagColor, !!a?.stuck, a?.status, !a, this.sel.has(n.id), tagsel].join('|');
    if (a) { // the tile updates itself in place (its critter keeps moving)
      const t = this.deps.tile(a, look);
      if (t.parentNode !== box) box.prepend(t);
    }
    if (box.dataset.sig === sig) return;
    box.dataset.sig = sig;
    box.className = `mnode ${look}${a?.status === 'error' ? ' err' : ''}${this.sel.has(n.id) ? ' sel' : ''}${tagsel ? ' tagsel' : ''}${this.drag?.moving?.has(n.id) ? ' lift' : ''}`;
    box.dataset.tag = tagName || '';
    box.querySelectorAll(':scope > .mk, :scope > .ptag, :scope > .ghostnd').forEach((x) => x.remove());
    if (!a) box.querySelector(':scope > .tile')?.remove();
    if (!a) box.append(el('div', { class: 'ghostnd', text: 'gone', title: `${n.id}: not on the deck now` }));
    if (a?.stuck) box.append(el('span', { class: 'mk', title: 'Stuck: no change for a while', html: CLOCK }));
    if (tagName) box.append(el('span', { class: 'ptag', text: tagName, vars: { '--gc': look === 'half' ? dim(tagColor) : tagColor } }));
  }

  // ---- drawing: one frame, only when something changed --------------------------------------

  schedule() {
    if (this.queued) return;
    this.queued = true;
    requestAnimationFrame(() => { this.queued = false; this.draw(); });
  }

  draw() {
    const w = this.cv.clientWidth, h = this.cv.clientHeight;
    if (!w || !h) return;
    this.world.style.transform = `translate(${this.tx}px, ${this.ty}px) scale(${this.s})`;
    this.world.style.setProperty('--lk-inv', String(1 / this.s)); // dots and badges keep their screen size
    const grid = (this.s >= 0.5 ? GRID : T) * this.s; // a dot every GRID, or every tile below half size, in map space
    this.cv.style.backgroundSize = `${grid}px ${grid}px`;
    // A dot is drawn in the middle of its cell: half a cell back puts it on the grid's points, where tiles' anchors land (SNAP_ANCHOR).
    this.cv.style.backgroundPosition = `${this.tx - grid / 2}px ${this.ty - grid / 2}px`;
    if (this.moving) { this.follow(); return; }
    this.pct.textContent = `${Math.round(this.s * 100)}%`;
    this.drawn = { s: this.s, tx: this.tx, ty: this.ty };
    this.canvas.style.removeProperty('transform');
    this.selbox.style.removeProperty('transform');
    // Below 1x the canvas draws at 1x pixel density.
    const dpr = this.s < 1 || this.wall ? 1 : window.devicePixelRatio || 1; // the wall draws at 1x, to save power
    if (this.canvas.width !== Math.round(w * dpr) || this.canvas.height !== Math.round(h * dpr)) {
      this.canvas.width = Math.round(w * dpr); this.canvas.height = Math.round(h * dpr);
      this.canvas.style.width = `${w}px`; this.canvas.style.height = `${h}px`;
    }
    const c = this.canvas.getContext('2d');
    c.setTransform(1, 0, 0, 1, 0, 0);
    c.clearRect(0, 0, this.canvas.width, this.canvas.height);
    c.setTransform(dpr * this.s, 0, 0, dpr * this.s, dpr * this.tx, dpr * this.ty);
    c.lineWidth = LINE_PX / this.s;
    c.lineJoin = 'round';
    const at = this.positions();
    this.placeSelbox(at);
    // Lines go round each project's tiles (clustersOf): the project is the tag over a tile.
    const groups = new Map([...this.nodes].map(([id, box]) => [id, box.dataset.tag || '']));
    this.groups = groups;
    const hier = hierarchyPipes(this.data, at, this.router, groups);
    const half = (id) => this.looks.get(id) === 'half';
    this.pipes = [...hier, ...trafficPipes(this.data, at, hier, groups)];
    const moved = this.drag?.kind === 'wire' ? this.drag.old : null; // drawn as a ghost instead
    const shownLine = (p) => !moved || p.traffic || !sameLink(p, moved);
    // At rest only the links' lines are drawn. A traffic route shows while a comet runs on it, or
    // while one of its agents is hovered or selected.
    const now = performance.now();
    this.comets = (this.comets || []).filter((m) => now < m.t0 + m.ms);
    const flying = new Set(this.comets.map((m) => `${m.pipe.a}>${m.pipe.b}`)); // routes are laid out again each frame
    const shown = (p) => flying.has(`${p.a}>${p.b}`) || [p.a, p.b].some((id) => id === this.lit || this.sel.has(id));
    const lines = [];
    for (const p of this.pipes) {
      if (p.traffic) {
        if (!shown(p)) continue;
        if (p.unknown) this.drawUnknown(c, p, half(p.b)); else strokeRoute(c, p, this.s, this.light, half(p.a) && half(p.b));
        continue;
      }
      if (!shownLine(p)) continue;
      lines.push(p);
    }
    this.strokeLines(c, lines, half);
    this.drawLinks(c, at);
    this.drawComets(c);
    this.placeLinkUi();
    this.tip?.place();
  }

  /** strokeLines strokes the links' lines, one path per colour: lines of one agent that share a
   * run (a tree, see freeRepair) read as one line there, never the sum of them.
   * @param {CanvasRenderingContext2D} c @param {MapPipe[]} pipes @param {(id: string) => boolean} half */
  strokeLines(c, pipes, half) {
    /** @type {Map<string, Path2D>} */
    const paths = new Map();
    for (const p of pipes) {
      const col = pipeColor(half(p.a) && half(p.b), this.light);
      if (!paths.has(col)) paths.set(col, new Path2D());
      tracePipe(paths.get(col), p);
    }
    for (const [col, path] of paths) {
      c.strokeStyle = col;
      c.stroke(path);
    }
  }

  // follow: a frame during a wheel gesture. The canvas and the selection box keep their last
  // frame and move with the camera by a CSS transform; the tiles keep their level of detail.
  // Everything is drawn again for the new zoom once the gesture settles.
  follow() {
    const k = this.s / this.drawn.s;
    const t = `translate(${this.tx - this.drawn.tx * k}px, ${this.ty - this.drawn.ty * k}px) scale(${k})`;
    this.canvas.style.setProperty('transform', t);
    // The box sits at (left, top): its origin goes back to the map's corner.
    this.selbox.style.setProperty('transform-origin', `${-parseFloat(this.selbox.style.left) || 0}px ${-parseFloat(this.selbox.style.top) || 0}px`);
    this.selbox.style.setProperty('transform', t);
  }

  // wheelMoved: a wheel event moved the camera. Frames only move the layers until the wheel has
  // been still for SETTLE_MS; then one full frame, and the view is saved.
  wheelMoved() {
    if (!this.moving) this.cv.classList.add('moving');
    this.moving = true;
    this.schedule();
    clearTimeout(this.settleTimer);
    this.settleTimer = setTimeout(() => {
      this.moving = false;
      this.cv.classList.remove('moving');
      this.schedule();
      this.saveView();
    }, SETTLE_MS);
  }

  /** drawUnknown: the dashed line and its "?" node. @param {CanvasRenderingContext2D} c @param {MapPipe} p @param {boolean} dimmed */
  drawUnknown(c, p, dimmed) {
    const q = p.pts[0];
    c.save();
    c.setLineDash([4 / this.s, 4 / this.s]);
    c.strokeStyle = pipeColor(dimmed, this.light);
    c.beginPath();
    const e = p.pts[1], d = Math.hypot(e.x - q.x, e.y - q.y) || 1;
    c.moveTo(q.x + ((e.x - q.x) / d) * QNODE.r, q.y + ((e.y - q.y) / d) * QNODE.r); // from the circle's edge
    c.lineTo(e.x, e.y);
    c.stroke();
    const mark = this.light ? QMARK_LIGHT : QMARK;
    c.strokeStyle = dimmed ? dim(mark) : mark;
    c.lineWidth = 1.5 / this.s;
    c.beginPath();
    c.arc(q.x, q.y, QNODE.r, 0, Math.PI * 2);
    c.stroke();
    c.setLineDash([]);
    c.fillStyle = c.strokeStyle;
    c.font = `700 14px ${getComputedStyle(this.cv).getPropertyValue('--f-mono') || 'monospace'}`;
    c.textAlign = 'center';
    c.textBaseline = 'middle';
    c.fillText('?', q.x, q.y + 1);
    c.restore();
  }

  // ---- comets: one per traffic event, along its line, then gone ------------------------------

  /** comet starts one for a traffic event (GET /v1/events "traffic"). @param {MapTraffic} ev */
  comet(ev) {
    if (!ev || window.matchMedia?.('(prefers-reduced-motion: reduce)').matches || document.hidden) return;
    if (this.wall && this.wallComets === false) return;
    const from = ev.from === UNKNOWN ? unknownID(ev.to) : ev.from;
    const p = (this.pipes || []).find((q) => (q.a === from && q.b === ev.to) || (q.a === ev.to && q.b === from));
    if (!p) return; // not an agent's line (the web, a board), or a pair the map hasn't drawn yet
    /** @type {MapComet[]} */
    this.comets = this.comets || [];
    const now = performance.now();
    if (this.comets.some((x) => x.pipe === p && now < x.t0 + x.ms)) return; // one train at a time on a line
    // How busy the pair is: a train of 1, 2 or 3 comets, each going along once, 1/n of a run apart.
    const n = trainOf(busyness(this.data.traffic, from, ev.to));
    const ms = cometMs(pipePath(p).len); // the drawn length, corners included
    for (let i = 0; i < n; i++) this.comets.push({ pipe: p, rev: p.a !== from, t0: now + (i * ms) / n, ms });
    this.schedule();
  }

  /** drawComets draws the comets in flight and keeps frames coming only while there are some. @param {CanvasRenderingContext2D} c */
  drawComets(c) {
    if (!this.comets?.length) return;
    const now = performance.now();
    const M = MOTION.comet;
    const dpr = c.getTransform().a / this.s; // shadows are in canvas pixels, not map units
    this.comets = this.comets.filter((m) => {
      if (now < m.t0) return true; // later in its train
      if (now >= m.t0 + m.ms) return false;
      const path = pipePath(m.pipe);
      const head = ((now - m.t0) / 1000) * M.speed; // linear: the head's distance from the sender
      // Colour says direction only: orange along the line (from the higher agent, or the way its first
      // message went), pale against it. Half chroma when both agents are idle, as the line is.
      let look = m.rev ? (this.light ? M.backLight : M.back) : M.out;
      if (this.looks.get(m.pipe.a) === 'half' && this.looks.get(m.pipe.b) === 'half') look = dimLook(look);
      c.save();
      c.lineCap = 'round';
      c.globalAlpha = look.tailAlpha;
      c.strokeStyle = look.tail;
      c.lineWidth = M.width / this.s;
      strokeAlong(c, path, m.rev, head - M.tail, head);
      c.globalAlpha = look.headAlpha;
      c.strokeStyle = look.head;
      c.lineWidth = M.headWidth / this.s;
      // The board's glow is a CSS drop-shadow chain; a canvas without filters gets the first as a shadow.
      const glow = look.glow.map((g) => `drop-shadow(0 0 ${g.blur * this.s * dpr}px ${g.color})`).join(' ');
      if (FILTERS_2D) c.filter = glow || 'none';
      else if (look.glow.length) { c.shadowColor = look.glow[0].color; c.shadowBlur = look.glow[0].blur * this.s * dpr; }
      strokeAlong(c, path, m.rev, head - M.head, head);
      c.restore();
      return true;
    });
    // One more frame after the last comet lands: it takes the route away.
    // Frames only while a comet flies; on the wall at most MOTION.comet.wallFps a second.
    if (this.wall) { clearTimeout(this.cometTimer); this.cometTimer = setTimeout(() => this.schedule(), 1000 / M.wallFps); } else this.schedule();
  }

  /** positions: every node where it is drawn now (a drag moves some). @returns {Map<string, MapNode>} */
  positions() {
    const at = new Map();
    for (const n of this.data.nodes) {
      const d = this.drag?.moving?.has(n.id) ? this.drag.d : null;
      at.set(n.id, d ? { ...n, x: n.x + d.x, y: n.y + d.y } : n);
    }
    return at;
  }

  // ---- view -----------------------------------------------------------------------------------

  /** @param {MapPoint} c @param {number} s */
  center(c, s) {
    this.s = s;
    this.tx = this.cv.clientWidth / 2 - c.x * s;
    this.ty = this.cv.clientHeight / 2 - c.y * s;
    this.schedule();
  }

  /** fit shows every agent on view. Until the canvas has its
   * size (the page is still laying out), it waits for it, and until someone moves the map, it
   * fits again whenever the canvas changes size: a fit made too early is never the one that stays. */
  fit() {
    const ns = this.data.nodes;
    if (!ns.length) return;
    this.autoFit = true;
    if (this.cv.clientWidth < 200 || this.cv.clientHeight < 200) return; // the ResizeObserver fits it
    const x0 = Math.min(...ns.map((n) => n.x)), y0 = Math.min(...ns.map((n) => n.y)) - 40;
    const x1 = Math.max(...ns.map((n) => n.x + T)), y1 = Math.max(...ns.map((n) => n.y + T));
    const w = this.cv.clientWidth, h = this.cv.clientHeight;
    const s = Math.min(2, Math.max(MIN_ZOOM, Math.min((w - 160) / (x1 - x0 || 1), (h - 160) / (y1 - y0 || 1))));
    this.center({ x: (x0 + x1) / 2, y: (y0 + y1) / 2 }, s);
  }

  /** zoomAt: zoom to s, keeping the map point under (sx, sy) where it is. @param {number} s @param {number} sx @param {number} sy */
  zoomAt(s, sx, sy) {
    this.anchor(s, sx, sy);
    this.schedule();
    this.saveView();
  }

  /** anchor moves the camera to zoom s, keeping the map point under (sx, sy) where it is, and draws nothing. @param {number} s @param {number} sx @param {number} sy */
  anchor(s, sx, sy) {
    s = Math.min(2, Math.max(MIN_ZOOM, s));
    this.tx = sx - (sx - this.tx) * (s / this.s);
    this.ty = sy - (sy - this.ty) * (s / this.s);
    this.s = s;
  }

  zoomStep(dir) {
    const next = dir > 0 ? ZOOMS.find((z) => z > this.s + 0.001) : [...ZOOMS].reverse().find((z) => z < this.s - 0.001);
    this.zoomAt(next ?? this.s, this.cv.clientWidth / 2, this.cv.clientHeight / 2);
  }

  // ---- the wall: the map alone, full screen, for watching ------------------------------------

  /** setWall turns the wall on or off. On, the map fills the screen, fits every agent, and only
   * watches: no selecting or moving, frames at 1x, comets at 30 a second. @param {boolean} on */
  setWall(on) {
    if (on === !!this.wall) return;
    this.wall = on;
    this.cv.classList.toggle('wall', on);
    this.wallBtn.classList.toggle('on', on);
    this.wallBtn.setAttribute('aria-pressed', String(on));
    this.select([], false);
    if (on) this.stopEditing(); // the wall only watches
    this.deps.wall(on);
    let light = false;
    try { light = localStorage.getItem('mapWallLight') === '1'; } catch (e) { /* private mode */ }
    this.setLight(on && light);
    if (on) {
      /** @type {MapCamera} */
      this.beforeWall = { s: this.s, tx: this.tx, ty: this.ty };
      this.autoFitBeforeWall = !!this.autoFit;
      this.cv.requestFullscreen?.().catch(() => {}); // a page without fullscreen still gets the wall look
    } else {
      if (document.fullscreenElement === this.cv) document.exitFullscreen?.().catch(() => {});
      if (this.beforeWall) Object.assign(this, this.beforeWall);
      this.autoFit = !!this.autoFitBeforeWall; // the wall's own fit doesn't decide how the map opens
    }
    requestAnimationFrame(() => { if (this.wall) this.fit(); else this.schedule(); });
  }

  /** setLight: the wall on a light ground (remembered on this computer). @param {boolean} on */
  setLight(on) {
    this.light = on && !!this.wall;
    this.cv.classList.toggle('light', this.light);
    this.lightBtn.classList.toggle('on', on);
    this.lightBtn.setAttribute('aria-pressed', String(on));
    try { localStorage.setItem('mapWallLight', on ? '1' : ''); } catch (e) { /* private mode */ }
    this.schedule();
  }

  /** @param {string} t */
  setTool(t) {
    this.tool = t;
    this.arrowBtn.classList.toggle('on', t === 'arrow');
    this.handBtn.classList.toggle('on', t === 'hand');
    this.arrowBtn.setAttribute('aria-pressed', String(t === 'arrow'));
    this.handBtn.setAttribute('aria-pressed', String(t === 'hand'));
    this.cv.classList.toggle('panning', t === 'hand');
  }

  /** askArrangeAll: a short confirm under the Re-arrange all button. */
  askArrangeAll() {
    this.closeMenus();
    const go = el('button', { type: 'button', role: 'menuitem', class: 'mapmi', text: 'Move every tile', onclick: () => { this.closeMenus(); this.arrange(true); } });
    const no = el('button', { type: 'button', role: 'menuitem', class: 'mapmi', text: 'Cancel', onclick: () => { this.closeMenus(); this.cv.focus({ preventScroll: true }); } });
    this.menu.replaceChildren(el('div', { class: 'mapmh', text: 'Re-arrange all' }), el('p', { class: 'mapmt', text: 'Moves every tile, including ones you placed.' }), go, no);
    const b = this.arrangeAllBtn.getBoundingClientRect(), c = this.cv.getBoundingClientRect();
    this.place(this.menu, { x: b.left - c.left, y: b.bottom - c.top + 6 });
    no.focus({ preventScroll: true });
  }

  /** arrange puts every tile nobody moved by hand back in the automatic layout, and fits the map
   * to it. Tiles you moved stay where you put them, unless all is set (Re-arrange all).
   * @param {boolean} [all] */
  async arrange(all = false) {
    try {
      await this.deps.api('PUT', '/v1/map/positions', all ? { arrange: true, all: true } : { arrange: true });
      this.refit = true; // the new layout comes with the next map: fit to it, as the Fit button does
      this.deps.reload();
    } catch (e) {
      this.deps.toast(`Couldn't re-arrange: ${e.message || e}`, true);
    }
  }

  // saveView keeps where the map is looking, a moment after it stops moving.
  saveView() {
    this.autoFit = false; // someone moved it: from now on the map stays where they put it
    if (this.wall) return; // the wall fits itself; its view isn't the map's saved one
    clearTimeout(this.viewTimer);
    this.viewTimer = setTimeout(() => {
      const c = { x: (this.cv.clientWidth / 2 - this.tx) / this.s, y: (this.cv.clientHeight / 2 - this.ty) / this.s };
      this.deps.api('PUT', '/v1/map/positions', { zoom: this.s, center: c }).catch(() => {});
    }, 800);
  }

  // ---- selection --------------------------------------------------------------------------------

  /** @param {string[]} ids @param {boolean} add @param {string} [tag] the project, when its tag picked them */
  select(ids, add, tag = '') {
    if (!add) this.sel.clear();
    for (const id of ids) { if (add && this.sel.has(id) && ids.length === 1) this.sel.delete(id); else this.sel.add(id); }
    this.selTag = tag;
    for (const [id, box] of this.nodes) { box.classList.toggle('sel', this.sel.has(id)); box.classList.toggle('tagsel', !!tag && box.dataset.tag === tag); }
    this.schedule();
  }

  // placeSelbox: a box with handles around two or more selected agents, in screen pixels. Each
  // selected tile also shows its own orange edge (the design).
  /** @param {Map<string, MapNode>} at */
  placeSelbox(at) {
    const ns = [...this.sel].map((id) => at.get(id)).filter(Boolean);
    this.selbox.hidden = ns.length < 2;
    if (ns.length < 2) return;
    const pad = this.selTag ? 24 : 14, top = 30; // around the tiles and their project tags (a lit tag's ring needs more)
    const x0 = Math.min(...ns.map((n) => n.x)) - pad, y0 = Math.min(...ns.map((n) => n.y)) - top;
    const x1 = Math.max(...ns.map((n) => n.x + T)) + pad, y1 = Math.max(...ns.map((n) => n.y + T)) + pad;
    const st = this.selbox.style;
    st.setProperty('left', `${x0 * this.s + this.tx}px`); st.setProperty('top', `${y0 * this.s + this.ty}px`);
    st.setProperty('width', `${(x1 - x0) * this.s}px`); st.setProperty('height', `${(y1 - y0) * this.s}px`);
  }

  /** projectTiles: the ids of every tile under one project tag. @param {string} tag @returns {string[]} */
  projectTiles(tag) {
    return [...this.nodes].filter(([, box]) => box.dataset.tag === tag).map(([id]) => id);
  }

  // ---- input ------------------------------------------------------------------------------------

  wire() {
    const cv = this.cv;
    const local = (e) => { const r = cv.getBoundingClientRect(); return { x: e.clientX - r.left, y: e.clientY - r.top }; };
    const toMap = (p) => ({ x: (p.x - this.tx) / this.s, y: (p.y - this.ty) / this.s });
    // With the pointer captured the event's target is the map, so the tile is found by its spot.
    const nodeAt = (e) => document.elementFromPoint(e.clientX, e.clientY)?.closest('.mnode');
    // A line being drawn follows the pointer, and finds the agent under it.
    const wireMove = (e) => {
      const d = /** @type {LinkWire} */ (this.drag);
      d.at = toMap(local(e));
      const over = nodeAt(e)?.dataset.id || '';
      const ok = !!over && over !== d.src && !d.bad.has(over);
      d.over = ok ? over : '';
      d.hot = '';
      d.lit = '';
      const at = this.positions(), n = ok && at.get(over);
      // Over an agent, the dots lit are the ones the line it would get leaves and goes into.
      const p = n && this.snapPipe(d.src, over, at);
      if (p) {
        const [s, e] = p.a === d.src ? [p.pts[0], p.pts[p.pts.length - 1]] : [p.pts[p.pts.length - 1], p.pts[0]];
        d.lit = sideAt(s, at.get(d.src));
        d.hot = sideAt(e, n);
      } else if (n) {
        let best = Infinity;
        for (const [side, q] of Object.entries(DOT_AT)) {
          const dd = Math.hypot(n.x + q.x - d.at.x, n.y + q.y - d.at.y);
          if (dd < best) { best = dd; d.hot = side; }
        }
      }
      this.markWire();
      this.schedule();
    };
    // Hovering a line (not on a tile) draws it pale, for a click to select.
    const hoverLink = (e) => {
      const off = this.wall || this.moving || e.target.closest('.mnode, .mapbar, .maphint, .maplegend, .mapmenu, .mappick, .maptip, .lkbar, .lkh');
      const ref = off ? null : this.linkAt(toMap(local(e)));
      if (sameLink(ref, this.lkHover) || (!ref && !this.lkHover)) return;
      this.lkHover = ref;
      cv.classList.toggle('lkhov', !!ref);
      this.schedule();
    };
    cv.addEventListener('pointerleave', () => { if (this.lkHover) { this.lkHover = null; cv.classList.remove('lkhov'); this.schedule(); } });
    document.addEventListener('fullscreenchange', () => { if (this.wall && document.fullscreenElement !== cv) this.setWall(false); });
    // The wheel, as in Figma: ctrl or cmd and the wheel zoom at the pointer (a trackpad pinch
    // arrives as a ctrl wheel); a plain wheel or a two-finger scroll pans, shift and a mouse wheel
    // pan sideways.
    cv.addEventListener('wheel', (e) => {
      if (e.target.closest('.mappick, .mapmenu')) return; // the picker's list scrolls itself
      e.preventDefault();
      const unit = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? cv.clientHeight : 1; // lines, pages, pixels
      const dx = e.deltaX * unit, dy = e.deltaY * unit;
      if (e.ctrlKey || e.metaKey) {
        const p = local(e);
        this.anchor(this.s * Math.exp(Math.max(-WHEEL_STEP, Math.min(WHEEL_STEP, -dy * WHEEL_K))), p.x, p.y);
      } else if (e.shiftKey && !dx) this.tx -= dy;
      else { this.tx -= dx; this.ty -= dy; }
      this.closeMenus();
      this.wheelMoved();
    }, { passive: false });
    cv.addEventListener('pointerdown', (e) => {
      if (e.button !== 0 && e.button !== 1) return;
      if (e.target.closest('.mapbar, .maphint, .maplegend, .mapmenu, .mappick, .maptip, .lkbar')) return;
      this.closeMenus();
      const p = local(e);
      const node = e.target.closest('.mnode');
      const edit = !this.wall && e.button === 0 && this.tool !== 'hand' && !this.space;
      const dot = edit && node && e.target.closest('.mdot');
      const hdl = edit && e.target.closest('.lkh');
      e.preventDefault();
      cv.focus({ preventScroll: true, focusVisible: false });
      cv.setPointerCapture(e.pointerId);
      if (hdl) {
        this.startRetarget(hdl.dataset.end);
      } else if (dot) {
        // From a connector dot: the agent it is dropped on gets linked with this one.
        const id = node.dataset.id, side = dot.dataset.side, n = this.positions().get(id);
        const from = { x: n.x + DOT_AT[side].x, y: n.y + DOT_AT[side].y };
        this.lkSel = null;
        this.beginWire({ kind: 'wire', src: id, side, from, at: from, over: '', hot: '', bad: this.badTargets(id) });
      } else if (e.button === 0 && e.altKey && node && !this.wall && this.tool !== 'hand' && !this.space) {
        // Option drag: a line from this tile to the one it should be linked with.
        this.drag = { kind: 'link', id: node.dataset.id, from: p };
        node.classList.add('linkfrom');
        this.linkTo(p, p);
      } else if (e.button === 1 || this.tool === 'hand' || this.space || this.wall) {
        this.drag = { kind: 'pan', from: p, t: { x: this.tx, y: this.ty } };
      } else if (node) {
        this.lkSel = null;
        const id = node.dataset.id, was = this.sel.has(id);
        // On a project tag: every tile with that tag, then the same move. A click leaves them selected.
        const tag = e.target.closest('.ptag') ? node.dataset.tag : '';
        if (tag) { this.select(this.projectTiles(tag), false, tag); cv.classList.add('tagdrag'); }
        else if (!this.sel.has(id)) this.select([id], e.shiftKey);
        // Shift on a selected agent takes it out on a click, but a drag moves it with the rest.
        const lifted = this.data.nodes.filter((n) => this.sel.has(n.id));
        // d is the move, snapped so the tiles' anchor (SNAP_ANCHOR) lands on the grid; raw is the pointer's own.
        this.drag = { kind: 'move', from: toMap(p), d: { x: 0, y: 0 }, raw: { x: 0, y: 0 }, corner: { x: Math.min(...lifted.map((n) => n.x)), y: Math.min(...lifted.map((n) => n.y)) },
          moving: new Set(this.sel), id, toggle: !tag && e.shiftKey && was && this.sel.size > 1, open: !tag && !e.shiftKey };
        for (const m of this.drag.moving) this.nodes.get(m)?.classList.add('lift');
        // Ghosts: where the moving agents were, until the drop.
        this.drag.ghosts = this.data.nodes.filter((n) => this.drag.moving.has(n.id)).map((n) => {
          const g = el('div', { class: 'mapghost', 'aria-hidden': 'true' });
          g.style.transform = `translate(${n.x}px, ${n.y}px)`;
          this.world.prepend(g);
          return g;
        });
      } else {
        const hit = edit && this.linkAt(toMap(p));
        if (hit) { // a click on a line selects it
          this.lkSel = hit;
          this.lkHover = null;
          cv.classList.remove('lkhov');
          this.select([], false);
          return;
        }
        if (this.lkSel) { this.lkSel = null; this.schedule(); } // empty canvas: nothing selected
        if (!e.shiftKey) this.select([], false);
        this.drag = { kind: 'marquee', from: toMap(p), base: new Set(this.sel) };
      }
      cv.classList.toggle('dragging', !!this.drag && this.drag.kind !== 'wire');
    });
    cv.addEventListener('pointermove', (e) => {
      const d = this.drag;
      if (!d) { hoverLink(e); return; }
      const p = local(e);
      if (d.kind === 'wire') {
        wireMove(e);
      } else if (d.kind === 'pan') {
        this.tx = d.t.x + p.x - d.from.x; this.ty = d.t.y + p.y - d.from.y;
        this.schedule();
      } else if (d.kind === 'link') {
        const box = this.nodes.get(d.id);
        const r = box?.getBoundingClientRect(), c = cv.getBoundingClientRect();
        const from = r ? { x: r.left + r.width / 2 - c.left, y: r.top - c.top } : d.from; // the tile's top edge
        this.linkTo(from, p);
        const over = nodeAt(e);
        const to = over && over.dataset.id !== d.id ? over.dataset.id : '';
        if (to !== d.over) {
          if (d.over) this.nodes.get(d.over)?.classList.remove('linkto');
          if (to) this.nodes.get(to)?.classList.add('linkto');
          d.over = to;
        }
      } else if (d.kind === 'move') {
        const q = toMap(p);
        d.raw = { x: q.x - d.from.x, y: q.y - d.from.y };
        d.d = { x: onGrid(d.corner.x + d.raw.x) - d.corner.x, y: onGrid(d.corner.y + d.raw.y) - d.corner.y };
        for (const id of d.moving) {
          const n = this.data.nodes.find((x) => x.id === id);
          const box = this.nodes.get(id);
          if (n && box) box.style.transform = `translate(${n.x + d.d.x}px, ${n.y + d.d.y}px)`;
        }
        this.schedule();
      } else {
        const q = toMap(p);
        const x0 = Math.min(q.x, d.from.x), y0 = Math.min(q.y, d.from.y), x1 = Math.max(q.x, d.from.x), y1 = Math.max(q.y, d.from.y);
        Object.assign(this.marq.style, { left: `${x0 * this.s + this.tx}px`, top: `${y0 * this.s + this.ty}px`, width: `${(x1 - x0) * this.s}px`, height: `${(y1 - y0) * this.s}px` });
        this.marq.hidden = false;
        const hit = this.data.nodes.filter((n) => n.x < x1 && n.x + T > x0 && n.y < y1 && n.y + T > y0).map((n) => n.id);
        this.select([...d.base, ...hit], false);
      }
    });
    const end = () => {
      const d = this.drag;
      if (!d) return;
      if (d.kind === 'wire') { this.endWire(/** @type {LinkWire} */ (d)); return; }
      this.drag = null;
      this.marq.hidden = true;
      cv.classList.remove('tagdrag', 'dragging');
      if (d.kind === 'pan') this.saveView();
      if (d.kind === 'link') {
        this.linkSvg.classList.add('off');
        this.nodes.get(d.id)?.classList.remove('linkfrom');
        if (d.over) { this.nodes.get(d.over)?.classList.remove('linkto'); this.link(d.id, d.over); }
      }
      if (d.kind === 'move') {
        for (const id of d.moving) this.nodes.get(id)?.classList.remove('lift');
        for (const g of d.ghosts) g.remove();
        if (Math.hypot(d.raw.x, d.raw.y) * this.s > 3 && (d.d.x || d.d.y)) {
          this.pending = null; // read before the drop
          this.drop(d.moving, d.d);
        } else if (Math.hypot(d.raw.x, d.raw.y) * this.s > 3) {
          this.render(); // dragged, but back on the grid point it started from: nothing moved
        } else {
          if (d.toggle) this.select([d.id], true); // shift click on a selected agent: out of the selection
          this.render(); // a click: back where it was
          if (d.open && this.agentOn(d.id)) { this.select([d.id], false); this.deps.open(d.id); } // a plain click: just this one, and its sidebar
        }
      }
      if (this.pending) { const m = this.pending; this.pending = null; this.setData(m); }
    };
    cv.addEventListener('pointerup', end);
    cv.addEventListener('pointercancel', end);
    cv.addEventListener('lostpointercapture', end);
    // A tile is a link to its agent: a click selects it and opens its sidebar (so does a double click).
    cv.addEventListener('click', (e) => { if (e.target.closest('.mnode')) e.preventDefault(); });
    cv.addEventListener('dblclick', (e) => { if (this.wall) return; const n = nodeAt(e); if (n && this.agentOn(n.dataset.id)) this.deps.open(n.dataset.id); });
    cv.addEventListener('dragstart', (e) => e.preventDefault());
    // Hovering a tile shows its traffic routes.
    const hover = (e) => {
      const id = e.type === 'pointerout' ? '' : e.target.closest('.mnode')?.dataset.id || '';
      if (id === this.lit) return;
      this.lit = id;
      if (this.pipes?.some((p) => p.traffic)) this.schedule();
    };
    cv.addEventListener('pointerover', hover);
    cv.addEventListener('pointerout', hover);
    // Right click on a tile: its menu. The wall only watches: no menu there.
    cv.addEventListener('contextmenu', (e) => {
      if (e.target.closest('.mapbar, .maphint, .maplegend, .mapmenu, .mappick, .maptip')) return;
      e.preventDefault();
      const n = e.target.closest('.mnode');
      if (!n || this.wall) { this.closeMenus(); return; }
      this.openMenu(n.dataset.id, local(e));
    });
    cv.addEventListener('keydown', (e) => {
      if (e.target !== cv) return; // keys on the map's own buttons and panels are theirs
      if (e.key === ' ') { this.space = true; cv.classList.add('panning'); e.preventDefault(); }
      else if (e.key === 'Escape') {
        if (this.wall) this.setWall(false);
        else if (!this.menu.hidden || !this.picker.hidden) this.closeMenus();
        else if (this.drag?.kind === 'wire') this.cancelWire();
        else if (this.lkSel) { this.lkSel = null; this.schedule(); }
        else this.select([], false);
      }
      else if (e.key === 'w' || e.key === 'W') this.setWall(!this.wall);
      else if (e.key === 'v' || e.key === 'V') this.setTool('arrow');
      else if (e.key === 'h' || e.key === 'H') this.setTool('hand');
      else if (e.key === '+' || e.key === '=') this.zoomStep(1);
      else if (e.key === '-') this.zoomStep(-1);
      else if (e.key === '1' && e.shiftKey) this.fit();
      else if (e.key === 'Enter' && this.sel.size === 1) { const [id] = this.sel; if (this.agentOn(id)) this.deps.open(id); }
    });
    cv.addEventListener('blur', () => { this.space = false; cv.classList.toggle('panning', this.tool === 'hand'); });
    cv.addEventListener('keyup', (e) => { if (e.key === ' ') { this.space = false; cv.classList.toggle('panning', this.tool === 'hand'); } });
    this.tip = new MapTip(this); // the hover tooltip: its own listeners
  }

  // ---- links: set from the map, saved with /v1/links -----------------------------------------

  /** linkTo draws the line of an option drag, in the map's screen pixels. @param {MapPoint} a @param {MapPoint} b */
  linkTo(a, b) {
    for (const [k, v] of [['x1', a.x], ['y1', a.y], ['x2', b.x], ['y2', b.y]]) this.linkLine.setAttribute(k, String(Math.round(v)));
    this.linkSvg.classList.remove('off');
  }

  /** titleOf: an agent's name as the deck shows it, or its id when it is gone. @param {string} id */
  titleOf(id) {
    const a = this.deps.agents().find((x) => x.id === id);
    return a ? a.title || a.folder || id : id;
  }

  /** linkedWith: the agents id is linked with, from the map's lines. @param {string} id @returns {Set<string>} */
  linkedWith(id) {
    const out = new Set();
    for (const [a, b] of this.data.lines || []) { if (a === id) out.add(b); else if (b === id) out.add(a); }
    return out;
  }

  closeMenus() {
    this.menu.hidden = true;
    this.picker.hidden = true;
  }

  /** place puts a menu at p (map screen pixels), inside the map. @param {HTMLElement} box @param {MapPoint} p */
  place(box, p) {
    box.hidden = false;
    const x = Math.max(8, Math.min(p.x, this.cv.clientWidth - box.offsetWidth - 8));
    const y = Math.max(8, Math.min(p.y, this.cv.clientHeight - box.offsetHeight - 8));
    box.style.setProperty('left', `${x}px`);
    box.style.setProperty('top', `${y}px`);
  }

  /** openMenu: a tile's menu, at p. @param {string} id @param {MapPoint} p */
  openMenu(id, p) {
    this.closeMenus();
    if (!this.sel.has(id)) this.select([id], false);
    const item = el('button', { type: 'button', role: 'menuitem', class: 'mapmi', text: 'Link with…',
      title: 'Choose the agents it is linked with', onclick: () => this.openPicker(id, p) });
    this.menu.replaceChildren(el('div', { class: 'mapmh', text: this.titleOf(id) }), item);
    this.place(this.menu, p);
    item.focus({ preventScroll: true });
  }

  /** openPicker: the other agents, with a filter box: choosing one links id with it, or unlinks the
   * two when they are linked already (marked). @param {string} id @param {MapPoint} p */
  openPicker(id, p) {
    this.closeMenus();
    const linked = this.linkedWith(id);
    const filter = el('input', { type: 'text', class: 'mappf', placeholder: 'Find an agent', 'aria-label': 'Find an agent', spellcheck: 'false', autocomplete: 'off' });
    const list = el('div', { class: 'mappl', role: 'listbox' });
    const choose = (to) => { this.closeMenus(); this.cv.focus({ preventScroll: true }); this.saveLinks([{ a: id, b: to, on: !linked.has(to) }]); };
    const others = this.data.nodes.filter((n) => n.id !== id && this.agentOn(n.id)).map((n) => ({ id: n.id, title: this.titleOf(n.id) }))
      .sort((a, b) => a.title.localeCompare(b.title));
    const fill = () => {
      const q = filter.value.trim().toLowerCase();
      const rows = [];
      for (const o of others) {
        if (q && !o.title.toLowerCase().includes(q) && !o.id.includes(q)) continue;
        const on = linked.has(o.id);
        rows.push(el('button', { type: 'button', role: 'option', class: `mappo${on ? ' cur' : ''}`, 'aria-selected': String(on),
          title: on ? 'Linked: choose to unlink' : 'Choose to link', onclick: () => choose(o.id) },
        el('span', { text: o.title }), el('small', { text: o.id })));
      }
      if (!rows.length) rows.push(el('div', { class: 'mappe', text: 'No agent matches' }));
      list.replaceChildren(...rows);
    };
    filter.addEventListener('input', fill);
    filter.addEventListener('keydown', (e) => {
      if (e.key === 'Escape') { e.preventDefault(); this.closeMenus(); this.cv.focus({ preventScroll: true }); }
      else if (e.key === 'Enter') { e.preventDefault(); list.querySelector('.mappo')?.click(); }
      else if (e.key === 'ArrowDown') { e.preventDefault(); list.querySelector('.mappo')?.focus(); }
    });
    list.addEventListener('keydown', (e) => {
      const at = /** @type {HTMLElement} */ (e.target);
      if (e.key === 'Escape') { e.preventDefault(); this.closeMenus(); this.cv.focus({ preventScroll: true }); }
      else if (e.key === 'ArrowDown') { e.preventDefault(); /** @type {HTMLElement} */ (at.nextElementSibling)?.focus(); }
      else if (e.key === 'ArrowUp') { e.preventDefault(); const prev = /** @type {HTMLElement} */ (at.previousElementSibling); if (prev) prev.focus(); else filter.focus(); }
    });
    fill();
    this.picker.replaceChildren(el('div', { class: 'mapmh', text: `${this.titleOf(id)} linked with` }), filter, list);
    this.place(this.picker, p);
    filter.focus({ preventScroll: true });
  }

  /** link links id with to (an option drag), and tells both. @param {string} id @param {string} to */
  link(id, to) {
    if (this.linkedWith(id).has(to)) { this.deps.toast(`${this.titleOf(id)} and ${this.titleOf(to)} are linked already`); return; }
    return this.saveLinks([{ a: id, b: to, on: true }]);
  }

  /** saveLinks saves changes to the links, each with PUT or DELETE /v1/links/{a}/{b}, new links
   * first, so a link that moves is never lost halfway. The map comes back with event: map. Then
   * both agents of each change are told, through the deck's queue (TELL). A message that can't be
   * typed in leaves the change saved, and the toast says who wasn't told. @param {LinkChange[]} changes */
  async saveLinks(changes) {
    const t = (id) => this.titleOf(id);
    const order = [...changes.filter((c) => c.on), ...changes.filter((c) => !c.on)];
    /** @type {LinkChange[]} */
    const done = [];
    for (const ch of order) {
      try {
        await this.deps.api(ch.on ? 'PUT' : 'DELETE', `/v1/links/${encodeURIComponent(ch.a)}/${encodeURIComponent(ch.b)}`);
        done.push(ch);
      } catch (e) {
        const what = ch.on ? `link ${t(ch.a)} with ${t(ch.b)}` : `unlink ${t(ch.a)} and ${t(ch.b)}`;
        this.deps.toast(`Couldn't ${what}: ${e.message || e}`, true);
        if (done.length) this.deps.reload();
        return;
      }
    }
    const name = (id) => TELL.name(t(id), id);
    /** @type {LinkNote[]} */
    const notes = done.flatMap((ch) => (ch.on
      ? [{ to: ch.a, text: TELL.linked(name(ch.b)) }, { to: ch.b, text: TELL.linked(name(ch.a)) }]
      : [{ to: ch.a, text: TELL.unlinked(name(ch.b)) }, { to: ch.b, text: TELL.unlinked(name(ch.a)) }]));
    const on = changes.find((c) => c.on), off = changes.find((c) => !c.on);
    let msg = !on ? `${t(off.a)} and ${t(off.b)} are no longer linked`
      : `${t(on.a)} linked with ${t(on.b)}${off ? ` instead of ${t([off.a, off.b].find((x) => x !== on.a) || off.b)}` : ''}`;
    const missed = await this.tell(notes);
    if (missed.ids.length) {
      const names = missed.ids.map((id) => t(id)).join(' and ');
      msg += `. ${names} ${missed.ids.length > 1 ? "weren't" : "wasn't"} told: ${missed.why}`;
    }
    this.deps.toast(msg, missed.ids.length > 0);
    this.deps.reload();
  }

  /** tell queues each message for its agent (POST /v1/agents/{id}/prompt, mode queue).
   * @param {LinkNote[]} notes @returns {Promise<LinkMissed>} */
  async tell(notes) {
    const res = await Promise.allSettled(notes.map((n) => this.deps.api('POST', `/v1/agents/${encodeURIComponent(n.to)}/prompt`, { text: n.text, mode: 'queue' })));
    const ids = [];
    let why = '';
    res.forEach((r, i) => {
      if (r.status !== 'rejected') return;
      if (!ids.includes(notes[i].to)) ids.push(notes[i].to);
      why = why || r.reason?.message || String(r.reason);
    });
    return { ids, why };
  }

  // ---- editing links on the map (the design) --------------------------------------------------

  /** linkAt: the link's line within LINK.hit screen pixels of a map point, the nearest.
   * @param {MapPoint} q @returns {LinkRef|null} */
  linkAt(q) {
    let best = null, bd = LINK.hit / this.s;
    for (const p of this.pipes || []) {
      if (p.traffic) continue;
      const d = pipeDist(p, q);
      if (d <= bd) { bd = d; best = p; }
    }
    return best ? { a: best.a, b: best.b } : null;
  }

  /** linkPipe: the pipe drawn for a link now. @param {LinkRef|null} r @returns {MapPipe|null} */
  linkPipe(r) {
    return (r && (this.pipes || []).find((p) => !p.traffic && sameLink(p, r))) || null;
  }

  /** badTargets: the agents a line from src can't be dropped on: itself, gone agents, and the ones
   * it is linked with already. @param {string} src @returns {Set<string>} */
  badTargets(src) {
    const bad = new Set([src, ...this.linkedWith(src)]);
    for (const n of this.data.nodes) if (n.gone || !this.agentOn(n.id)) bad.add(n.id);
    return bad;
  }

  /** beginWire starts drawing a line. @param {LinkWire} d */
  beginWire(d) {
    this.drag = d;
    this.lkHover = null;
    this.cv.classList.remove('lkhov');
    this.cv.classList.add('wiring');
    this.render();
  }

  /** endWire: the line was let go: over a valid agent the link is
   * saved at once (moving an end: the old link goes, the new one takes its place); anywhere else it
   * goes. @param {LinkWire} d */
  endWire(d) {
    this.drag = null;
    this.cv.classList.remove('wiring');
    if (d.over) {
      /** @type {LinkChange[]} */
      const changes = [{ a: d.src, b: d.over, on: true }];
      if (d.old) changes.push({ a: d.old.a, b: d.old.b, on: false });
      this.lkSel = null;
      this.saveLinks(changes);
    }
    this.render();
    if (this.pending) { const m = this.pending; this.pending = null; this.setData(m); }
  }

  cancelWire() {
    const d = /** @type {LinkWire} */ (this.drag);
    d.over = '';
    this.endWire(d);
  }

  /** stopEditing drops every line edit in progress (the wall came on). */
  stopEditing() {
    if (this.drag?.kind === 'wire') this.cancelWire();
    this.lkSel = null;
    this.lkHover = null;
    this.cv.classList.remove('lkhov');
  }

  /** startRetarget: drag one end of the selected line to another agent: the other end stays, and is
   * linked with the agent it is dropped on instead. @param {string} end "a" or "b", the end that moves
   */
  startRetarget(end) {
    const p = this.linkPipe(this.lkSel);
    if (!p || this.wall) return;
    const r = { a: p.a, b: p.b }; // the ends as drawn: a at the line's start
    const first = p.pts[0], last = p.pts[p.pts.length - 1];
    const src = end === 'a' ? r.b : r.a;
    const from = end === 'a' ? last : first;
    this.beginWire({ kind: 'wire', src, side: end === 'a' ? 't' : 'b', from, at: end === 'a' ? first : last, over: '', hot: '', bad: this.badTargets(src), old: r, end });
  }

  /** unlink deletes the selected link, and tells both agents. */
  unlink() {
    const r = this.lkSel;
    if (!r) return;
    this.lkSel = null;
    this.schedule();
    this.saveLinks([{ a: r.a, b: r.b, on: false }]);
    this.cv.focus({ preventScroll: true });
  }

  /** markWire puts each tile in its part of the line being drawn: the start (and the end being
   * moved), a valid agent (small dots), the one under the pointer (orange edge and dot), or one it
   * can't go to (half chroma and the no badge). */
  markWire() {
    const d = this.drag?.kind === 'wire' ? /** @type {LinkWire} */ (this.drag) : null;
    const moving = d?.old ? (d.end === 'a' ? d.old.a : d.old.b) : '';
    for (const [id, box] of this.nodes) {
      const src = !!d && (id === d.src || id === moving);
      box.classList.toggle('lksrc', src);
      box.classList.toggle('lkhot', !!d && id === d.over);
      box.classList.toggle('lkno', !!d && !src && d.bad.has(id));
      box.classList.toggle('lkok', !!d && !src && !d.bad.has(id) && id !== d.over);
      const hot = !d ? '' : id === d.over ? d.hot : id === d.src && !d.old ? d.lit || d.side : '';
      if (hot) box.dataset.hot = hot; else delete box.dataset.hot;
    }
  }

  /** snapPipe: the line two agents would get if linked, routed by the map's own pipe layout (from
   * the tile higher on the map, as every line), laid with the lines already there, in the server's
   * order (linkedLines), so it is the line the link gets. @param {string} x @param {string} y
   * @param {Map<string, MapNode>} at @returns {MapPipe|null} */
  snapPipe(x, y, at) {
    const u = at.get(x), v = at.get(y);
    if (!u || !v) return null;
    const old = this.drag?.kind === 'wire' ? this.drag.old : null; // a line being moved: it goes
    const lines = linkedLines(this.data.lines, x, y, old);
    const key = `${x}>${y}:` + JSON.stringify(lines) + [...at.values()].map((n) => `${n.id}:${n.x}:${n.y}`).join(',');
    if (this.snapMemo.key !== key) {
      this.snapMemo = { key, pipe: this.router.layPipes(lines, at, this.groups).find((p) => sameLink(p, { a: x, b: y })) || null };
    }
    return this.snapMemo.pipe;
  }

  /** drawLinks: the hovered line, the selected one, a moved line's ghost, and the line being drawn. @param {CanvasRenderingContext2D} c @param {Map<string, MapNode>} at */
  drawLinks(c, at) {
    const s = this.s;
    const d = this.drag?.kind === 'wire' ? /** @type {LinkWire} */ (this.drag) : null;
    const hov = !sameLink(this.lkHover, this.lkSel) && this.linkPipe(this.lkHover);
    if (hov) {
      strokeLink(c, hov, s, LINK.halo, LINK.haloW, undefined, 'round');
      strokeLink(c, hov, s, LINK.hover, LINK.w);
    }
    const ghost = this.linkPipe(d?.old);
    if (ghost) strokeLink(c, ghost, s, LINK.ghost, LINK.ghostW, LINK.ghostDash);
    const sel = !ghost && this.linkPipe(this.lkSel);
    if (sel) strokeLink(c, sel, s, LINK.sel, LINK.w);
    let line = null;
    if (d) {
      if (d.over) line = this.snapPipe(d.src, d.over, at);
      if (!line) line = freeRoute(d.from, d.side, d.at);
    }
    if (line) strokeLink(c, line, s, LINK.sel, LINK.w, LINK.dash);
  }

  /** placeLinkUi puts the selected line's handles and action bar where the camera has them now. */
  placeLinkUi() {
    if (this.lkSel && !this.linkPipe(this.lkSel)) this.lkSel = null; // the line is gone
    const d = this.drag?.kind === 'wire' ? /** @type {LinkWire} */ (this.drag) : null;
    const scr = (q) => ({ x: q.x * this.s + this.tx, y: q.y * this.s + this.ty });
    const put = (box, q) => { box.style.setProperty('left', `${Math.round(q.x)}px`); box.style.setProperty('top', `${Math.round(q.y)}px`); };
    const sel = this.linkPipe(d?.old || this.lkSel);
    const first = sel?.pts[0], last = sel?.pts[sel.pts.length - 1];
    // While an end is dragged only the other end keeps its handle.
    this.lkA.hidden = !sel || this.wall || (!!d && d.end === 'a');
    this.lkB.hidden = !sel || this.wall || (!!d && d.end === 'b');
    if (!this.lkA.hidden) put(this.lkA, scr(first));
    if (!this.lkB.hidden) put(this.lkB, scr(last));
    this.lkBar.hidden = !sel || !!d || this.wall;
    if (!this.lkBar.hidden) {
      // Over the line's longest run across (the design: centred on it, its bottom 14 px above).
      let run = null, best = -1;
      for (let i = 1; i < sel.pts.length; i++) {
        const u = sel.pts[i - 1], v = sel.pts[i];
        if (Math.abs(u.y - v.y) < 0.5 && Math.abs(u.x - v.x) > best) { best = Math.abs(u.x - v.x); run = { x: (u.x + v.x) / 2, y: u.y }; }
      }
      const q = scr(run || { x: (first.x + last.x) / 2, y: (first.y + last.y) / 2 });
      const w = this.lkBar.offsetWidth, h = this.lkBar.offsetHeight;
      put(this.lkBar, { x: Math.max(8, Math.min(q.x - w / 2, this.cv.clientWidth - w - 8)), y: Math.max(8, Math.min(q.y - h - 14, this.cv.clientHeight - h - 8)) });
    }
  }

  /** @param {string} id */
  agentOn(id) { return this.deps.agents().some((a) => a.id === id); }

  // drop saves a move once, when the drag ends: only the nodes that moved. They stay where they were
  // dropped (the drag design, option 2), on the grid; if that spot is taken by another tile or its tag,
  // they go to the nearest free one (freeSpot), so a tile never lands on another.
  /** @param {Set<string>} ids @param {MapPoint} d */
  async drop(ids, d) {
    d = freeSpot(this.data.nodes.filter((n) => ids.has(n.id)), this.data.nodes.filter((n) => !ids.has(n.id)), d);
    const nodes = {};
    for (const n of this.data.nodes) {
      if (!ids.has(n.id)) continue;
      n.x = Math.round(n.x + d.x); n.y = Math.round(n.y + d.y);
      nodes[n.id] = { x: n.x, y: n.y };
    }
    this.held = { at: Date.now(), spots: { ...nodes } };
    this.render();
    try {
      await this.deps.api('PUT', '/v1/map/positions', { nodes });
    } catch (e) {
      this.held = null;
      this.deps.toast(`The move wasn't saved: ${e.message}`, true);
    }
  }
}

const svgI = (d) => `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${d}</svg>`;
const ICON = {
  arrow: svgI('<path d="M6 3.5l12 7.5-5.2 1.3 3.2 6.2-2.4 1.2-3.2-6.2L6 17z" fill="currentColor" stroke="none"/>'),
  hand: svgI('<path d="M8 12V6.5a1.5 1.5 0 0 1 3 0V11M11 10.5V5a1.5 1.5 0 0 1 3 0v5.5M14 10.5V6.5a1.5 1.5 0 0 1 3 0V14a6 6 0 0 1-6 6h-.5a6 6 0 0 1-4.6-2.2L4 15.5a1.6 1.6 0 0 1 2.3-2.2L8 15"/>'),
  fit: svgI('<path d="M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5"/>'),
  stuck: svgI('<circle cx="12" cy="12" r="8"/><path d="M12 7.5V12l3 2"/>'),
  error: svgI('<rect x="5" y="5" width="14" height="14" stroke-width="2.4"/>'),
  arrangeAll: svgI('<rect x="3.5" y="3.5" width="7" height="7"/><rect x="13.5" y="3.5" width="7" height="7"/><rect x="3.5" y="13.5" width="7" height="7"/><path d="M13.5 17a3.5 3.5 0 1 0 1-2.5M13.5 12.5v2.5h2.5"/>'),
  arrange: svgI('<rect x="3.5" y="3.5" width="7" height="7"/><rect x="13.5" y="3.5" width="7" height="7"/><rect x="3.5" y="13.5" width="7" height="7"/><rect x="13.5" y="13.5" width="7" height="7"/>'),
  wall: svgI('<rect x="3" y="4.5" width="18" height="12" rx="1"/><path d="M8.5 20h7M12 16.5V20"/>'),
  light: svgI('<circle cx="12" cy="12" r="4"/><path d="M12 3v2M12 19v2M3 12h2M19 12h2M5.6 5.6l1.4 1.4M17 17l1.4 1.4M5.6 18.4 7 17M17 7l1.4-1.4"/>'),
  help: svgI('<circle cx="12" cy="12" r="9"/><path d="M9.6 9.3a2.5 2.5 0 0 1 4.8.9c0 1.7-2.4 2.1-2.4 3.6M12 17h.01"/>'),
  minus: svgI('<path d="M6 12h12"/>'),
  plus: svgI('<path d="M6 12h12M12 6v12"/>'),
};
