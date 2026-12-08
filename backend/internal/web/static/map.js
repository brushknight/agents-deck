// The agent map (Deck > Map): every agent as its deck tile on one layer that
// a single CSS transform pans and zooms, and one canvas underneath for the
// lines. Positions come from GET /v1/map and go back, once a drag ends, to
// PUT /v1/map/positions. Dragging never changes a link: there is one line per
// link between two agents, from the tile higher on the map. Nothing is drawn while
// nothing changes.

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

const T = 120; // a tile, in map units
// The map's grid: a fifth of a tile. The background's dots sit on it, and a dragged tile lands on it.
const GRID = T / 5;
// The pipes run on half the grid: every lane, bundle and corner the
// router lays out is set from these two.
const GAP = GRID / 2; // between bundled pipes: a bundle's lanes land on 12 points
const R0 = GRID / 2; // a pipe's corner; nested corners grow by GAP (12, 24, 36), so they stay concentric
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

/** freeX: the x nearest want where a vertical run from y0 to y1 crosses no tile (or its tag),
 * keeping pad from tile edges. @param {Map<string, MapNode>} at @param {number} y0 @param {number} y1

// ---- the router: one grid, A* ----------------------------------------------------------------
//
// Every line is found on one grid of GAP (12) points over the map, by A*. Tiles and their project
// tags are walls, with a margin of GAP round them, so no line runs under a tile or along its edge.
// A line leaves its tile at a port: a point on the tile's edge, GAP apart, never a corner, and
// each port takes one line. It runs out straight, then along the grid, and into a port of the
// other tile. What a line pays: its length; a turn (TURN), so lines keep few corners; a point near
// a wall (NEAR), so a line keeps to the middle of a gap; a run along another line (SHARE), unless
// the two share an agent (then it is cheap, and same-colour lines are stroked as one path, so a
// tile's lines read as a tree); a crossing (CROSS). Lines go shortest first, so the short ones
// get the straight ports.

/**
 * Where a line can leave a tile: the point on its edge, the free grid point out from it, and the
 * way out (0 down, 1 up, 2 right, 3 left).
 * @typedef {Object} Port
 * @property {string} id  "side:k", one line each
 * @property {MapPoint} at  on the edge
 * @property {number} i  the grid point out from it, a column
 * @property {number} j  and a row
 * @property {number} d  the way out
 * @property {number} cost  the side's and the place's
 */

const STEP = GAP; // the grid
const MARGIN = GAP; // a line's distance from any tile
const TURN = 3 * STEP;
const NEAR = [0.35, 0.12, 0]; // extra per step, 0 or 1 or 2 free points from a wall
const SHARE = 4 * STEP; // a run along another pair's line
const SHARE_OWN = -0.5 * STEP; // a run along a line of one of the same agents
const CROSS = 2 * STEP;
const PORTS = Math.round(T / STEP) - 1; // per side: 9 on a tile of 120
const DIRS = [[0, 1], [0, -1], [1, 0], [-1, 0]]; // down, up, right, left
const BACK = [1, 0, 3, 2];

/** upperFirst: a line's two agents, the tile higher on the map first (where it is drawn now,
 * dragged or not). Two tiles level with each other keep the order they came in. A pipe's a and b
 * follow this order; ranks play no part. @param {Map<string, MapNode>} at @returns {(l: string[]) => string[]} */
const upperFirst = (at) => (l) => {
  const x = at.get(l[0]), y = at.get(l[1]);
  return x && y && y.y < x.y - T / 2 ? [l[1], l[0]] : l;
};

