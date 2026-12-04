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
 * Traffic of one kind between two agents in the last 24 hours (GET /v1/map "traffic").
 * @typedef {Object} MapTraffic
 * @property {string} from
 * @property {string} to
 * @property {string} kind
 * @property {number} count1h
 * @property {string} last
 */
/**
 * GET /v1/map's body (groups and problems are read by the server's other readers).
 * @typedef {Object} MapData
 * @property {MapViewInfo} view
 * @property {MapNode[]} nodes
 * @property {string[][]} lines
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
const GAP = 9; // between bundled pipes (the website's agent lines)
const R0 = 15; // a pipe's corner
const CHIP_ZOOM = 0.4; // below this zoom, tiles turn into name chips
const PIPE = 'rgba(255, 255, 255, 0.12)'; // the website's pipe: the site's neutral grey
const QMARK = '#9A968C'; // the "?" node: the site's muted ink
const PIPE_LIGHT = 'rgba(10, 10, 10, 0.22)'; // the light wall's pipe
// A pipe to a parent by default: faint enough that 70 of them on their shared route don't read as a wall.
const PIPE_FAINT = 'rgba(255, 255, 255, 0.045)';
const PIPE_FAINT_LIGHT = 'rgba(10, 10, 10, 0.08)';
const QMARK_LIGHT = '#55524B';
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
 * @property {boolean} [unknown]  from a "?" node: a sender the deck couldn't name
 * @property {boolean} [faint]  to a parent by default: drawn faint, on a route shared with the others
 * @property {PipePath} [path]  how it is drawn (pipePath), built once
 */

// QNODE: the "?" node, in map units: how far from its agent, and its radius.
const QNODE = { off: 70, r: 13 };

/** qnodeSpot: where an agent's "?" node goes, and the edge its line meets: to the right, else
 * the left, else below, whichever no tile covers. @param {MapNode} n @param {Map<string, MapNode>} at
 * @returns {MapPoint[]} the node's centre, then the tile's edge */
function qnodeSpot(n, at) {
  const sides = [
    [{ x: n.x + T + QNODE.off, y: n.y + T / 2 }, { x: n.x + T, y: n.y + T / 2 }],
    [{ x: n.x - QNODE.off, y: n.y + T / 2 }, { x: n.x, y: n.y + T / 2 }],
    [{ x: n.x + T / 2, y: n.y + T + QNODE.off }, { x: n.x + T / 2, y: n.y + T }],
  ];
  const r = QNODE.r + 6;
  const free = ([c]) => ![...at.values()].some((o) => c.x + r > o.x && c.x - r < o.x + T && c.y + r > o.y - 30 && c.y - r < o.y + T);
  return sides.find(free) || sides[0];
}

// The pipes follow board MAP-01 (agents-deck-design/agent-map/gen.py, rpipe() and hier_edges()):
// the faint 1.5 px line with round corners of radius R0, one for every lead and report pair. A
// lead's pipes leave its bottom side by side, GAP apart and in the order their reports lie, and
// are bundled as gen.py bundle() bundles them: the pipes turning left turn on one corner centre,
// the outermost (leftmost) innermost with radius R0, the next R0 + GAP, and so on, so each turns a
// little lower than the one outside it and peels off down into its report's top with a corner of
// R0. The same on the right. A pipe already over its report goes straight down. A report further
// down, behind other tiles, is reached down the gaps between tiles (corridors): a lane of its own
// in one corridor per row of bunches, a run across between rows of bunches, and a turn into its
// top over its own row (gen.py takes Boss's band-2 reports down the gutters the same way). A
// report that isn't below its lead (moved by hand) gets its pipe into its side, down the gap
// beside it.
//
// A parent by default (an agent the team file doesn't name reports to the top agent) is drawn
// faint and doesn't bundle: those pipes share one route, a single point under the top agent, one
// run, one lane per corridor, and are stroked as one path, so where they overlap they read as one
// faint trunk. Hovering a tile (or the top agent) draws its default pipes in the pipe colour.

const TAG_H = 26; // the project tag above a tile, and a little air
const DROP = 6; // a bundle's corner centres sit this far under the lead (gen.py bundle() c_off)
const DROP_TOP = 10; // and under the top agent (gen.py hier_edges(), c_off=10)
const ROW_GAP = 70; // between rows when nothing says otherwise (teams.CellH less a tile)
const LANE_PAD = 6; // a corridor's lanes keep this far from the tiles beside them
const EDGE = 8; // a bundle's pipes leave a tile this far in from its corners
// A bundle's runs stay this far above the tops of the row under it: clear of its project tags.
// On MAP-01 (70 between rows) four runs deep reach 6 + 15 + 3 * 9 = 48: 22 above the row.
const RUN_FLOOR = 22;
const MIN_SPACE = 3; // the closest two pipes come, when a bundle or a corridor is short of room
const LANES = [10, 15, 20]; // traffic lanes under a row, above the hierarchy pipes' first corners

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
 * @param {number} want @param {number} pad @returns {number} */
function freeX(at, y0, y1, want, pad) {
  const lo = Math.min(y0, y1), hi = Math.max(y0, y1);
  const obs = [...at.values()].filter((o) => o.y - TAG_H < hi && o.y + T > lo);
  const free = (x) => !obs.some((o) => x > o.x - pad + 0.5 && x < o.x + T + pad - 0.5);
  if (free(want)) return want;
  const cands = obs.flatMap((o) => [o.x - pad, o.x + T + pad]).filter(free);
  return cands.reduce((best, x) => (Math.abs(x - want) < Math.abs(best - want) ? x : best), cands[0] ?? want);
}

/** rowsOf: nodes grouped into rows by their top (within half a tile), top row first.
 * @param {MapNode[]} ns @returns {MapNode[][]} */
function rowsOf(ns) {
  const rows = [];
  for (const n of [...ns].sort((p, q) => p.y - q.y)) {
    const r = rows[rows.length - 1];
    if (r && n.y - r[0].y < T / 2) r.push(n); else rows.push([n]);
  }
  return rows;
}

/** spread: the spacing for k pipes in a band of the given height, s at most.
 * @param {number} band @param {number} k @param {number} s */
const spread = (band, k, s) => (k > 1 ? Math.min(s, band / (k - 1)) : s);

/**
 * Where one pipe of a bundle leaves its lead, the height it runs across at, and its first corner.
 * @typedef {Object} FanSlot
 * @property {MapPoint} at  where it leaves: a point on the lead's bottom
 * @property {number} y  the height of its run; NaN: it goes straight down, with no run
 * @property {number} r  the radius of its first corner (the turn from the drop into the run)
 */

/** bundle: gen.py bundle() (lines 200-222): the pipes from a lead's bottom centre (px, pb) to
 * xs, one per x, leaving GAP apart in the order of xs. The pipes turning left share one corner
 * centre, cOff under the lead and R0 in from the leftmost pipe: the k-th from the left turns with
 * radius R0 + k * GAP and runs across at pb + cOff + R0 + k * GAP. The same, mirrored, on the
 * right. Only when that doesn't fit (more pipes than the lead's width takes GAP apart, or runs
 * that would reach the project tags of the row under it, RUN_FLOOR over top0) are spacing and
 * radius steps both cut to the room there is, the same for both, so the corners keep their one
 * centre.
 * @param {number} px @param {number} pb @param {number[]} xs where each pipe heads down after its run
 * @param {number} cOff @param {number} top0 the top of the tiles in the row under the lead
 * @returns {FanSlot[]} in the order of xs */
