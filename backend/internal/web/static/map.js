// The agent map (Deck > Map): every agent as its deck tile on one layer that
// a single CSS transform pans and zooms, and one canvas underneath for the
// lines. Positions come from GET /v1/map and go back, once a drag ends, to
// PUT /v1/map/views/{name}. Dragging never changes a hierarchy line: those
// come from the team file only. Nothing is drawn while nothing changes.

/**
 * The view a map opens at (GET /v1/map "view").
 * @typedef {Object} MapViewInfo
 * @property {string} name
 * @property {number} zoom
 * @property {number} arranged the arrangement the positions follow, sent back with a saved zoom
 * @property {MapPoint} center
 */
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
 * One agent on the map (GET /v1/map "nodes").
 * @typedef {Object} MapNode
 * @property {string} id
 * @property {number} x
 * @property {number} y
 * @property {string} parent
 * @property {string} role
 * @property {boolean} orphan
 * @property {boolean} stuck
 * @property {boolean} [gone]
 * @property {boolean} [defaultParent]  its parent is the top agent by default: the team file doesn't name it
 */
/**
 * GET /v1/map's body (groups and problems are read by the server's other readers).
 * @typedef {Object} MapData
 * @property {MapViewInfo} view
 * @property {MapNode[]} nodes
 * @property {string[][]} lines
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

const T = 120; // a tile, in map units
// The map's grid: a fifth of a tile. The background's dots sit on it, and a dragged tile lands on it.
const GRID = T / 5;
const R0 = GRID / 2; // a pipe's corner
const CHIP_ZOOM = 0.4; // below this zoom, tiles turn into name chips (when CHIPS is on)
/** Far-zoom chips and dots. Off: full tile cards at every zoom. One switch, so chips can come back. */
const CHIPS = false;
const PIPE = 'rgba(255, 255, 255, 0.12)'; // the website's pipe: the site's neutral grey
const PIPE_LIGHT = 'rgba(10, 10, 10, 0.22)'; // the light wall's pipe
// A pipe to a parent by default: faint enough that 70 of them on their shared route don't read as a wall.
const PIPE_FAINT = 'rgba(255, 255, 255, 0.045)';
const PIPE_FAINT_LIGHT = 'rgba(10, 10, 10, 0.08)';
const LINE_PX = 1.5; // a pipe's width on screen
const MIN_ZOOM = 0.125; // the server's floor (teams.MaxZoom 8)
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
/** @type {Object<string, (n: MapNode, a?: DeckAgent) => boolean>} */
const FILTERS = {
  stuck: (n) => n.stuck,
  error: (n, a) => a?.status === 'error',
  orphan: (n) => n.orphan,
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

// tagOf: the tag above an agent's tile: its deck project's name. With no
// project: its team's name (from the team file), or, on a deck with no projects set up at all,
// its folder's name. The colour comes from the name (tagColor). The top agent has none.
/** @param {DeckAgent} [a] @param {TeamTags} [teams] @param {boolean} [projects] the deck has projects
 * @returns {string[]} the name, then its colour */
function tagOf(a, teams, projects = false) {
  if (!a || a.id === teams?.root) return ['', ''];
  if (a.project?.name) return [a.project.name, tagColor(a.project.name)];
  const folder = projects ? '' : a.folder || String(a.cwd || '').replace(/[/\\]+$/, '').split(/[/\\]/).pop();
  const name = teams?.of.get(a.id) || folder || '';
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

/**
 * TeamTags: the team file as the tags need it.
 * @typedef {Object} TeamTags
 * @property {string} root  the top agent's id
 * @property {Map<string, string>} of  agent id -> its team's name (leads and members)
 */

/**
 * TeamFileBody: the team file, GET and PUT /v1/teams (docs/protocol.md).
 * @typedef {Object} TeamFileBody
 * @property {number} [version]
 * @property {string} [root]
 * @property {TeamEntry[]} [teams]
 * @property {Object<string, string>} [reportsTo]  agent id -> the id it reports to, set by hand
 */

/**
 * TeamEntry: one team of the team file.
 * @typedef {Object} TeamEntry
 * @property {string} name
 * @property {string} [project]
 * @property {string} lead
 * @property {string[]} [members]
 */

/** teamTags reads the team file's names for the tags. @param {TeamFileBody} f @returns {TeamTags} */
function teamTags(f) {
  const of = new Map();
  for (const t of f?.teams || []) for (const id of [t.lead, ...(t.members || [])]) if (id && !of.has(id)) of.set(id, t.name);
  return { root: f?.root || '', of };
}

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
 * @property {boolean} [faint]  to a parent by default: drawn faint
 * @property {PipePath} [path]  how it is drawn (pipePath), built once
 */

const TAG_H = 26; // the project tag above a tile, and a little air

/** mkPipe: a pipe through pts, with repeated and straight-through points dropped and a round
 * corner at every turn. @param {string} a @param {string} b @param {MapPoint[]} pts
 * @param {number[]} [radii] the radius at each inner point of pts (R0 when left out) @returns {MapPipe} */
function mkPipe(a, b, pts, radii = []) {
  const at = pts.map((p, i) => i).filter((i) => i === 0 || Math.hypot(pts[i].x - pts[i - 1].x, pts[i].y - pts[i - 1].y) > 0.5);
  const keep = at.filter((j, k) => {
    if (k === 0 || k === at.length - 1) return true;
    const s = pts[at[k - 1]], p = pts[j], e = pts[at[k + 1]];
    return Math.abs((p.x - s.x) * (e.y - p.y) - (p.y - s.y) * (e.x - p.x)) > 0.5; // not on the line through its neighbours
  });
  return { pts: keep.map((i) => pts[i]), radii: keep.slice(1, -1).map((i) => radii[i - 1] ?? R0), a, b };
}

/**
 * The map's router: it lays out a pipe for every lead and report pair. The map reaches its routing
 * only through this: drawing (hierarchyPipes). pipeRouter, below, is the one implementation
 * today; an ELK-based router would be a second implementation of this same typedef.
 * @typedef {Object} Router
 * @property {(lines: string[][], at: Map<string, MapNode>, dflt: Set<string>) => MapPipe[]} layPipes
 *   one pipe for every [lead, report] in lines, each with its a, b and path, given where the tiles
 *   are (at) and which reports' leads are theirs by default (dflt, drawn faint)
 */

// hierarchyPipes: one pipe for every lead and report pair, from the map's router.
/**
 * The last pipes hierarchyPipes laid out, and what they were laid out for: the map draws a frame
 * at a time, and the pipes only change when the lines, the tiles or the router do.
 * @typedef {Object} HierMemo
 * @property {string} key
 * @property {Router|null} router
 * @property {MapPipe[]} pipes
 */
/** @type {HierMemo} */
const hierMemo = { key: '', router: null, pipes: [] };

/** @param {MapData} m @param {Map<string, MapNode>} at @param {Router} router @returns {MapPipe[]} */
function hierarchyPipes(m, at, router) {
  const dflt = new Set(m.nodes.filter((n) => n.defaultParent).map((n) => n.id));
  const key = JSON.stringify(m.lines) + [...dflt].join(',') + [...at.values()].map((n) => `${n.id}:${n.x}:${n.y}`).join(',');
  if (hierMemo.key === key && hierMemo.router === router) return hierMemo.pipes;
  hierMemo.key = key;
  hierMemo.router = router;
  hierMemo.pipes = router.layPipes(m.lines, at, dflt);
  return hierMemo.pipes;
}

/** layPipes lays out the pipes of these lines, plainly: each from its lead's bottom middle down to
 * halfway to its report, across, and down into the report's top. A report that isn't below its
 * lead gets a straight line between the two tiles' middles. @param {string[][]} lines [lead, report]
 * @param {Map<string, MapNode>} at @param {Set<string>} dflt the reports whose lead is theirs by
 * default (drawn faint) @returns {MapPipe[]} */
function layPipes(lines, at, dflt) {
  const out = [];
  for (const [p, c] of lines) {
    const pn = at.get(p), cn = at.get(c);
    if (!pn || !cn || p === c) continue;
    const px = pn.x + T / 2, pb = pn.y + T, cx = cn.x + T / 2, top = cn.y - TAG_H;
    const mid = (pb + top) / 2;
    const pts = top > pb ? [{ x: px, y: pb }, { x: px, y: mid }, { x: cx, y: mid }, { x: cx, y: cn.y }]
      : [{ x: px, y: pn.y + T / 2 }, { x: cx, y: cn.y + T / 2 }];
    const pipe = mkPipe(p, c, pts);
    if (dflt.has(c)) pipe.faint = true;
    out.push(pipe);
  }
  return out;
}

/** The map's router (see Router): one plain line for every lead and report. @type {Router} */
const pipeRouter = { layPipes };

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
 * A pipe as drawn, from its a to its b.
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

// ---- the map ----------------------------------------------------------------------------------

export class AgentMap {
  /** @param {HTMLElement} root @param {MapDeps} deps */
  constructor(root, deps) {
    this.deps = deps;
    /** @type {MapData} */
    this.data = { view: { name: 'Desk', zoom: 1, center: { x: 0, y: 0 } }, nodes: [], lines: [] };
    this.s = 1; this.tx = 0; this.ty = 0; // the transform: screen = map * s + t
    /** @type {MapCamera} the camera the canvas was last drawn at */
    this.drawn = { s: 1, tx: 0, ty: 0 };
    this.moving = false; // a wheel gesture is on: frames only move the layers
    this.lit = ''; // the tile under the pointer: its faint pipes are drawn in the pipe colour
    /** @type {Router} how the map lays out its pipes: every pipe it draws or previews comes from here */
    this.router = pipeRouter;
    this.fitted = false;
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
      filt('stuck', 'Show stuck agents', ICON.stuck), filt('error', 'Show agents in error', ICON.error), filt('orphan', 'Show orphans', ICON.orphan),
      el('span', { class: 'mapsep' }),
      this.wallBtn = btn('Wall: full screen, for a screen on the wall (Esc leaves)', ICON.wall, () => this.setWall(!this.wall)));
    this.wallBtn.setAttribute('aria-pressed', 'false');
    this.lightBtn = btn('Light wall', ICON.light, () => this.setLight(!this.light));
    this.lightBtn.classList.add('maplight');
    tools.append(this.lightBtn);
    const zoom = el('div', { class: 'mapbar mapzoom', role: 'toolbar', 'aria-label': 'Zoom' },
      btn('Zoom out', ICON.minus, () => this.zoomStep(-1)), this.pct, btn('Zoom in', ICON.plus, () => this.zoomStep(1)),
      el('span', { class: 'mapsep' }), btn('Fit every agent', ICON.fit, () => this.fit()));
    this.cv.append(this.canvas, this.world, tools, zoom, this.hint);
    root.replaceChildren(this.cv);
    halfVars(this.cv);
    this.setTool('arrow');
    this.wire();
    new ResizeObserver(() => { if (this.autoFit && this.data?.nodes.length) this.fit(); else this.schedule(); }).observe(this.cv);
  }

  /** @param {MapData} m */
  setData(m) {
    if (!m || !Array.isArray(m.nodes)) return;
    // Team names for the tags: read again with each map (the team file changes rarely; this is one small GET).
    this.deps.api('GET', '/v1/teams').then((f) => {
      const t = teamTags(f);
      const key = JSON.stringify([t.root, [...t.of]]);
      if (key !== this.teamsKey) { this.teamsKey = key; this.teams = t; this.render(); }
    }).catch(() => {});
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
    if (!this.fitted && m.nodes.length) {
      this.fitted = true;
      if (m.view?.zoom && (m.view.center.x || m.view.center.y || m.view.zoom !== 1)) this.center(m.view.center, m.view.zoom); else this.fit();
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
        this.nodes.set(n.id, box);
        this.world.append(box);
      }
      this.fill(box, n, agents.get(n.id));
      const q = at.get(n.id);
      // A tile the server moved (a new lead) glides to its new spot; nothing else does.
      const was = this.placed.get(n.id);
      if (was && (was.x !== n.x || was.y !== n.y) && !this.drag) this.glide(box);
      this.placed.set(n.id, { x: n.x, y: n.y });
      box.style.transform = `translate(${q.x}px, ${q.y}px)`;
    }
    for (const [id, box] of this.nodes) {
      if (!seen.has(id)) { box.remove(); this.nodes.delete(id); this.sel.delete(id); this.looks.delete(id); this.placed.delete(id); }
    }
    this.hint.hidden = this.deps.hasProjects() || !this.data.nodes.length;
    const known = new Set(this.data.nodes.map((n) => n.id));
    if ([...agents.keys()].some((id) => !known.has(id))) this.deps.reload();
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
    let look = n.gone || !a ? 'gone' : lookOf(a);
    if (look === 'vivid' && this.filters.size && ![...this.filters].some((f) => FILTERS[f](n, a))) look = 'half';
    this.looks.set(n.id, look);
    const [tagName, tagColor] = tagOf(a, this.teams, this.deps.hasProjects());
    const tagsel = !!tagName && tagName === this.selTag;
    const sig = [look, tagName, tagColor, n.stuck, n.orphan, a?.status, !!n.gone, this.sel.has(n.id), tagsel].join('|');
    if (a) { // the tile updates itself in place (its critter keeps moving)
      const t = this.deps.tile(a, look);
      if (t.parentNode !== box) box.prepend(t);
    }
    if (box.dataset.sig === sig) return;
    box.dataset.sig = sig;
    box.className = `mnode ${look}${a?.status === 'error' ? ' err' : ''}${this.sel.has(n.id) ? ' sel' : ''}${tagsel ? ' tagsel' : ''}${this.drag?.moving?.has(n.id) ? ' lift' : ''}`;
    box.dataset.tag = tagName || '';
    box.querySelectorAll(':scope > .mk, :scope > .ptag, :scope > .orph, :scope > .ghostnd, :scope > .chipv').forEach((x) => x.remove());
    if (!a) box.querySelector(':scope > .tile')?.remove();
    if (!a) box.append(el('div', { class: 'ghostnd', text: 'gone', title: `${n.id}: in the team file, not on the deck` }));
    if (n.stuck) box.append(el('span', { class: 'mk', title: 'Stuck: no change for a while', html: CLOCK }));
    if (n.orphan) box.append(el('span', { class: 'orph', title: 'Orphan: the lead the team file names for it is gone' }, el('i'), el('b', { text: '?' })));
    if (tagName) box.append(el('span', { class: 'ptag', text: tagName, vars: { '--gc': look === 'half' ? dim(tagColor) : tagColor } }));
    // The chip, for far zoom: status colour, title.
    const chipCol = look === 'half' ? dim('#FF4D00') : look === 'gone' ? '#7A776F' : a?.status === 'error' ? '#F2766B' : '#FF4D00';
    box.append(el('div', { class: `chipv${a?.status === 'waiting' ? ' wait' : ''}${a && a.status === 'idle' && a.unseen ? ' check' : ''}`, vars: { '--c': chipCol } },
      el('i'), el('span', { text: a ? a.title || a.folder || 'agent' : n.id })));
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
    this.world.classList.toggle('lod1', CHIPS && this.s < CHIP_ZOOM && this.s >= 0.25); // chips below 40%, only with CHIPS on
    this.world.classList.toggle('lod2', CHIPS && this.s < 0.25);
    this.pct.textContent = `${Math.round(this.s * 100)}%`;
    this.drawn = { s: this.s, tx: this.tx, ty: this.ty };
    this.canvas.style.removeProperty('transform');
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
    const hier = hierarchyPipes(this.data, at, this.router);
    const half = (id) => this.looks.get(id) === 'half';
    this.pipes = hier;
    // Faint pipes go into one path stroked once, and the hovered tile's into another in the pipe
    // colour: where they overlap, it is one line, never the sum of them.
    const faint = new Path2D(), lit = new Path2D();
    const isLit = (p) => this.lit && (p.a === this.lit || p.b === this.lit);
    for (const p of this.pipes) if (p.faint) tracePipe(isLit(p) ? lit : faint, p);
    c.strokeStyle = this.light ? PIPE_FAINT_LIGHT : PIPE_FAINT;
    c.stroke(faint);
    c.strokeStyle = pipeColor(false, this.light);
    c.stroke(lit);
    for (const p of this.pipes) {
      if (p.faint) continue;
      c.strokeStyle = pipeColor(half(p.a) && half(p.b), this.light);
      strokePipe(c, p);
    }
  }

  // follow: a frame during a wheel gesture. The canvas keeps its last frame and moves with the
  // camera by a CSS transform; the tiles keep their level of detail.
  // Everything is drawn again for the new zoom once the gesture settles.
  follow() {
    const k = this.s / this.drawn.s;
    const t = `translate(${this.tx - this.drawn.tx * k}px, ${this.ty - this.drawn.ty * k}px) scale(${k})`;
    this.canvas.style.setProperty('transform', t);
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
   * watches: no selecting or moving, frames at 1x. @param {boolean} on */
  setWall(on) {
    if (on === !!this.wall) return;
    this.wall = on;
    this.cv.classList.toggle('wall', on);
    this.wallBtn.classList.toggle('on', on);
    this.wallBtn.setAttribute('aria-pressed', String(on));
    this.select([], false);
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

  // saveView keeps where the map is looking, a moment after it stops moving.
  saveView() {
    this.autoFit = false; // someone moved it: from now on the map stays where they put it
    if (this.wall) return; // the wall fits itself; its view isn't the map's saved one
    clearTimeout(this.viewTimer);
    this.viewTimer = setTimeout(() => {
      const c = { x: (this.cv.clientWidth / 2 - this.tx) / this.s, y: (this.cv.clientHeight / 2 - this.ty) / this.s };
      this.deps.api('PUT', `/v1/map/views/${encodeURIComponent(this.data.view.name)}`, { zoom: this.s, center: c, arranged: this.data.view.arranged }).catch(() => {});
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
    document.addEventListener('fullscreenchange', () => { if (this.wall && document.fullscreenElement !== cv) this.setWall(false); });
    // The wheel, as in Figma: ctrl or cmd and the wheel zoom at the pointer (a trackpad pinch
    // arrives as a ctrl wheel); a plain wheel or a two-finger scroll pans, shift and a mouse wheel
    // pan sideways.
    cv.addEventListener('wheel', (e) => {
      e.preventDefault();
      const unit = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? cv.clientHeight : 1; // lines, pages, pixels
      const dx = e.deltaX * unit, dy = e.deltaY * unit;
      if (e.ctrlKey || e.metaKey) {
        const p = local(e);
        this.anchor(this.s * Math.exp(Math.max(-WHEEL_STEP, Math.min(WHEEL_STEP, -dy * WHEEL_K))), p.x, p.y);
      } else if (e.shiftKey && !dx) this.tx -= dy;
      else { this.tx -= dx; this.ty -= dy; }
      this.wheelMoved();
    }, { passive: false });
    cv.addEventListener('pointerdown', (e) => {
      if (e.button !== 0 && e.button !== 1) return;
      if (e.target.closest('.mapbar, .maphint')) return;
      const p = local(e);
      const node = e.target.closest('.mnode');
      e.preventDefault();
      cv.focus({ preventScroll: true, focusVisible: false });
      cv.setPointerCapture(e.pointerId);
      if (e.button === 1 || this.tool === 'hand' || this.space || this.wall) {
        this.drag = { kind: 'pan', from: p, t: { x: this.tx, y: this.ty } };
      } else if (node) {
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
      } else if (!e.shiftKey) this.select([], false);
    });
    cv.addEventListener('pointermove', (e) => {
      const d = this.drag;
      if (!d) return;
      const p = local(e);
      if (d.kind === 'pan') {
        this.tx = d.t.x + p.x - d.from.x; this.ty = d.t.y + p.y - d.from.y;
        this.schedule();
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
      }
    });
    const end = () => {
      const d = this.drag;
      if (!d) return;
      this.drag = null;
      cv.classList.remove('tagdrag');
      if (d.kind === 'pan') this.saveView();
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
    // Hovering a tile lights its faint pipes (a parent by default), the top agent's all of them.
    const hover = (e) => {
      const id = e.type === 'pointerout' ? '' : e.target.closest('.mnode')?.dataset.id || '';
      if (id === this.lit) return;
      this.lit = id;
      if (this.pipes?.some((p) => p.faint)) this.schedule();
    };
    cv.addEventListener('pointerover', hover);
    cv.addEventListener('pointerout', hover);
    cv.addEventListener('keydown', (e) => {
      if (e.target !== cv) return; // keys on the map's own buttons and panels are theirs
      if (e.key === ' ') { this.space = true; cv.classList.add('panning'); e.preventDefault(); }
      else if (e.key === 'Escape') {
        if (this.wall) this.setWall(false);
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
  }

  /** @param {string} id */
  agentOn(id) { return this.deps.agents().some((a) => a.id === id); }

  // drop saves a move once, when the drag ends: only the nodes that moved. They stay where they were
  // dropped, on the grid.
  /** @param {Set<string>} ids @param {MapPoint} d */
  async drop(ids, d) {
    const nodes = {};
    for (const n of this.data.nodes) {
      if (!ids.has(n.id)) continue;
      n.x = Math.round(n.x + d.x); n.y = Math.round(n.y + d.y);
      nodes[n.id] = { x: n.x, y: n.y };
    }
    this.held = { at: Date.now(), spots: { ...nodes } };
    this.render();
    try {
      await this.deps.api('PUT', `/v1/map/views/${encodeURIComponent(this.data.view.name)}`, { nodes });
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
  orphan: svgI('<circle cx="12" cy="12" r="8.5"/><path d="M9.8 9.6a2.3 2.3 0 0 1 4.4.8c0 1.5-2.2 1.9-2.2 3.3M12 16.6h.01"/>'),
  wall: svgI('<rect x="3" y="4.5" width="18" height="12" rx="1"/><path d="M8.5 20h7M12 16.5V20"/>'),
  light: svgI('<circle cx="12" cy="12" r="4"/><path d="M12 3v2M12 19v2M3 12h2M19 12h2M5.6 5.6l1.4 1.4M17 17l1.4 1.4M5.6 18.4 7 17M17 7l1.4-1.4"/>'),
  minus: svgI('<path d="M6 12h12"/>'),
  plus: svgI('<path d="M6 12h12M12 6v12"/>'),
};