/** A grid over every tile, with the walls and the lines laid on it so far. */
class Grid {
  /** @param {Map<string, MapNode>} at */
  constructor(at) {
    this.at = at;
    const ns = [...at.values()];
    const pad = 8 * STEP;
    this.x0 = Math.floor((Math.min(0, ...ns.map((n) => n.x)) - pad) / STEP) * STEP;
    this.y0 = Math.floor((Math.min(0, ...ns.map((n) => n.y)) - TAG_H - pad) / STEP) * STEP;
    this.w = Math.ceil((Math.max(0, ...ns.map((n) => n.x + T)) + pad - this.x0) / STEP) + 1;
    this.h = Math.ceil((Math.max(0, ...ns.map((n) => n.y + T)) + pad - this.y0) / STEP) + 1;
    const cells = this.w * this.h;
    this.wall = new Uint8Array(cells);
    for (const n of ns) this.fill(n, 1);
    // How far each free point is from a wall, 0 to 2 points (NEAR).
    this.near = new Uint8Array(cells).fill(2);
    for (let j = 0; j < this.h; j++) {
      for (let i = 0; i < this.w; i++) {
        if (this.wall[j * this.w + i]) continue;
        let d = 2;
        for (const [di, dj] of DIRS) {
          for (let k = 1; k <= d; k++) if (this.isWall(i + di * k, j + dj * k)) { d = k - 1; break; }
        }
        this.near[j * this.w + i] = d;
      }
    }
    /** @type {Map<number, string[][]>} a grid edge (2 * point, + 1 going down) -> the pairs whose lines run on it */
    this.edges = new Map();
    /** @type {Map<number, string[][]>} a grid point -> the pairs whose lines pass it */
    this.points = new Map();
    /** @type {Set<string>} ports taken: "id/side:k" */
    this.taken = new Set();
    this.best = new Float64Array(cells * 4);
    this.from = new Int32Array(cells * 4);
  }

  /** fill marks a tile and its tag as wall (v 1), with its margin. @param {MapNode} n @param {number} v */
  fill(n, v) {
    const i0 = Math.floor((n.x - MARGIN - this.x0) / STEP) + 1, i1 = Math.ceil((n.x + T + MARGIN - this.x0) / STEP) - 1;
    const j0 = Math.floor((n.y - TAG_H - MARGIN - this.y0) / STEP) + 1, j1 = Math.ceil((n.y + T + MARGIN - this.y0) / STEP) - 1;
    for (let j = Math.max(0, j0); j <= Math.min(this.h - 1, j1); j++) {
      for (let i = Math.max(0, i0); i <= Math.min(this.w - 1, i1); i++) this.wall[j * this.w + i] = v;
    }
  }

  isWall(i, j) { return i < 0 || j < 0 || i >= this.w || j >= this.h || this.wall[j * this.w + i] === 1; }

  /** ports: a tile's free ports, for a line's start (out) or its end. @param {string} id
   * @param {boolean} first the line's top end @param {boolean} level the two tiles are level @returns {Port[]} */
  ports(id, first, level) {
    const n = this.at.get(id), out = [];
    // The top end leaves by its bottom, the other comes in at its top; two level tiles join side
    // to side. Other sides cost more, the far side most, and a port costs more the further it is
    // from the middle.
    const side = level ? [5 * STEP, 5 * STEP, 0, 0] : first ? [0, 10 * STEP, 5 * STEP, 5 * STEP] : [10 * STEP, 0, 5 * STEP, 5 * STEP];
    const S = STEP, X = (i) => this.x0 + i * S, Y = (j) => this.y0 + j * S;
    // The first grid point clear of the tile on each side (over the tag, going up).
    const jb = Math.ceil((n.y + T + MARGIN - this.y0) / S), jt = Math.floor((n.y - TAG_H - MARGIN - this.y0) / S);
    const ir = Math.ceil((n.x + T + MARGIN - this.x0) / S), il = Math.floor((n.x - MARGIN - this.x0) / S);
    for (let k = 1; k <= PORTS; k++) {
      const mid = Math.abs(k - (PORTS + 1) / 2) * 2;
      const i = Math.round((n.x + k * S - this.x0) / S), j = Math.round((n.y + k * S - this.y0) / S);
      const spots = [
        [{ x: X(i), y: n.y + T }, i, jb, 0],
        [{ x: X(i), y: n.y }, i, jt, 1],
        [{ x: n.x + T, y: Y(j) }, ir, j, 2],
        [{ x: n.x, y: Y(j) }, il, j, 3],
      ];
      for (const [edge, pi, pj, d] of spots) {
        const pid = `${d}:${k}`;
        if (this.taken.has(`${id}/${pid}`) || this.isWall(pi, pj)) continue;
        out.push({ id: pid, at: edge, i: pi, j: pj, d, cost: side[d] + mid });
      }
    }
    return out;
  }