function bundle(px, pb, xs, cOff, top0) {
  const n = xs.length;
  const order = xs.map((x, i) => i).sort((i, j) => xs[i] - xs[j]);
  const at = (s) => order.map((i, k) => px + (k - (n - 1) / 2) * s);
  const turns = (sx) => {
    const left = [], right = [];
    order.forEach((i, k) => { if (xs[i] < sx[k] - 0.5) left.push(k); else if (xs[i] > sx[k] + 0.5) right.push(k); });
    return [left, right.reverse()]; // outermost first, on both sides
  };
  let s = n > 1 ? Math.min(GAP, (T - 2 * EDGE) / (n - 1)) : GAP;
  const [l0, r0] = turns(at(s));
  const deep = Math.max(l0.length, r0.length) - 1; // corners stacked under the innermost
  const room = top0 - RUN_FLOOR - pb - cOff - R0; // under the innermost run
  if (deep > 0 && deep * s > room) s = Math.max(MIN_SPACE, room / deep);
  const sx = at(s);
  /** @type {FanSlot[]} */
  const slots = [];
  order.forEach((i, k) => { slots[i] = { at: { x: sx[k], y: pb }, y: NaN, r: 0 }; });
  for (const side of turns(sx)) {
    side.forEach((k, j) => {
      const rr = R0 + j * s;
      Object.assign(slots[order[k]], { y: pb + cOff + rr, r: rr });
    });
  }
  return slots;
}

/**
 * A row of tiles across the map, as the pipes cross it.
 * @typedef {Object} Layer
 * @property {number} top  the top of its tags
 * @property {number} bottom  the bottom of its tiles
 * @property {MapNode[]} tiles
 * @property {number} block  its block: rows with only narrow gaps between them (one row of bunches)
 */

const BLOCK_GAP = 80; // rows further apart than this (tag to tile) are in different blocks

/** layersOf: the map's rows of tiles, top first, rows whose bands overlap merged into one.
 * @param {Map<string, MapNode>} at @returns {Layer[]} */
function layersOf(at) {
  /** @type {Layer[]} */
  const out = [];
  for (const row of rowsOf([...at.values()])) {
    const top = Math.min(...row.map((n) => n.y)) - TAG_H, bottom = Math.max(...row.map((n) => n.y)) + T;
    const last = out[out.length - 1];
    if (last && top < last.bottom) { last.tiles.push(...row); last.bottom = Math.max(last.bottom, bottom); continue; }
    out.push({ top, bottom, tiles: row, block: !last ? 0 : last.block + (top - last.bottom > BLOCK_GAP ? 1 : 0) });
  }
  return out;
}

/** corridors: the open stretches [left, right] that run down through layers i to j, between
 * their tiles. @param {Layer[]} layers @param {number} i @param {number} j @returns {number[][]} */
function corridors(layers, i, j) {
  const xs = layers.slice(i, j + 1).flatMap((l) => l.tiles).map((n) => [n.x, n.x + T]).sort((p, q) => p[0] - q[0]);
  const out = [];
  let x = -Infinity;
  for (const [a, b] of xs) {
    if (a > x) out.push([x, a]);
    x = Math.max(x, b);
  }
  out.push([x, Infinity]);
  return out.filter(([a, b]) => b - a >= 2 * LANE_PAD + 2);
}

/**
 * One stretch of a report's pipe down through a block: the corridor it takes, and its lane there.
 * @typedef {Object} Pass
 * @property {number} i  the first layer it crosses
 * @property {number} j  the last
 * @property {number} block  the block they are in
 * @property {number[]} span  the corridor [left, right]
 * @property {number} want  where in the corridor the pipe would like to run
 * @property {number} x  its lane, once the lanes are shared out
 */

/**
 * How one report's pipe gets there from its lead's fan.
 * @typedef {Object} Leg
 * @property {string} p  the lead
 * @property {MapNode} n  the report
 * @property {string} via  "down" (straight into its top), "lanes" (down corridors between the tiles first) or "side" (into its side)
 * @property {number} x  where the leg heads down after the fan's run: the report's centre, its first lane, or the gap beside it
 * @property {Pass[]} passes  via "lanes": one per block it crosses
 * @property {number} li  the layer of its report
 */

/**
 * A run across between two rows, in a channel: from where a pipe comes down to where it goes on down.
 * @typedef {Object} Jog
 * @property {Leg} leg
 * @property {number} from
 * @property {number} to
 * @property {number} [y]  its height, once the channel is shared out
 */

const JOG_COST = 40; // a corridor that needs a run across costs this much more than a straight one
// A unit of run under the lead costs this much more than one between rows further down, where
// there is more room: pipes to far reports go down near their lead and spread out lower.
const FAN_COST = 0.3;

/** routeLeg: the corridors a pipe takes down to a report below other rows of tiles, one per block,
 * as few runs across and as short as it can. @param {Leg} leg @param {Layer[]} layers
 * @param {number} lp the first layer under the lead @param {number} px the lead's centre */
function routeLeg(leg, layers, lp, px) {
  const cx = leg.n.x + T / 2;
  /** @type {number[][]} [first layer, last layer] of each block crossed */
  const segs = [];
  for (let i = lp; i < leg.li; i++) {
    const s = segs[segs.length - 1];
    if (s && layers[s[1]].block === layers[i].block) s[1] = i; else segs.push([i, i]);
  }
  const want = ([a, b]) => (b - a < 2 * R0 + 2 * LANE_PAD ? (a + b) / 2 : Math.min(Math.max(cx, a + R0), b - R0));
  // In each block, the corridors nearest the report and the nearest the lead are enough to choose from.
  const near = (os, x, k) => [...os].sort((p, q) => Math.abs(p.x - x) - Math.abs(q.x - x)).slice(0, k);
  const opts = segs.map(([i, j]) => {
    const os = corridors(layers, i, j).map((span) => ({ span, x: want(span) }));
    return [...new Set([...near(os, cx, 8), ...near(os, px, 4)])];
  });
  // The cheapest way down: a run across costs its length and JOG_COST.
  const jog = (a, b) => (Math.abs(a - b) < 1 ? 0 : Math.abs(a - b) + JOG_COST);
  let cost = opts[0].map((o) => Math.abs(o.x - px) * FAN_COST);
  /** @type {number[][]} for each block after the first, the best corridor before each of its own */
  const back = [];
  for (let s = 1; s < opts.length; s++) {
    const prev = opts[s - 1], from = [], next = [];
    for (const o of opts[s]) {
      let best = 0, bc = Infinity;
      prev.forEach((q, k) => { const c = cost[k] + jog(q.x, o.x); if (c < bc) { bc = c; best = k; } });
      from.push(best); next.push(bc);
    }
    back.push(from);
    cost = next;
  }
  let k = 0, bc = Infinity;
  opts[opts.length - 1].forEach((o, q) => { const c = cost[q] + jog(o.x, cx); if (c < bc) { bc = c; k = q; } });
  const pick = [];
  for (let s = opts.length - 1; s >= 0; s--) { pick[s] = k; if (s > 0) k = back[s - 1][k]; }
  leg.passes = segs.map(([i, j], s) => ({ i, j, block: layers[i].block, span: opts[s][pick[s]].span, want: opts[s][pick[s]].x, x: opts[s][pick[s]].x }));
}

/** shareLanes: gives every pipe down one corridor of one block a lane of its own, GAP apart where
 * the corridor is wide enough. Pipes peeling off left take the left lanes, the first to peel off
 * outermost; pipes peeling off right the right lanes; so none crosses another as it leaves.
 * @param {Leg[]} legs */