  /** stepCost: going from point p one step in way d, for the pair. @param {number} p @param {number} d
   * @param {string[]} pair @returns {number} */
  stepCost(p, d, pair) {
    const [di, dj] = DIRS[d];
    const q = p + dj * this.w + di;
    let c = STEP * (1 + NEAR[this.near[q]]);
    const key = d < 2 ? 2 * Math.min(p, q) + 1 : 2 * Math.min(p, q);
    const on = this.edges.get(key);
    if (on) c += on.some((o) => shares(o, pair)) ? SHARE_OWN : SHARE;
    const by = this.points.get(q);
    if (by && !on && by.some((o) => !shares(o, pair))) c += CROSS;
    return Math.max(c, STEP * 0.25);
  }

  /** route: the line from a to b (a first), or null when the grid has no way. It takes its two
   * ports and marks its runs. @param {string} a @param {string} b @returns {MapPoint[]|null} */
  route(a, b) {
    const pair = [a, b];
    const level = Math.abs(this.at.get(a).y - this.at.get(b).y) < T / 2;
    const starts = this.ports(a, true, level), ends = this.ports(b, false, level);
    if (!starts.length || !ends.length) return null;
    const W = this.w;
    const best = this.best.fill(Infinity), from = this.from.fill(-1);
    /** @type {Map<number, Port>} */
    const endAt = new Map();
    for (const e of ends) {
      const p = e.j * W + e.i;
      const was = endAt.get(p);
      if (!was || e.cost < was.cost) endAt.set(p, e);
    }
    const bn = this.at.get(b);
    const bx0 = bn.x - MARGIN, bx1 = bn.x + T + MARGIN, by0 = bn.y - TAG_H - MARGIN, by1 = bn.y + T + MARGIN;
    const h = (p) => {
      const x = this.x0 + (p % W) * STEP, y = this.y0 + Math.floor(p / W) * STEP;
      return Math.max(0, bx0 - x, x - bx1) + Math.max(0, by0 - y, y - by1);
    };
    const heap = new Heap();
    const startOf = new Map();
    for (const s of starts) {
      const p = s.j * W + s.i, st = p * 4 + s.d;
      if (s.cost < best[st]) { best[st] = s.cost; startOf.set(st, s); heap.push(st, s.cost + h(p)); }
    }
    let done = -1, doneCost = Infinity, doneEnd = null;
    while (heap.size) {
      const [st, f] = heap.pop();
      if (f >= doneCost) break;
      const g = best[st], p = st >> 2, d = st & 3;
      if (f - h(p) > g + 1e-6) continue; // a stale entry
      const e = endAt.get(p);
      if (e && d !== e.d) { // in at this port: it must not arrive going out of it
        const c = g + e.cost + (d === BACK[e.d] ? 0 : TURN);
        if (c < doneCost) { doneCost = c; done = st; doneEnd = e; }
      }
      const i = p % W, j = Math.floor(p / W);
      for (let d2 = 0; d2 < 4; d2++) {
        if (d2 === BACK[d]) continue;
        const i2 = i + DIRS[d2][0], j2 = j + DIRS[d2][1];
        if (this.isWall(i2, j2)) continue;
        const q = j2 * W + i2, st2 = q * 4 + d2;
        const c = g + this.stepCost(p, d2, pair) + (d2 === d ? 0 : TURN);
        if (c < best[st2]) { best[st2] = c; from[st2] = st; heap.push(st2, c + h(q)); }
      }
    }
    if (done < 0) return null;
    const cells = [];
    let st = done;
    for (; from[st] >= 0; st = from[st]) cells.unshift(st >> 2);
    cells.unshift(st >> 2);
    const s = startOf.get(st);
    this.taken.add(`${a}/${s.id}`);
    this.taken.add(`${b}/${doneEnd.id}`);
    for (let k = 0; k < cells.length; k++) {
      const p = cells[k];
      if (!this.points.has(p)) this.points.set(p, []);
      this.points.get(p).push(pair);
      if (k) {
        const q = cells[k - 1], key = Math.abs(p - q) === 1 ? 2 * Math.min(p, q) : 2 * Math.min(p, q) + 1;
        if (!this.edges.has(key)) this.edges.set(key, []);
        this.edges.get(key).push(pair);
      }
    }
    const pt = (p) => ({ x: this.x0 + (p % W) * STEP, y: this.y0 + Math.floor(p / W) * STEP });
    return [s.at, ...cells.map(pt), doneEnd.at];
  }
}