function shareLanes(legs) {
  // Passes down one block whose corridors overlap share them out together, in the stretch all
  // of them have (or, if that is too narrow, each corridor on its own).
  /** @type {Map<number, Array<[Leg, number]>>} */
  const blocks = new Map();
  for (const leg of legs) {
    if (leg.via !== 'lanes') continue;
    leg.passes.forEach((ps, s) => blocks.set(ps.block, [...(blocks.get(ps.block) || []), [leg, s]]));
  }
  /** @type {Array<[number[], Array<[Leg, number]>]>} */
  const groups = [];
  for (const ps of blocks.values()) {
    const span = (e) => e[0].passes[e[1]].span;
    ps.sort((p, q) => span(p)[0] - span(q)[0]);
    let cur = null;
    for (const e of ps) {
      const [a, b] = span(e);
      if (cur && a < cur[1] && cur[2].every((o) => span(o)[1] > a)) { cur[0] = Math.max(cur[0], a); cur[1] = Math.min(cur[1], b); cur[2].push(e); } else { cur = [a, b, [e]]; groups.push([null, []]); }
      groups[groups.length - 1] = [[cur[0], cur[1]], cur[2]];
    }
  }
  const split = groups.flatMap(([sp, g]) => {
    if (sp[1] - sp[0] >= 2 * LANE_PAD + g.length * MIN_SPACE) return [[sp, g]];
    const by = new Map();
    for (const e of g) { const k = e[0].passes[e[1]].span.join(':'); by.set(k, [...(by.get(k) || []), e]); }
    return [...by.values()].map((h) => [h[0][0].passes[h[0][1]].span, h]);
  });
  for (const [[a0, b0], g] of split) {
    const a = Number.isFinite(a0) ? a0 : b0 - 2 * R0 - 2 * LANE_PAD - g.length * GAP;
    const b = Number.isFinite(b0) ? b0 : a0 + 2 * R0 + 2 * LANE_PAD + g.length * GAP;
    const next = ([leg, s]) => (s + 1 < leg.passes.length ? leg.passes[s + 1].want : leg.n.x + T / 2);
    const mid = g.reduce((t, e) => t + e[0].passes[e[1]].want, 0) / g.length;
    const key = (e) => {
      const nx = next(e), out = e[0].passes[e[1]].j;
      if (Math.abs(nx - mid) < 1) return [1, 0, 0];
      return nx < mid ? [0, out, nx] : [2, -out, nx];
    };
    g.sort((p, q) => { const u = key(p), v = key(q); return u[0] - v[0] || u[1] - v[1] || u[2] - v[2]; });
    const sg = spread(b - a - 2 * LANE_PAD, g.length, GAP), half = ((g.length - 1) * sg) / 2;
    const c = Math.min(Math.max(mid, a + LANE_PAD + half), b - LANE_PAD - half);
    g.forEach(([leg, s], j) => { leg.passes[s].x = c + j * sg - half; });
  }
}

/** shareChannel: the height of every run across in one channel, between two rows. Runs that
 * overlap get heights of their own: of runs going left, the one going furthest is highest; the
 * same for runs going right. @param {Jog[]} jogs @param {number} y0 the highest a run may be
 * @param {number} y1 the lowest */
function shareChannel(jogs, y0, y1) {
  const lefts = jogs.filter((j) => j.to < j.from).sort((p, q) => p.to - q.to);
  const rights = jogs.filter((j) => j.to >= j.from).sort((p, q) => q.to - p.to);
  /** @type {Array<[number, number, number]>} [left, right, track] of each placed run */
  const placed = [];
  const track = new Map();
  for (const j of [...lefts, ...rights]) {
    const lo = Math.min(j.from, j.to) - R0, hi = Math.max(j.from, j.to) + R0;
    const t = 1 + Math.max(-1, ...placed.filter(([a, b]) => a < hi && b > lo).map((p) => p[2]));
    placed.push([lo, hi, t]);
    track.set(j, t);
  }
  const n = 1 + Math.max(0, ...track.values());
  const sv = spread(Math.max(0, y1 - y0), n, GAP);
  for (const j of jogs) j.y = y0 + track.get(j) * sv;
}

// hierarchyPipes: one pipe for every lead and report pair, bundled at the lead (see above).
// Pipes to reports further down take corridors between the tiles of the rows in between, one per
// row of bunches, with lanes of their own, and run across between rows of bunches. Pipes to a
// parent by default are laid out apart from the rest, on one shared route, and marked faint.
/**
 * The last pipes hierarchyPipes laid out, and what they were laid out for: comets draw a frame
 * at a time, and the pipes only change when the lines or the tiles do.
 * @typedef {Object} HierMemo
 * @property {string} key
 * @property {MapPipe[]} pipes
 */
/** @type {HierMemo} */
const hierMemo = { key: '', pipes: [] };

/** @param {MapData} m @param {Map<string, MapNode>} at @returns {MapPipe[]} */
function hierarchyPipes(m, at) {
  const dflt = new Set(m.nodes.filter((n) => n.defaultParent).map((n) => n.id));
  const key = JSON.stringify(m.lines) + [...dflt].join(',') + [...at.values()].map((n) => `${n.id}:${n.x}:${n.y}`).join(',');
  if (hierMemo.key === key) return hierMemo.pipes;
  const led = new Set(m.lines.map((l) => l[1]));
  const solid = layPipes(m.lines.filter((l) => !dflt.has(l[1])), at, led, false);
  const faint = layPipes(m.lines.filter((l) => dflt.has(l[1])), at, led, true);
  for (const p of faint) p.faint = true;
  hierMemo.key = key;
  hierMemo.pipes = [...solid, ...faint];
  return hierMemo.pipes;
}

/** layPipes lays out the pipes of these lines. Shared: on one route (the faint pipes), with no
 * bundle, no lanes of their own and one height per channel; else bundled, as MAP-01.
 * @param {string[][]} lines [lead, report] @param {Map<string, MapNode>} at
 * @param {Set<string>} led every agent with a lead @param {boolean} shared @returns {MapPipe[]} */
function layPipes(lines, at, led, shared) {
  const kids = new Map();
  for (const [p, c] of lines) {
    if (at.has(p) && at.has(c) && p !== c) kids.set(p, [...(kids.get(p) || []), at.get(c)]);
  }
  const layers = layersOf(at);
  const layerOf = (n) => layers.findIndex((l) => n.y >= l.top && n.y < l.bottom);
  /** @type {Leg[]} */
  const legs = [];
  for (const [p, cs] of kids) {
    const pn = at.get(p);
    const px = pn.x + T / 2, pb = pn.y + T;
    const lp = layers.findIndex((l) => l.top >= pb);
    for (const c of cs) {
      const li = layerOf(c);
      if (c.y - TAG_H > pb + 8 && lp >= 0 && li >= lp) {
        /** @type {Leg} */
        const leg = { p, n: c, via: li === lp ? 'down' : 'lanes', x: c.x + T / 2, passes: [], li };
        if (leg.via === 'lanes') routeLeg(leg, layers, lp, px);
        legs.push(leg);
        continue;
      }
      const right = c.x + T / 2 > px; // the report is to the right: in at its left side
      legs.push({ p, n: c, via: 'side', x: freeX(at, pb + 8, c.y + T / 2, right ? c.x - 15 : c.x + T + 15, 15), passes: [], li });
    }
  }
  if (!shared) shareLanes(legs); // shared: every pipe down a corridor keeps the one lane it wants there
  // The runs across between rows: in the channel above the layer each one goes down into.
  /** @type {Map<number, Jog[]>} */
  const chans = new Map();
  /** @type {Map<Leg, Jog[]>} */
  const jogsOf = new Map();
  for (const leg of legs) {
    if (leg.via !== 'lanes') continue;
    leg.x = leg.passes[0].x;
    const js = [];
    const add = (li, from, to) => {
      if (Math.abs(from - to) < 0.5) return;
      const j = { leg, from, to };
      chans.set(li, [...(chans.get(li) || []), j]);
      js.push(j);
    };
    leg.passes.forEach((ps, s) => { if (s > 0) add(ps.i, leg.passes[s - 1].x, ps.x); });
    add(leg.li, leg.passes[leg.passes.length - 1].x, leg.n.x + T / 2);
    jogsOf.set(leg, js);
  }
  for (const [li, js] of chans) {
    const y0 = layers[li - 1].bottom + DROP + R0, y1 = layers[li].top + TAG_H - 12;
    if (shared) for (const j of js) j.y = (y0 + y1) / 2; else shareChannel(js, y0, y1);
  }
  const out = [];
  for (const [p] of kids) {
    const pn = at.get(p), mine = legs.filter((l) => l.p === p);
    const px = pn.x + T / 2, pb = pn.y + T;
    // The bundle: its runs fit between the lead and the tops of the row under it.
    const xs = mine.map((l) => l.x);
    const lo = Math.min(px, ...xs) - R0, hi = Math.max(px, ...xs) + R0;
    const under = [...at.values()].filter((o) => o.y - TAG_H > pb + 8 && o.x < hi && o.x + T > lo).map((o) => o.y);
    const top0 = under.length ? Math.min(...under) : pb + ROW_GAP;
    const cOff = led.has(p) ? DROP : DROP_TOP;
    // Shared: every pipe leaves from the lead's bottom centre and runs across at one height, as
    // low as the tags of the row under it allow, clear of the bundle's runs above.
    const ry = Math.max(pb + cOff + R0, top0 - RUN_FLOOR - LANE_PAD);
    const slots = shared ? xs.map(() => ({ at: { x: px, y: pb }, y: ry, r: R0 })) : bundle(px, pb, xs, cOff, top0);
    mine.forEach((l, i) => {
      const { at: s0, y: y, r } = slots[i];
      const n = l.n, cx = n.x + T / 2;
      const pts = Number.isNaN(y) ? [s0] : [s0, { x: s0.x, y }];
      const radii = Number.isNaN(y) ? [] : [r];
      let x = l.x;
      pts.push({ x, y: pts[pts.length - 1].y });
      if (l.via === 'side') {
        const my = n.y + T / 2;
        pts.push({ x, y: my }, { x: cx > px ? n.x : n.x + T, y: my });
      } else {
        for (const j of jogsOf.get(l) || []) { pts.push({ x, y: j.y }, { x: j.to, y: j.y }); x = j.to; }
        pts.push({ x: cx, y: pts[pts.length - 1].y }, { x: cx, y: n.y });
      }
      out.push(mkPipe(p, n.id, pts, radii));
    });
  }
  return out;
}

/** clearX: where a traffic pipe runs down between rows: the x nearest want that keeps 4 from
 * tiles (11 where it can) and, if it can, GAP from the hierarchy pipes' lanes there (GAP / 2 at least; a gap
 * between columns is narrow). @param {Map<string, MapNode>} at @param {MapPipe[]} hier
 * @param {number} y0 @param {number} y1 @param {number} want @returns {number} */
function clearX(at, hier, y0, y1, want) {
  const lo = Math.min(y0, y1), hi = Math.max(y0, y1);
  const lanes = hier.flatMap((p) => p.pts.slice(1).flatMap((q, i) => {
    const a = p.pts[i];
    return Math.abs(a.x - q.x) < 0.5 && Math.min(a.y, q.y) < hi && Math.max(a.y, q.y) > lo ? [q.x] : [];
  }));
  const obs = [...at.values()].filter((o) => o.y - TAG_H < hi && o.y + T > lo);
  const near = (x) => Math.min(Infinity, ...lanes.map((l) => Math.abs(l - x)));
  const ok = (x) => near(x) >= GAP / 2 - 0.01 && !obs.some((o) => x > o.x - 4 && x < o.x + T + 4);
  const cands = [want, ...obs.flatMap((o) => [o.x - 11, o.x + T + 11]),
    ...lanes.flatMap((l) => [l - GAP, l + GAP, l - GAP / 2, l + GAP / 2])].filter(ok);
  if (!cands.length) return freeX(at, y0, y1, want, 11);
  const cost = (x) => Math.abs(x - want) + (near(x) < GAP - 0.01 ? 200 : 0);
  return cands.reduce((b, x) => (cost(x) < cost(b) ? x : b));
}