/** shares: two pairs with an agent in common. @param {string[]} x @param {string[]} y */
const shares = (x, y) => x[0] === y[0] || x[0] === y[1] || x[1] === y[0] || x[1] === y[1];

/** A binary heap of (state, priority), lowest first. */
class Heap {
  constructor() { this.k = []; this.v = []; }
  get size() { return this.k.length; }
  push(k, v) {
    const K = this.k, V = this.v;
    let c = K.length;
    K.push(k); V.push(v);
    while (c > 0) {
      const p = (c - 1) >> 1;
      if (V[p] <= v) break;
      K[c] = K[p]; V[c] = V[p]; c = p;
    }
    K[c] = k; V[c] = v;
  }
  pop() {
    const K = this.k, V = this.v, top = [K[0], V[0]];
    const k = K.pop(), v = V.pop();
    if (K.length) {
      let c = 0;
      for (;;) {
        const l = 2 * c + 1, r = l + 1;
        let m = c, mv = v;
        if (l < K.length && V[l] < mv) { m = l; mv = V[l]; }
        if (r < K.length && V[r] < mv) { m = r; }
        if (m === c) break;
        K[c] = K[m]; V[c] = V[m]; c = m;
      }
      K[c] = k; V[c] = v;
    }
    return top;
  }
}

/** fallback: a line the grid had no way for (tiles on top of each other): down, across, down.
 * @param {MapNode} u @param {MapNode} v @returns {MapPoint[]} */
function fallback(u, v) {
  const ux = u.x + T / 2, vx = v.x + T / 2, mid = (u.y + T + v.y) / 2;
  return [{ x: ux, y: u.y + T }, { x: ux, y: mid }, { x: vx, y: mid }, { x: vx, y: v.y }];
}

/** order: the pairs, shortest first (by the gap between their tiles), so the short lines get the
 * straight ports. @param {string[][]} pairs @param {Map<string, MapNode>} at */
function shortFirst(pairs, at) {
  const gap = ([a, b]) => { const u = at.get(a), v = at.get(b); return Math.abs(u.x - v.x) + Math.abs(u.y - v.y); };
  return [...pairs].sort((p, q) => gap(p) - gap(q));
}

/** layOn lays the pipes of pairs on grid, each from its top end. @param {Grid} grid
 * @param {string[][]} pairs @returns {MapPipe[]} */
function layOn(grid, pairs) {
  const at = grid.at;
  return shortFirst(pairs.map(upperFirst(at)), at).map(([a, b]) => mkPipe(a, b, grid.route(a, b) || fallback(at.get(a), at.get(b))));
}

/** layPipes lays out the pipes of these lines: one per link between two tiles on the map.
 * @param {string[][]} lines @param {Map<string, MapNode>} at @returns {MapPipe[]} */
function layPipes(lines, at) {
  const ok = lines.filter(([a, b]) => a !== b && at.has(a) && at.has(b));
  return layOn(new Grid(at), ok);
}

/**
 * How the map lays out its pipes. Drawing, hit-testing, comets and the preview of a line being
 * drawn all take their pipes from here.
 * @typedef {Object} Router
 * @property {(lines: string[][], at: Map<string, MapNode>) => MapPipe[]} layPipes
 */
/** @type {Router} */
export const pipeRouter = { layPipes };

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
 * @param {Router} router @returns {MapPipe[]} */
function hierarchyPipes(m, at, router) {
  const key = JSON.stringify(m.lines) + [...at.values()].map((n) => `${n.id}:${n.x}:${n.y}`).join(',');
  if (hierMemo.key === key && hierMemo.router === router) return hierMemo.pipes;
  hierMemo.key = key;
  hierMemo.router = router;
  hierMemo.pipes = router.layPipes(m.lines, at);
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
/** @param {MapData} m @param {Map<string, MapNode>} at @param {MapPipe[]} hier @returns {MapPipe[]} */
export function trafficPipes(m, at, hier) {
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
    // The links' lines go on the grid first, as they were laid, so routes keep off them.
    const grid = new Grid(at);
    for (const p of hier) mark(grid, p);
    for (const [from, to] of shortFirst(own, at)) out.push({ ...mkPipe(from, to, grid.route(from, to) || fallback(at.get(from), at.get(to))), traffic: true });
  }
  Object.assign(trafficMemo, { key, hier, pipes: out });
  return out;
}