// trafficPipes: a pipe of its own for every pair of agents that talked in the last 24 hours
// with no hierarchy line between them (board MAP-03). Lines leave and enter tiles at the bottom
// and run in lanes just under a row, above the first corners of the hierarchy pipes leaving it,
// so they never run along a hierarchy pipe. Agents in different rows are joined down a free column beside the higher one.
/** @param {MapData} m @param {Map<string, MapNode>} at @param {MapPipe[]} hier @returns {MapPipe[]} */
function trafficPipes(m, at, hier) {
  const has = new Set(hier.flatMap((p) => [`${p.a}>${p.b}`, `${p.b}>${p.a}`]));
  const out = [];
  /** @type {Map<number, number[][]>} a row's bottom -> the [x0, x1] spans taken in each lane */
  const taken = new Map();
  const lane = (y, x0, x1) => { // the first lane under the row at y free between x0 and x1
    const ls = taken.get(Math.round(y)) || LANES.map(() => []);
    taken.set(Math.round(y), ls);
    const lo = Math.min(x0, x1) - 4, hi = Math.max(x0, x1) + 4;
    let i = ls.findIndex((spans) => !spans.some(([s, e]) => s < hi && e > lo));
    if (i < 0) i = ls.reduce((b, s, j) => (s.length < ls[b].length ? j : b), 0);
    ls[i].push([lo, hi]);
    return y + LANES[i];
  };
  for (const t of m.traffic || []) {
    if (t.from === UNKNOWN && at.has(t.to)) { // a dashed line from a "?" beside the agent
      const id = unknownID(t.to);
      if (has.has(id)) continue;
      has.add(id);
      out.push({ pts: qnodeSpot(at.get(t.to), at), radii: [], a: id, b: t.to, unknown: true });
      continue;
    }
    const key = `${t.from}>${t.to}`;
    if (has.has(key) || !at.has(t.from) || !at.has(t.to) || t.from === t.to) continue;
    has.add(key); has.add(`${t.to}>${t.from}`);
    const an = at.get(t.from), bn = at.get(t.to);
    const ax = an.x + T / 2, bx = bn.x + T / 2, ab = an.y + T, bb = bn.y + T;
    if (Math.abs(an.y - bn.y) < T / 2) {
      const y = lane(Math.max(ab, bb), ax, bx);
      out.push(mkPipe(t.from, t.to, [{ x: ax, y: ab }, { x: ax, y }, { x: bx, y }, { x: bx, y: bb }]));
    } else {
      // The higher agent's line goes down the free column beside it, then along under the lower
      // agent's row: the long run stays under the lower row, clear of the buses above it.
      const up = an.y < bn.y ? an : bn, lo = up === an ? bn : an;
      const ux = up.x + T / 2, lx = lo.x + T / 2, ub = up.y + T, lb = lo.y + T;
      const want = lo.x > up.x ? up.x + T + 11 : up.x - 11; // off the gap's centre, where gutter lanes run
      const gx = clearX(at, hier, ub + LANES[0], lb + LANES[0], want);
      const yu = lane(ub, ux, gx), yl = lane(lb, gx, lx);
      const pts = [{ x: ux, y: ub }, { x: ux, y: yu }, { x: gx, y: yu }, { x: gx, y: yl }, { x: lx, y: yl }, { x: lx, y: lb }];
      out.push(mkPipe(t.from, t.to, up === an ? pts : pts.reverse()));
    }
  }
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

/** pipePath: a pipe's drawn path, the website's rounded() (gen.py rpipe()): straight runs and a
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
 * The comet's motion, from the agent map board (agents-deck-design/agent-map/gen.py WEB and
 * comets()). Lengths are in map units, widths in screen pixels.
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

// ---- the legend: what the tiles, lines and marks mean (agent map board MAP-07) -----------------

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

const LEGEND_K = 3; // the board draws its sample lines 3x and shows them at a third (build.py legend)
const LEGEND_TILE = 64; // a sample tile's width (build.py legend, mt)
// The board's help button glyph (gen.py SVGI help), 20 px on the button.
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
  { label: 'reports to', kind: 'pipe' }, { label: 'sent', kind: 'sent' }, { label: 'back', kind: 'back' },
  { label: 'unknown sender', kind: 'unknown' }, { label: '1 an hour', kind: 1 }, { label: '2–5 an hour', kind: 2 }, { label: '6+ an hour', kind: 3 },
];

/** @type {LegendMark[]} */
const LEGEND_MARKS = [
  { label: 'stuck', html: `<span class="mlg-fg">${CLOCK}</span>` },
  { label: 'error', html: '<span class="mlg-fg ring"></span>' },
  { label: 'orphan', html: '<span class="mlg-fg q">?</span>' },
];

/** legendLink: one sample line, 64 x 20, as the board draws it: the pipe, and comets held still
 * in the map's colours (MOTION). @param {string|number} kind @returns {string} SVG markup */
function legendLink(kind) {
  const K = LEGEND_K, M = MOTION.comet, w = 64 * K, h = 20 * K, y = h / 2;
  const x0 = kind === 'unknown' ? 18 * K : 2 * K, len = w - 2 * K - x0;
  const d = `M${x0} ${y}H${w - 2 * K}`;
  const gap = Math.ceil(len) + M.tail + 40;
  // A comet with its head's front at distance at along the line (gen.py comets, frozen).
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
  return `<svg width="64" height="20" viewBox="0 0 ${w} ${h}" overflow="visible" aria-hidden="true"><path d="${d}" fill="none" stroke="${PIPE}" stroke-width="${LINE_PX * K}"/>${marks}${qn}</svg>`;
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

// MapTip: what a tile doesn't already show, drawn rather than written, while the pointer rests on
// a working, waiting or erroring agent. From the agent map board MAP-08 (agents-deck-design/
// agent-map build.py, "the hover tooltip"). It sits 26 px right of the tile, its arrow at the
// tile's middle; it takes no pointer events, and hides while a drag, a pan or a marquee runs.

/**
 * Someone the hovered agent talked to in the last hour (from GET /v1/map "traffic").
 * @typedef {Object} TipTalk
 * @property {string} id  the other agent
 * @property {'in' | 'out'} dir  the latest message's way: out, sent by the hovered agent
 * @property {string} last  when, RFC 3339
 */

// The tooltip's icons (MAP-08's TI), drawn as the map's toolbar icons are.
const TIP_ICON = {
  term: '<rect x="3.5" y="4.5" width="17" height="15" rx="1"></rect><path d="M7.5 9.5l3 2.5-3 2.5M12.5 15h4"></path>',
  send: '<path d="M4 12l16-7-5 15-3-6z"></path><path d="M12 14l8-9"></path>',
  stop: '<rect x="6.5" y="6.5" width="11" height="11" rx="1" fill="currentColor"></rect>',
  reply: '<path d="M10 7L5 12l5 5"></path><path d="M5 12h9a5 5 0 0 1 5 5v1"></path>',
  restart: '<path d="M19 12a7 7 0 1 1-2.1-5"></path><path d="M19 4.5V9h-4.5"></path>',
  locate: '<circle cx="12" cy="12" r="3"></circle><path d="M12 3v3M12 18v3M3 12h3M18 12h3"></path>',
};
/** @param {keyof typeof TIP_ICON} n @param {number} [s] */
const tipIcon = (n, s = 20) => `<svg width="${s}" height="${s}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${TIP_ICON[n]}</svg>`;
const TIP = {
  gap: 26, // from the tile's edge to the tooltip, screen px
  lift: 120, // the tooltip's top above the tile's middle (its arrow points there)
  width: 400,
  margin: 8, // kept clear of the map's edges
  talks: 4, // who it talked to: as many as fit on one row
  kids: 6, // its reports: as many as fit on the reporting line
  ring: 20, // the wait ring's radius
  stuckMs: 30 * 60 * 1000, // the deck's default "stuck after": the wait ring is full then
  bridgeMs: 350, // the pointer may leave the tile this long, on its way into the tooltip
};
// What each action icon does, as its button says it.
const TIP_LABEL = { locate: 'Show it in the middle of the map', term: 'Open its terminal', send: 'Send it a prompt', stop: 'Stop this turn', restart: 'Restart it on the same conversation', reply: 'Answer in your own words' };
// Shown for these statuses only: the rest have nothing the tile doesn't show.
const TIP_STATUS = new Set(['running', 'waiting', 'error']);

class MapTip {
  /** @param {AgentMap} map */
  constructor(map) {
    this.map = map;
    this.id = '';
    this.box = el('div', { class: 'maptip', role: 'dialog', 'aria-label': 'The agent, and what you can do', hidden: true });
    map.cv.append(this.box);
    this.bridge = 0; // the timer that hides it once the pointer has left both the tile and the tooltip
    const cv = map.cv;
    cv.addEventListener('pointermove', (e) => {
      if (e.pointerType === 'touch') return;
      if (this.box.contains(e.target)) { this.hold(); return; } // in the tooltip: it stays, and its icons work
      const n = this.busy() ? null : e.target.closest?.('.mnode');
      const id = n && cv.contains(n) && !n.closest('.maplegend') ? n.dataset.id : '';
      if (id) { this.hold(); this.show(id); } else if (this.id) this.later(); // off the tile: a moment to reach the tooltip
    });
    this.box.addEventListener('pointerleave', () => this.later());
    cv.addEventListener('pointerleave', () => this.later());
    for (const ev of ['pointerdown', 'wheel', 'contextmenu']) cv.addEventListener(ev, (e) => { if (!this.box.contains(e.target)) { this.hold(); this.show(''); } }, { passive: true });
  }

  /** hold keeps the tooltip open. */
  hold() { clearTimeout(this.bridge); this.bridge = 0; }

  /** later hides the tooltip after the bridge time, unless the pointer gets back onto it or its tile. */
  later() {
    if (this.bridge) return;
    this.bridge = setTimeout(() => { this.bridge = 0; this.show(''); }, TIP.bridgeMs);
  }

  /** act runs an action icon for the agent the tooltip shows. @param {keyof typeof TIP_ICON} what */
  async act(what) {
    const m = this.map, id = this.id;
    const a = m.deps.agents().find((x) => x.id === id);
    if (!a) return;
    const name = a.title || a.folder || 'the agent';
    const post = (path, body) => m.deps.api('POST', path, body || {});
    const q = encodeURIComponent(id);
    try {
      if (what === 'locate') {
        const n = m.data.nodes.find((x) => x.id === id);
        if (n) m.center({ x: n.x + T / 2, y: n.y + T / 2 }, m.s);
        return;
      }
      if (what === 'send' || what === 'reply') { this.show(''); m.deps.open(id); return; }
      if (what === 'term') { await post(`/v1/agents/${q}/focus`); m.deps.toast(`Opened ${name}'s terminal`); return; }
      if (what === 'stop') { await post(`/v1/agents/${q}/interrupt`); m.deps.toast(`Stopped ${name}'s turn`); return; }
      if (what === 'restart') { await post(`/admin/v1/agents/${q}/restart`); m.deps.toast(`Restarting ${name}`); }
    } catch (e) {
      m.deps.toast(`That didn't work for ${name}: ${e.message}`, true);
    }
  }

  /** answer picks one of a waiting agent's answers. @param {string} key */
  async answer(key) {
    const m = this.map, id = this.id;
    const a = m.deps.agents().find((x) => x.id === id);
    if (!a?.waiting) return;
    try {
      await m.deps.api('POST', `/v1/agents/${encodeURIComponent(id)}/answer`, { promptId: a.waiting.id, key });
      m.deps.toast(`Answered ${key} for ${a.title || a.folder || 'the agent'}`);
    } catch (e) {
      m.deps.toast(`The answer didn't go: ${e.message}`, true);
    }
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
    const node = this.map.data.nodes.find((n) => n.id === this.id);
    const tile = this.map.nodes.get(this.id);
    if (!a || !node || !tile || !TIP_STATUS.has(a.status) || this.busy()) {
      tile?.classList.remove('tiphov');
      this.box.hidden = true;
      this.sig = '';
      return;
    }
    tile.classList.add('tiphov');
    // Drawn again only when something in it changed: the pets keep moving.
    const talks = a.status === 'running' ? this.talks(a.id) : [];
    const frac = a.status === 'waiting' ? this.waited(a, node) : 0;
    const kids = this.kidsOf(node.id);
    const pose = (id) => this.map.nodes.get(id)?.querySelector(':scope > .tile .spr')?.dataset.pose || '';
    const keys = (a.waiting?.options || []).map((o, i) => String(o.key || i + 1)); // the deck always sends a key; its place is the fallback
    const sig = JSON.stringify([this.id, a.status, a.title || a.folder, node.parent, node.orphan, keys, frac.toFixed(2),
      talks.map((t) => [t.id, t.dir, pose(t.id)]), kids.map((k) => [k, pose(k)]), pose(node.parent), pose(node.id)]);
    if (sig === this.sig && !this.box.hidden) { this.place(); return; }
    this.sig = sig;
    const parts = [el('div', { class: 'tp-name', text: a.title || a.folder || 'agent' }), this.lineage(node, kids)];
    if (a.status === 'running') parts.push(this.talked(talks), this.acts(['locate', 'term', 'send', 'stop']));
    else if (a.status === 'waiting') parts.push(el('div', { class: 'tp-row' }, this.waitRing(frac), this.choices(keys)), this.acts(['locate', 'term', 'send']));
    else parts.push(el('div', { class: 'tp-row' }, el('div', { class: 'tp-err', html: `<span class="tp-ering"></span><span class="tp-tool">${tipIcon('term', 26)}<i></i></span>` })), this.acts(['locate', 'term', 'restart'], 'restart'));
    this.box.replaceChildren(...parts);
    this.box.hidden = false;
    this.place();
  }

  // place puts the tooltip beside its tile (the map calls it after each frame). It goes to the
  // tile's left when the right has no room, and stays inside the map, its arrow still on the tile.
  place() {
    if (this.box.hidden) return;
    const tile = this.map.nodes.get(this.id);
    if (!tile || this.busy()) { this.show(''); return; }
    const r = tile.getBoundingClientRect(), c = this.map.cv.getBoundingClientRect();
    const h = this.box.offsetHeight;
    let left = r.right - c.left + TIP.gap;
    const flip = left + TIP.width > c.width - TIP.margin && r.left - c.left - TIP.gap - TIP.width >= TIP.margin;
    if (flip) left = r.left - c.left - TIP.gap - TIP.width;
    const want = r.top + r.height / 2 - c.top - TIP.lift;
    const top = Math.max(TIP.margin, Math.min(want, c.height - TIP.margin - h));
    this.box.classList.toggle('flip', flip);
    this.box.style.setProperty('left', `${Math.round(left)}px`);
    this.box.style.setProperty('top', `${Math.round(top)}px`);
    this.box.style.setProperty('--tp-arrow', `${Math.round(Math.max(10, Math.min(h - 24, TIP.lift - 7 + want - top)))}px`);
  }

  /** pet: an agent's pet (or critter) as its map tile draws it now, w px wide. @param {string} id @param {number} w */
  pet(id, w) {
    const spr = this.map.nodes.get(id)?.querySelector(':scope > .tile .spr');
    const p = el('span', { class: 'tp-pet', vars: { '--tp-w': `${w}px` } });
    if (spr) {
      const c = /** @type {HTMLElement} */ (spr.cloneNode(true));
      c.classList.remove('off');
      p.append(c);
    }
    return p;
  }

  /** kidsOf: the agents that report to id, as many as the line has room for. @param {string} id */
  kidsOf(id) {
    return this.map.data.nodes.filter((k) => k.parent === id && this.map.nodes.has(k.id)).slice(0, TIP.kids).map((k) => k.id);
  }

  /** lineage: up to its lead, down to its reports, in the map's pipes. @param {MapNode} n @param {string[]} kids */
  lineage(n, kids) {
    const pipe = () => el('i', { class: 'tp-pipe' });
    const line = el('div', { class: 'tp-line' });
    const lead = n.parent && this.map.nodes.has(n.parent) ? n.parent : '';
    // The top agent has nobody above it: its line starts with itself.
    if (lead) line.append(this.pet(lead, 34), pipe());
    else if (n.parent || n.orphan) line.append(el('span', { class: 'tp-q', text: '?' }), pipe());
    line.append(el('span', { class: 'tp-me' }, this.pet(n.id, 44)));
    if (kids.length) line.append(pipe(), el('span', { class: 'tp-kids' }, ...kids.map((k) => this.pet(k, 28))));
    return line;
  }

  /** talks: who it talked to in the last hour, latest first. @param {string} id @returns {TipTalk[]} */
  talks(id) {
    /** @type {Map<string, TipTalk>} */
    const by = new Map();
    for (const t of this.map.data.traffic || []) {
      if (!t.count1h || (t.from !== id && t.to !== id)) continue;
      const other = t.from === id ? t.to : t.from;
      if (other === id || !this.map.nodes.has(other)) continue; // the web, a board, an unknown sender
      const was = by.get(other);
      if (!was || t.last > was.last) by.set(other, { id: other, dir: t.from === id ? 'out' : 'in', last: t.last });
    }
    return [...by.values()].sort((x, y) => (x.last < y.last ? 1 : -1)).slice(0, TIP.talks);
  }

  /** talked: each one's pet, and a comet that says which way it went. @param {TipTalk[]} list */
  talked(list) {
    return el('div', { class: 'tp-talk' }, ...list.map((t) => el('span', { class: 'tp-tk' }, this.pet(t.id, 30), el('i', { class: `tp-cm ${t.dir}` }))));
  }

  /** waited: how far a waiting agent is toward "stuck", 0 to 1. @param {DeckAgent} a @param {MapNode} n */
  waited(a, n) {
    const since = Date.parse(a.statusSince || '');
    return n.stuck ? 1 : Number.isFinite(since) ? Math.max(0, Math.min(1, (Date.now() - since) / TIP.stuckMs)) : 0;
  }

  /** waitRing: how long it has waited, as an hourglass filling its ring (no time written). @param {number} frac */
  waitRing(frac) {
    const r = TIP.ring, c = 2 * Math.PI * r;
    return el('span', { class: 'tp-wait', html: `<svg width="52" height="52" viewBox="0 0 52 52" aria-hidden="true"><circle cx="26" cy="26" r="${r}" fill="none" stroke="#34322D" stroke-width="5"/>`
      + `<circle cx="26" cy="26" r="${r}" fill="none" stroke="#FF4D00" stroke-width="5" stroke-dasharray="${(c * frac).toFixed(1)} ${c.toFixed(1)}" transform="rotate(-90 26 26)"/>`
      + '<path d="M20 16h12M20 36h12M21 16c0 5 5 6 5 10s-5 5-5 10M31 16c0 5-5 6-5 10s5 5 5 10" fill="none" stroke="#E8E4DC" stroke-width="1.8" stroke-linecap="round"/></svg>' });
  }

  /** choices: a key per answer it offers, then reply. @param {string[]} keys */
  choices(keys) {
    return el('div', { class: 'tp-ch' },
      ...keys.map((k) => el('button', { type: 'button', class: 'tp-key', text: k, title: `Answer ${k}`, 'aria-label': `Answer ${k}`, onclick: () => this.answer(k) })),
      this.button('reply', 'hot'));
  }

  /** button: one action icon. @param {keyof typeof TIP_ICON} n @param {string} [cls] */
  button(n, cls = '') {
    return el('button', { type: 'button', class: `tp-b ${cls}`.trim(), title: TIP_LABEL[n], 'aria-label': TIP_LABEL[n], html: tipIcon(n), onclick: () => this.act(n) });
  }

  /** acts: what can be done to it, as icons. @param {(keyof typeof TIP_ICON)[]} items @param {string} [hot] */
  acts(items, hot) {
    return el('div', { class: 'tp-acts' }, ...items.map((n) => this.button(n, n === hot ? 'hot' : '')));
  }
}

// ---- the map ----------------------------------------------------------------------------------

export class AgentMap {
  /** @param {HTMLElement} root @param {MapDeps} deps */
  constructor(root, deps) {
    this.deps = deps;
    /** @type {MapData} */
    this.data = { view: { name: 'Desk', zoom: 1, center: { x: 0, y: 0 } }, nodes: [], lines: [], traffic: [] };
    this.s = 1; this.tx = 0; this.ty = 0; // the transform: screen = map * s + t
    /** @type {MapCamera} the camera the canvas was last drawn at */
    this.drawn = { s: 1, tx: 0, ty: 0 };
    this.moving = false; // a wheel gesture is on: frames only move the layers
    this.lit = ''; // the tile under the pointer: its faint pipes are drawn in the pipe colour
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
      this.arrangeBtn = btn('Re-arrange: every tile you haven\'t moved goes back in order', ICON.arrange, () => this.arrange()),
      this.wallBtn = btn('Wall: full screen, for a screen on the wall (Esc leaves)', ICON.wall, () => this.setWall(!this.wall)));
    this.wallBtn.setAttribute('aria-pressed', 'false');
    this.arrangeBtn.classList.add('maparr');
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
    this.picker = el('div', { class: 'mappick', role: 'dialog', 'aria-label': 'Who it reports to', hidden: true });
    this.menu.addEventListener('keydown', (e) => { if (e.key === 'Escape') { e.preventDefault(); this.closeMenus(); this.cv.focus({ preventScroll: true }); } });
    this.cv.append(this.canvas, this.world, this.marq, this.selbox, this.linkSvg, tools, zoom, this.hint, this.menu, this.picker);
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
    // Team names for the tags: read again with each map (the team file changes rarely; this is one small GET).
    this.deps.api('GET', '/v1/teams').then((f) => {
      /** @type {TeamFileBody} */
      this.teamFile = f || {};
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
      box.style.transform = `translate(${q.x}px, ${q.y}px)`;
    }
    for (const [id, box] of this.nodes) {
      if (!seen.has(id)) { box.remove(); this.nodes.delete(id); this.sel.delete(id); this.looks.delete(id); }
    }
    this.hint.hidden = this.deps.hasProjects() || !this.data.nodes.length;
    const known = new Set(this.data.nodes.map((n) => n.id));
    if ([...agents.keys()].some((id) => !known.has(id))) this.deps.reload();
    this.tip?.refresh();
    this.schedule();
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
    let grid = 24 * this.s; // the dot grid thins out far away rather than turning to noise
    while (grid < 12) grid *= 2;
    this.cv.style.backgroundSize = `${grid}px ${grid}px`;
    this.cv.style.backgroundPosition = `${this.tx}px ${this.ty}px`;
    if (this.moving) { this.follow(); return; }
    this.world.classList.toggle('lod1', this.s < CHIP_ZOOM && this.s >= 0.25); // chips below 40%: full tiles at a wide fleet's fit
    this.world.classList.toggle('lod2', this.s < 0.25);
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
    const hier = hierarchyPipes(this.data, at);
    const half = (id) => this.looks.get(id) === 'half';
    this.pipes = [...hier, ...trafficPipes(this.data, at, hier)];
    // Faint pipes go into one path stroked once, and the hovered tile's into another in the pipe
    // colour: where their shared route overlaps, it is one line, never the sum of them.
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
      if (p.unknown) this.drawUnknown(c, p, half(p.b)); else strokePipe(c, p);
    }
    this.drawComets(c);
    this.tip?.place();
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
      // Colour says direction only: orange along the line (lead to report, or the way its first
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
    if (!this.comets.length) return;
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

  /** arrange puts every tile nobody moved by hand back in the automatic layout, and fits the map
   * to it. Tiles you moved stay where you put them. */
  async arrange() {
    try {
      await this.deps.api('PUT', `/v1/map/views/${encodeURIComponent(this.data.view.name)}`, { arrange: true });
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
      this.deps.api('PUT', `/v1/map/views/${encodeURIComponent(this.data.view.name)}`, { zoom: this.s, center: c }).catch(() => {});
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

  // placeSelbox: a box with handles around two or more selected agents, in screen pixels.
  /** @param {Map<string, MapNode>} at */
  placeSelbox(at) {
    const ns = [...this.sel].map((id) => at.get(id)).filter(Boolean);
    this.selbox.hidden = ns.length < 2;
    if (ns.length < 2) return;
    const pad = this.selTag ? 24 : 14, top = 30; // around the tiles and their project tags (a lit tag's ring needs more)
    const x0 = Math.min(...ns.map((n) => n.x)) - pad, y0 = Math.min(...ns.map((n) => n.y)) - top;
    const x1 = Math.max(...ns.map((n) => n.x + T)) + pad, y1 = Math.max(...ns.map((n) => n.y + T)) + pad;
    Object.assign(this.selbox.style, { left: `${x0 * this.s + this.tx}px`, top: `${y0 * this.s + this.ty}px`, width: `${(x1 - x0) * this.s}px`, height: `${(y1 - y0) * this.s}px` });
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
      if (e.target.closest('.mapbar, .maphint, .maplegend, .mapmenu, .mappick, .maptip')) return;
      this.closeMenus();
      const p = local(e);
      const node = e.target.closest('.mnode');
      e.preventDefault();
      cv.focus({ preventScroll: true, focusVisible: false });
      cv.setPointerCapture(e.pointerId);
      if (e.button === 0 && e.altKey && node && !this.wall && this.tool !== 'hand' && !this.space) {
        // Option drag: a line from this tile to the one it should report to.
        this.drag = { kind: 'link', id: node.dataset.id, from: p };
        node.classList.add('linkfrom');
        this.linkTo(p, p);
      } else if (e.button === 1 || this.tool === 'hand' || this.space || this.wall) {
        this.drag = { kind: 'pan', from: p, t: { x: this.tx, y: this.ty } };
      } else if (node) {
        const id = node.dataset.id, was = this.sel.has(id);
        // On a project tag: every tile with that tag, then the same move. A click leaves them selected.
        const tag = e.target.closest('.ptag') ? node.dataset.tag : '';
        if (tag) { this.select(this.projectTiles(tag), false, tag); cv.classList.add('tagdrag'); }
        else if (!this.sel.has(id)) this.select([id], e.shiftKey);
        // Shift on a selected agent takes it out on a click, but a drag moves it with the rest.
        this.drag = { kind: 'move', from: toMap(p), d: { x: 0, y: 0 }, moving: new Set(this.sel), id, toggle: !tag && e.shiftKey && was && this.sel.size > 1, open: !tag && !e.shiftKey };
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
    });
    cv.addEventListener('pointermove', (e) => {
      const d = this.drag;
      if (!d) return;
      const p = local(e);
      if (d.kind === 'pan') {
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
        d.d = { x: q.x - d.from.x, y: q.y - d.from.y };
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
      cv.classList.remove('tagdrag');
      if (d.kind === 'pan') this.saveView();
      if (d.kind === 'link') {
        this.linkSvg.classList.add('off');
        this.nodes.get(d.id)?.classList.remove('linkfrom');
        if (d.over) { this.nodes.get(d.over)?.classList.remove('linkto'); this.relink(d.id, d.over); }
      }
      if (d.kind === 'move') {
        for (const id of d.moving) this.nodes.get(id)?.classList.remove('lift');
        for (const g of d.ghosts) g.remove();
        if (Math.hypot(d.d.x, d.d.y) * this.s > 3) {
          this.pending = null; // read before the drop
          this.drop(d.moving, d.d);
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
    // Hovering a tile lights its faint pipes (a parent by default); the top agent's, all of them.
    const hover = (e) => {
      const id = e.type === 'pointerout' ? '' : e.target.closest('.mnode')?.dataset.id || '';
      if (id === this.lit) return;
      this.lit = id;
      if (this.pipes?.some((p) => p.faint)) this.schedule();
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
      else if (e.key === 'Escape') { if (this.wall) this.setWall(false); else if (!this.menu.hidden || !this.picker.hidden) this.closeMenus(); else this.select([], false); }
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

  // ---- who reports to whom: set from the map, saved to the team file -------------------------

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

  /** defaultParent: who id reports to with no reportsTo entry: its team's lead, or the top agent
   * ("" for none). @param {string} id */
  defaultParent(id) {
    const f = this.teamFile || {};
    for (const t of f.teams || []) if ((t.members || []).includes(id)) return t.lead;
    return id === f.root ? '' : f.root || '';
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
    const root = id === this.teamFile?.root;
    const item = el('button', { type: 'button', role: 'menuitem', class: 'mapmi', text: 'Reports to…', disabled: root,
      title: root ? 'The top agent reports to nobody' : 'Choose the agent it reports to', onclick: () => this.openPicker(id, p) });
    this.menu.replaceChildren(el('div', { class: 'mapmh', text: this.titleOf(id) }), item);
    this.place(this.menu, p);
    item.focus({ preventScroll: true });
  }

  /** openPicker: the list of agents id can report to, with a filter box. @param {string} id @param {MapPoint} p */
  openPicker(id, p) {
    this.closeMenus();
    const node = this.data.nodes.find((n) => n.id === id);
    const cur = node?.parent || '';
    const def = this.defaultParent(id);
    const filter = el('input', { type: 'text', class: 'mappf', placeholder: 'Find an agent', 'aria-label': 'Find an agent', spellcheck: 'false', autocomplete: 'off' });
    const list = el('div', { class: 'mappl', role: 'listbox' });
    const choose = (to) => { this.closeMenus(); this.cv.focus({ preventScroll: true }); this.relink(id, to); };
    const others = this.data.nodes.filter((n) => n.id !== id && !n.gone).map((n) => ({ id: n.id, title: this.titleOf(n.id) }))
      .sort((a, b) => a.title.localeCompare(b.title));
    const fill = () => {
      const q = filter.value.trim().toLowerCase();
      const rows = [];
      if (!q) {
        const label = def ? `Back to the default: ${this.titleOf(def)}` : 'Nobody';
        rows.push(el('button', { type: 'button', role: 'option', class: `mappo dflt${this.teamFile?.reportsTo?.[id] ? '' : ' cur'}`, text: label,
          title: 'Removes the choice made by hand', onclick: () => choose('') }));
      }
      for (const o of others) {
        if (q && !o.title.toLowerCase().includes(q) && !o.id.includes(q)) continue;
        rows.push(el('button', { type: 'button', role: 'option', class: `mappo${o.id === cur ? ' cur' : ''}`, onclick: () => choose(o.id) },
          el('span', { text: o.title }), el('small', { text: o.id })));
      }
      if (!rows.length) rows.push(el('div', { class: 'mappe', text: 'No agent matches' }));
      list.replaceChildren(...rows);
    };
    filter.addEventListener('input', fill);
    filter.addEventListener('keydown', (e) => {
      if (e.key === 'Escape') { e.preventDefault(); this.closeMenus(); this.cv.focus({ preventScroll: true }); }
      else if (e.key === 'Enter') { e.preventDefault(); list.querySelector('.mappo:not(.dflt)')?.click(); }
      else if (e.key === 'ArrowDown') { e.preventDefault(); list.querySelector('.mappo')?.focus(); }
    });
    list.addEventListener('keydown', (e) => {
      const at = /** @type {HTMLElement} */ (e.target);
      if (e.key === 'Escape') { e.preventDefault(); this.closeMenus(); this.cv.focus({ preventScroll: true }); }
      else if (e.key === 'ArrowDown') { e.preventDefault(); /** @type {HTMLElement} */ (at.nextElementSibling)?.focus(); }
      else if (e.key === 'ArrowUp') { e.preventDefault(); const prev = /** @type {HTMLElement} */ (at.previousElementSibling); if (prev) prev.focus(); else filter.focus(); }
    });
    fill();
    this.picker.replaceChildren(el('div', { class: 'mapmh', text: `${this.titleOf(id)} reports to` }), filter, list);
    this.place(this.picker, p);
    filter.focus({ preventScroll: true });
  }

  /** relink saves who id reports to: the team file's reportsTo[id] = to, or no entry for "" (back to
   * the default). The server checks the whole file and refuses a loop; the map comes back with
   * event: map. @param {string} id @param {string} to */
  async relink(id, to) {
    const who = this.titleOf(id);
    try {
      /** @type {TeamFileBody} */
      const f = (await this.deps.api('GET', '/v1/teams')) || {};
      f.version = f.version || 1;
      f.reportsTo = { ...(f.reportsTo || {}) };
      if (to) f.reportsTo[id] = to; else delete f.reportsTo[id];
      await this.deps.api('PUT', '/v1/teams', f);
      this.teamFile = f;
      const lead = to || this.defaultParent(id);
      this.deps.toast(lead ? `${who} now reports to ${this.titleOf(lead)}` : `${who} reports to nobody now`);
      this.deps.reload();
    } catch (e) {
      this.deps.toast(`Couldn't change who ${who} reports to: ${e.message || e}`, true);
    }
  }

  /** @param {string} id */
  agentOn(id) { return this.deps.agents().some((a) => a.id === id); }

  // drop saves a move once, when the drag ends: only the nodes that moved.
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
  arrange: svgI('<rect x="3.5" y="3.5" width="7" height="7"/><rect x="13.5" y="3.5" width="7" height="7"/><rect x="3.5" y="13.5" width="7" height="7"/><rect x="13.5" y="13.5" width="7" height="7"/>'),
  wall: svgI('<rect x="3" y="4.5" width="18" height="12" rx="1"/><path d="M8.5 20h7M12 16.5V20"/>'),
  light: svgI('<circle cx="12" cy="12" r="4"/><path d="M12 3v2M12 19v2M3 12h2M19 12h2M5.6 5.6l1.4 1.4M17 17l1.4 1.4M5.6 18.4 7 17M17 7l1.4-1.4"/>'),
  help: svgI('<circle cx="12" cy="12" r="9"/><path d="M9.6 9.3a2.5 2.5 0 0 1 4.8.9c0 1.7-2.4 2.1-2.4 3.6M12 17h.01"/>'),
  minus: svgI('<path d="M6 12h12"/>'),
  plus: svgI('<path d="M6 12h12M12 6v12"/>'),
};