/** mark puts a pipe already laid on a grid: its runs, and its ports taken. @param {Grid} grid @param {MapPipe} p */
function mark(grid, p) {
  const W = grid.w, pair = [p.a, p.b];
  const idx = (q) => Math.round((q.y - grid.y0) / STEP) * W + Math.round((q.x - grid.x0) / STEP);
  for (let k = 1; k < p.pts.length; k++) {
    const u = p.pts[k - 1], v = p.pts[k];
    const n = Math.round(Math.max(Math.abs(v.x - u.x), Math.abs(v.y - u.y)) / STEP);
    let prev = -1;
    for (let s = 0; s <= n; s++) {
      const q = idx({ x: u.x + ((v.x - u.x) * s) / (n || 1), y: u.y + ((v.y - u.y) * s) / (n || 1) });
      if (q < 0 || q >= W * grid.h) continue;
      if (!grid.points.has(q)) grid.points.set(q, []);
      grid.points.get(q).push(pair);
      if (prev >= 0 && prev !== q) {
        const key = Math.abs(q - prev) === 1 ? 2 * Math.min(q, prev) : 2 * Math.min(q, prev) + 1;
        if (!grid.edges.has(key)) grid.edges.set(key, []);
        grid.edges.get(key).push(pair);
      }
      prev = q;
    }
  }
  for (const [id, q] of [[p.a, p.pts[0]], [p.b, p.pts[p.pts.length - 1]]]) {
    const n = grid.at.get(id);
    if (!n) continue;
    const d = Math.abs(q.y - n.y - T) < 0.5 ? 0 : Math.abs(q.y - n.y) < 0.5 ? 1 : Math.abs(q.x - n.x - T) < 0.5 ? 2 : 3;
    const k = Math.round((d < 2 ? q.x - n.x : q.y - n.y) / STEP);
    grid.taken.add(`${id}/${d}:${k}`);
  }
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
    this.wall = false; // the map alone, full screen, only watching
    this.light = false; // on a light ground (the wall's)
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
      this.arrangeAllBtn = btn('Re-arrange all: every tile, including ones you placed', ICON.arrangeAll, () => this.askArrangeAll()));
    this.arrangeBtn.classList.add('maparr');
    this.arrangeAllBtn.classList.add('maparr');
    const zoom = el('div', { class: 'mapbar mapzoom', role: 'toolbar', 'aria-label': 'Zoom' },
      btn('Zoom out', ICON.minus, () => this.zoomStep(-1)), this.pct, btn('Zoom in', ICON.plus, () => this.zoomStep(1)),
      el('span', { class: 'mapsep' }), btn('Fit every agent', ICON.fit, () => this.fit()));
    this.menu = el('div', { class: 'mapmenu', role: 'menu', hidden: true });
    this.menu.addEventListener('keydown', (e) => { if (e.key === 'Escape') { e.preventDefault(); this.closeMenus(); this.cv.focus({ preventScroll: true }); } });
    this.cv.append(this.canvas, this.world, this.marq, this.selbox, tools, zoom, this.hint, this.menu);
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
    if (!this.fitted && m.nodes.length) {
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
    let look = !a ? 'gone' : lookOf(a);
    if (look === 'vivid' && this.filters.size && ![...this.filters].some((f) => FILTERS[f](a))) look = 'half';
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
    const hier = hierarchyPipes(this.data, at, this.router);
    const half = (id) => this.looks.get(id) === 'half';
    this.pipes = [...hier, ...trafficPipes(this.data, at, hier)];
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
      lines.push(p);
    }
    this.strokeLines(c, lines, half);
    this.drawComets(c);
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
      this.fitted = false; // the new layout comes with the next map: fit to it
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
    // The wheel, as in Figma: ctrl or cmd and the wheel zoom at the pointer (a trackpad pinch
    // arrives as a ctrl wheel); a plain wheel or a two-finger scroll pans, shift and a mouse wheel
    // pan sideways.
    cv.addEventListener('wheel', (e) => {
      if (e.target.closest('.mapmenu')) return;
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
      if (e.target.closest('.mapbar, .maphint, .mapmenu')) return;
      this.closeMenus();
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
      } else {
        if (!e.shiftKey) this.select([], false);
        this.drag = { kind: 'marquee', from: toMap(p), base: new Set(this.sel) };
      }
      cv.classList.toggle('dragging', !!this.drag);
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
      this.drag = null;
      this.marq.hidden = true;
      cv.classList.remove('tagdrag', 'dragging');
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
    // Hovering a tile shows its traffic routes.
    const hover = (e) => {
      const id = e.type === 'pointerout' ? '' : e.target.closest('.mnode')?.dataset.id || '';
      if (id === this.lit) return;
      this.lit = id;
      if (this.pipes?.some((p) => p.traffic)) this.schedule();
    };
    cv.addEventListener('pointerover', hover);
    cv.addEventListener('pointerout', hover);
    cv.addEventListener('keydown', (e) => {
      if (e.target !== cv) return; // keys on the map's own buttons and panels are theirs
      if (e.key === ' ') { this.space = true; cv.classList.add('panning'); e.preventDefault(); }
      else if (e.key === 'Escape') {
        if (!this.menu.hidden) this.closeMenus();
        else this.select([], false);
      }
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

  // ---- menus ----------------------------------------------------------------------------------

  closeMenus() {
    this.menu.hidden = true;
  }

  /** place puts a menu at p (map screen pixels), inside the map. @param {HTMLElement} box @param {MapPoint} p */
  place(box, p) {
    box.hidden = false;
    const x = Math.max(8, Math.min(p.x, this.cv.clientWidth - box.offsetWidth - 8));
    const y = Math.max(8, Math.min(p.y, this.cv.clientHeight - box.offsetHeight - 8));
    box.style.setProperty('left', `${x}px`);
    box.style.setProperty('top', `${y}px`);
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
  help: svgI('<circle cx="12" cy="12" r="9"/><path d="M9.6 9.3a2.5 2.5 0 0 1 4.8.9c0 1.7-2.4 2.1-2.4 3.6M12 17h.01"/>'),
  minus: svgI('<path d="M6 12h12"/>'),
  plus: svgI('<path d="M6 12h12M12 6v12"/>'),
};
