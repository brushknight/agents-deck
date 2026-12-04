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
// The map's grid: a fifth of a tile. The background's dots sit on it, and a dragged tile lands on it.
const GRID = T / 5;
// The pipes run on half the grid (gen.py with AGENTMAP_GRID=1): every lane, bundle and corner the
// router lays out is set from these two.
const GAP = GRID / 2; // between bundled pipes: a bundle's lanes land on 12 points
const R0 = GRID / 2; // a pipe's corner; nested corners grow by GAP (12, 24, 36), so they stay concentric
const CHIP_ZOOM = 0.4; // below this zoom, tiles turn into name chips (when CHIPS is on)
/** Far-zoom chips and dots. Off: full tile cards at every zoom. One switch, so chips can come back. */
const CHIPS = false;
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
 * @property {boolean} [faint]  to a parent by default: drawn faint, on its lead's bus
 * @property {boolean} [traffic]  a route two agents' messages took (trafficPipes), not a hierarchy line
 * @property {boolean} [ride]  a traffic route along lines already drawn (two reports of one lead): never
 *   drawn itself, only the path its comets take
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
// A bunch laid out as a block under its lead (MAP-14, build10.py compact2(): its reports in
// columns either side of a centre channel, the lead centred over the channel) is fed as MAP-14
// feeds it. Every report has a pipe of its own, all in one bundle under the lead, GAP apart. The
// first row's are plain drops, as above. The others run straight down the channel (the trunk) and
// turn once, with a corner of R0, into their report's inner edge at its middle: the right edge of a
// tile on the left, the left edge of one on the right. Left to right the trunk holds the left side
// by row, the earliest row outermost, then the right side mirrored, so a pipe leaving the trunk is
// always outside the ones going on: none crosses another or a tile. A block of more than one column
// a side turns above its row instead, onto the tile's top, the farthest tile turning highest. A
// block is found from the tiles alone (blockPipes). A block with no centre channel keeps MAP-14's
// first routing, down its outer sides (blockRails).
//
// A parent by default (an agent the team file doesn't name reports to the top agent) is drawn
// faint, on a bus: one faint line across the channel above each row that has such reports, just
// over their tags, each report's branch peeling off it into its top with a corner of R0, in x
// order; the lines are fed by one trunk down the corridors, which leaves the top agent as one more
// pipe of its bundle. Where the reports sit among other leads' bunches the top agent gets one bus
// per stretch between its other reports (busesOf). Each report still has a pipe of its own, along
// the bus: they are stroked as one path, so the bus reads as one faint line, and hovering a tile
// (or the top agent) draws its pipe in the pipe colour.
//
// No two pipes cross where it can be helped: a channel (the space between two rows) is crossed by
// a pipe without crossing the pipes already there only when it stays clear of their span
// (crosses), and the bus's trunk and every pipe down a corridor take the corridors that cross the
// fewest (CROSS_COST outweighs any detour). Lanes the bus's trunk takes are kept from the others.

const TAG_H = 26; // the project tag above a tile, and a little air
// A bundle's first run is 2 * GAP under the lead it leaves (MAP-GOLD, RUN0 24): its corner centres
// sit GAP under the lead.
const DROP = GAP; // under a lead
const DROP_TOP = GAP; // under the top agent
const ROW_GAP = GRID * 3; // between rows when nothing says otherwise (the grid layout's RG)
// A corridor's lanes keep at least this far from the tiles beside them. Lanes land on GAP points
// when they have the room, so on the grid the nearest lane is GAP from a tile; LANE_PAD is how close
// one comes when a corridor is short of room (one lane down a gap of GRID still fits).
const LANE_PAD = GAP / 2;
const EDGE = 0; // a bundle's outer lanes leave a tile right at its corners (MAP-GOLD: -60 to +60)
// A bundle takes this many lanes on its lead's bottom, GAP apart, corners included: 11 on a tile of
// 120. Past that, the farthest pipes leave the lead's sides (bundle).
const MAX_LANES = Math.floor((T - 2 * EDGE) / GAP) + 1;
// A bundle's runs stay this far above the tops of the row under it: clear of its project tags.
// With 72 between rows, three runs deep reach 24 + 2 * 12 = 48: 24 above the row.
const RUN_FLOOR = GRID;
// A bus to reports by default runs this far over their row (MAP-GOLD: 48), and each report's
// branch leaves it square, so the bus reads as one line with T junctions.
const BUS_UP = 2 * GRID;
const MIN_SPACE = 3; // the closest two pipes come, when a bundle or a corridor is short of room
// A traffic route of its own runs in the gap under a row, on a lane of the half grid (MAP-GOLD, row
// b), the first of these that no hierarchy run or other route takes there: the gap's middle first,
// and all clear of the tags over the next row (ROW_GAP - TAG_H under the row).
const LANES = [3 * GAP, 2 * GAP, GAP];
const CROSS_COST = 5000; // a crossing costs more than any detour a route could take instead
const BUS_SPLIT_COST = 400; // a second bus from the top agent must save at least this much
// A block's pipes that turn above their row (more than one column a side, build10.py compact2())
// turn BRANCH_TOP under the row above, GAP apart.
const BRANCH_TOP = GAP;
// A block with no centre channel (MAP-14 r1, build10.py compact()) is fed down its sides instead:
// the first descent RAIL_EDGE out from the block and the next GAP further, running in across the
// channel above their row from RAIL_TOP under the row above, GAP apart.
const RAIL_EDGE = GRID;
const RAIL_TOP = GAP;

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
 * @property {MapPoint} at  where it leaves: a point on the lead's bottom, or on its side (past MAX_LANES)
 * @property {number} y  the height of its run; NaN: it goes straight down, with no run
 * @property {number} r  the radius of its first corner (the turn from the drop into the run)
 */

/** laneK: which lane of n, counted from the middle, the i-th of a bundle takes (gen.py bundle() on
 * the grid): an odd bundle is centred, an even one sits half a lane right, so every lane lands on a
 * GAP point when the centre does. @param {number} i @param {number} n @returns {number} */
const laneK = (i, n) => Math.floor(i - (n - 1) / 2 + 0.5);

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
  /** @type {FanSlot[]} */
  const slots = [];
  // Past MAX_LANES, the farthest pipes leave the lead's sides instead (MAP-GOLD, row a): one a side
  // at a time, GAP up from the bottom corner and GAP above the one before; being the highest they
  // run straight out and go farthest.
  const all = xs.map((x, i) => i).sort((i, j) => xs[i] - xs[j]);
  let lo = 0, hi = all.length - 1;
  const outL = [], outR = []; // farthest first
  for (let left = true; hi - lo + 1 > MAX_LANES; left = !left) {
    if (left && xs[all[lo]] < px - T / 2) outL.push(all[lo++]);
    else if (!left && xs[all[hi]] > px + T / 2) outR.push(all[hi--]);
    else if (!(xs[all[lo]] < px - T / 2) && !(xs[all[hi]] > px + T / 2)) break; // nowhere further out to go
  }
  // The farthest leaves highest, so it passes over the nearer ones' turns down.
  outL.forEach((i, j) => { const y = pb - (outL.length - j) * GAP; slots[i] = { at: { x: px - T / 2, y }, y, r: 0 }; });
  outR.forEach((i, j) => { const y = pb - (outR.length - j) * GAP; slots[i] = { at: { x: px + T / 2, y }, y, r: 0 }; });
  const order = all.slice(lo, hi + 1), n = order.length;
  const at = (s) => order.map((i, k) => px + laneK(k, n) * s);
  const turns = (sx) => {
    const left = [], right = [];
    order.forEach((i, k) => { if (xs[i] < sx[k] - 0.5) left.push(k); else if (xs[i] > sx[k] + 0.5) right.push(k); });
    return [left, right.reverse()]; // outermost first, on both sides
  };
  let s = n > 1 ? Math.min(GAP, (T - 2 * EDGE) / (n - 1)) : GAP; // GAP up to MAX_LANES
  const [l0, r0] = turns(at(s));
  const deep = Math.max(l0.length, r0.length) - 1; // corners stacked under the innermost
  const room = top0 - RUN_FLOOR - pb - cOff - R0; // under the innermost run
  if (deep > 0 && deep * s > room) s = Math.max(MIN_SPACE, room / deep);
  const sx = at(s);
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
 * their tiles and clear of the stretches a bus's trunk holds there.
 * @param {Layer[]} layers @param {number} i @param {number} j
 * @param {Map<number, number[][]>} [held] layer -> the [left, right] stretches its trunks hold
 * @returns {number[][]} */
function corridors(layers, i, j, held) {
  const xs = layers.slice(i, j + 1).flatMap((l) => l.tiles).map((n) => [n.x, n.x + T]);
  for (let k = i; k <= j; k++) xs.push(...(held?.get(k) || []));
  xs.sort((p, q) => p[0] - q[0]);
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
 * Pipes already in one channel (the space above a layer), as another pipe through it sees them:
 * the stretch across they take.
 * @typedef {Object} Group
 * @property {string} p  their lead
 * @property {number} lo  their leftmost point in the channel
 * @property {number} hi  their rightmost
 * @property {number} dlo  a bus: its leftmost way down (a report's centre or its trunk)
 * @property {number} dhi  a bus: its rightmost
 * @property {boolean} bus  a bus's line: its lead's other pipes cross it only to go down inside [dlo, dhi]
 */

/** crosses: whether a pipe from lead p through a channel, in at u and out at v, has to cross the
 * pipes of g there: when its stretch across meets theirs. A lead's own pipes leave it in the order
 * they go (bundle), so of its own only a bus's line can be in the way.
 * @param {string} p @param {number} u @param {number} v @param {Group} g @returns {boolean} */
function crosses(p, u, v, g) {
  if (g.p === p) return g.bus && v > g.dlo - 1 && v < g.dhi + 1;
  return Math.max(u, v) > g.lo - 1 && Math.min(u, v) < g.hi + 1;
}

/** crossings: how many groups a pipe through channel k crosses. @param {Map<number, Group[]>} chans
 * @param {number} k @param {string} p @param {number} u @param {number} v @returns {number} */
function crossings(chans, k, p, u, v) {
  let n = 0;
  for (const g of chans.get(k) || []) if (crosses(p, u, v, g)) n++;
  return n;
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
 * @property {string} via  "down" (straight into its top), "lanes" (down corridors between the tiles first), "block" (down its block's side, MAP-14) or "side" (into its side)
 * @property {number} x  where the leg heads down after the fan's run: the report's centre, its first lane, or the gap beside it
 * @property {Pass[]} passes  via "lanes": one per block it crosses
 * @property {number} li  the layer of its report
 * @property {boolean} faint  to a parent by default
 */

/**
 * A run across between two rows, in a channel: from where a pipe comes down to where it goes on down.
 * @typedef {Object} Jog
 * @property {Leg} leg
 * @property {number} from
 * @property {number} to
 * @property {number} [y]  its height, once the channel is shared out
 */

/**
 * A bus: the faint pipes from one lead to its reports by default, on one line over each row of them.
 * @typedef {Object} Bus
 * @property {string} p  the lead
 * @property {BusRow[]} rows  top first
 * @property {boolean} first  its first line is the bundle's run, under the lead
 * @property {number} to  where it runs to in the lead's bundle; NaN: it goes straight down
 * @property {Leg[]} legs
 * @property {number} cost  what it crosses (CROSS_COST each) and the length of its lines
 */
/**
 * One line of a bus, over one row of its reports.
 * @typedef {Object} BusRow
 * @property {number} y  its height, BUS_UP over the row (the first, when it is the bundle's run: set there)
 * @property {number} x  where the trunk comes down into it; NaN on a first line
 * @property {number} li  the layer of its reports, for the channel groups
 * @property {Leg[]} legs
 */
/**
 * A box another pipe crosses the pipes in: a lead's fan or block from its bottom to its reports'
 * tops, a tile with its tag, or a line or descent of a bus laid before.
 * @typedef {Object} Zone
 * @property {number} lo
 * @property {number} hi
 * @property {number} top
 * @property {number} bottom
 */

/**
 * How a pipe to a lower row of a block gets there: down the block's side, then across above its row.
 * @typedef {Object} Rail
 * @property {number} x  where it goes down beside the block
 * @property {number} y  the height it runs in at, in the channel above its report's row
 */

/** blockRails: the fallback for a block with no centre channel (MAP-14 r1, build10.py compact()):
 * when a lead's reports (legs) lie in a block under it (rows of their own,
 * the first right under the lead, and no other tile in the box the block and its descents take),
 * the rails of the pipes to its lower rows, marking them "block"; also the groups the block's pipes
 * put into the channels, and the stretches its descents hold. The rows are the reports' own, not
 * the map's layers: rows of bunches side by side need not line up.
 * @param {string} p @param {Leg[]} legs @param {Layer[]} layers @param {Map<string, MapNode>} at
 * @param {number} lp @param {Map<Leg, Rail>} rails @param {Map<number, Group[]>} chans
 * @param {Map<number, number[][]>} held */
function blockRails(p, legs, layers, at, lp, rails, chans, held) {
  const ls = legs.filter((l) => l.via === 'down' || l.via === 'lanes');
  if (ls.length !== legs.length || !ls.length) return;
  const rows = rowsOf(ls.map((l) => l.n));
  if (rows.length < 2 || !ls.some((l) => l.li === lp && rows[0].includes(l.n))) return;
  const rowOf = new Map(rows.flatMap((r, i) => r.map((n) => [n.id, i])));
  const bx0 = Math.min(...ls.map((l) => l.n.x)), bx1 = Math.max(...ls.map((l) => l.n.x + T)), mid = (bx0 + bx1) / 2;
  const deep = ls.filter((l) => rowOf.get(l.n.id) > 0);
  const ri = (l) => rowOf.get(l.n.id);
  const right = deep.filter((l) => l.n.x + T / 2 >= mid).sort((a, b) => ri(a) - ri(b) || a.n.x - b.n.x);
  const left = deep.filter((l) => l.n.x + T / 2 < mid).sort((a, b) => ri(a) - ri(b) || b.n.x - a.n.x);
  const xr = right.map((l, j) => bx1 + RAIL_EDGE + j * GAP), xl = left.map((l, j) => bx0 - RAIL_EDGE - j * GAP);
  const lo = Math.min(bx0, ...xl) - LANE_PAD, hi = Math.max(bx1, ...xr) + LANE_PAD;
  const pb = at.get(p).y + T, bottom = Math.max(...ls.map((l) => l.n.y + T));
  const mine = new Set([p, ...ls.map((l) => l.n.id)]);
  if ([...at.values()].some((o) => !mine.has(o.id) && o.x < hi && o.x + T > lo && o.y < bottom && o.y + T > pb)) return;
  for (const [side, xs, sgn] of [[right, xr, 1], [left, xl, -1]]) {
    side.forEach((l, j) => { l.via = 'block'; l.x = xs[j]; });
    for (let r = 1; r < rows.length; r++) {
      const above = Math.max(...rows[r - 1].map((n) => n.y + T));
      const kk = side.filter((l) => ri(l) === r).sort((a, b) => sgn * (a.n.x - b.n.x));
      kk.forEach((l, j) => rails.set(l, { x: l.x, y: above + RAIL_TOP + j * GAP }));
    }
  }
  const last = Math.max(...ls.map((l) => l.li));
  for (let k = lp + 1; k <= last; k++) chans.set(k, [...(chans.get(k) || []), { p, lo, hi, dlo: lo, dhi: hi, bus: false }]);
  for (let k = lp; k < last; k++) held.set(k, [...(held.get(k) || []), [lo, bx0], [bx1, hi]]);
}

/** boxHit: whether the stretch from a to b (level or upright) runs through a tile or its tag, other
 * than those in skip. @param {MapPoint} a @param {MapPoint} b @param {Map<string, MapNode>} at
 * @param {Set<string>} skip @returns {boolean} */
function boxHit(a, b, at, skip) {
  const x0 = Math.min(a.x, b.x), x1 = Math.max(a.x, b.x), y0 = Math.min(a.y, b.y), y1 = Math.max(a.y, b.y);
  for (const o of at.values()) {
    if (skip.has(o.id)) continue;
    if (x1 > o.x - 0.5 && x0 < o.x + T + 0.5 && y1 > o.y - TAG_H - 0.5 && y0 < o.y + T + 0.5) return true;
  }
  return false;
}

/** cuts: whether two stretches, one level and one upright, cross inside both.
 * @param {MapPoint} a @param {MapPoint} b @param {MapPoint} c @param {MapPoint} d @returns {boolean} */
function cuts(a, b, c, d) {
  const h1 = Math.abs(a.y - b.y) < 0.5, h2 = Math.abs(c.y - d.y) < 0.5;
  if (h1 === h2) return false;
  const [h, v] = h1 ? [[a, b], [c, d]] : [[c, d], [a, b]];
  const x = v[0].x, y = h[0].y;
  return x > Math.min(h[0].x, h[1].x) + 0.5 && x < Math.max(h[0].x, h[1].x) - 0.5 && y > Math.min(v[0].y, v[1].y) + 0.5 && y < Math.max(v[0].y, v[1].y) - 0.5;
}

/** outRoute: the way from a block's trunk (down the channel at px, from the lead's bottom pb) to a
 * report of its lead out of the block (n): out of the channel across a gap between the block's rows,
 * or under its last row, then the shortest of: straight into the report's side, when its middle is
 * on that line; across to it and down onto its top; across to the gap beside it, then into its side
 * at its middle (MAP-GOLD-drag). Every stretch stays clear of tiles and tags. The route's first two
 * points are on the trunk (their x is the lane's, set later). null: no clear way.
 * @param {MapNode} n @param {number} px @param {number} pb @param {MapNode[][]} rows the block's rows
 * @param {Map<string, MapNode>} at @param {Set<string>} skip the lead and the report
 * @param {MapPipe[]} laid pipes already laid: each crossing costs CROSS_COST
 * @returns {MapPoint[]|null} */
function outRoute(n, px, pb, rows, at, skip, laid) {
  const my = n.y + T / 2, ncx = n.x + T / 2, right = ncx > px;
  const edge = right ? n.x : n.x + T, out = right ? 1 : -1;
  const ys = [];
  rows.forEach((row, r) => {
    const top = Math.max(...row.map((q) => q.y + T)) + GAP;
    const bot = r + 1 < rows.length ? Math.min(...rows[r + 1].map((q) => q.y)) - TAG_H - GAP : top + 6 * GRID;
    for (let y = Math.ceil(top / GAP) * GAP; y <= bot; y += GAP) ys.push(y);
  });
  if (my > Math.max(...rows[0].map((q) => q.y + T)) && !ys.some((y) => Math.abs(y - my) < 0.5)) ys.push(my);
  let best = null, cost = Infinity;
  const consider = (pts) => {
    for (let i = 0; i < pts.length - 1; i++) if (boxHit(pts[i], pts[i + 1], at, i === 0 ? skip : new Set([...skip].filter((id) => i === pts.length - 2 || id !== n.id)))) return;
    let c = (pts.length - 2) * JOG_COST;
    for (let i = 0; i < pts.length - 1; i++) {
      c += Math.abs(pts[i + 1].x - pts[i].x) + Math.abs(pts[i + 1].y - pts[i].y);
      for (const q of laid) for (let j = 0; j < q.pts.length - 1; j++) if (cuts(pts[i], pts[i + 1], q.pts[j], q.pts[j + 1])) c += CROSS_COST;
    }
    if (c < cost) { cost = c; best = pts; }
  };
  const trunk = { x: px, y: pb };
  for (const gy of ys) {
    if (Math.abs(gy - my) < 0.5) consider([trunk, { x: px, y: gy }, { x: edge, y: gy }]);
    if (n.y > gy + R0) consider([trunk, { x: px, y: gy }, { x: ncx, y: gy }, { x: ncx, y: n.y }]);
    for (let k = 1; k <= 4; k++) {
      const vx = edge - out * k * GAP;
      if (out * (vx - px) > R0 && Math.abs(gy - my) > R0) consider([trunk, { x: px, y: gy }, { x: vx, y: gy }, { x: vx, y: my }, { x: edge, y: my }]);
    }
  }
  return best;
}

/** blockPipes: when a lead's reports (legs) lie in a block under it (MAP-14, build10.py
 * compact2(): rows of their own, the first right under the lead; reports either side of a channel
 * the lead is centred over; no other tile in the box they take; the trunk fits in the channel), the
 * block's pipes, marking its legs "block"; also the groups the block puts into the channels, and
 * the channel held from other pipes. The rows are the reports' own, not the map's layers: rows of
 * bunches side by side need not line up. @param {string} p @param {Leg[]} legs
 * @param {Map<string, MapNode>} at @param {number} lp @param {number} cOff
 * @param {Map<number, Group[]>} chans @param {Map<number, number[][]>} held
 * @param {MapPipe[]|null} laid the pipes already laid, which a route out of the block crosses as little
 * as it can; null: not yet (a block with a report out of it waits for them)
 * @param {Set<string>} outs gets the reports out of the block: their routes are no part of its zone
 * @returns {MapPipe[]|null} null: a block with a report out of it, asked before the others are laid */
function blockPipes(p, legs, at, lp, cOff, chans, held, laid, outs) {
  const pn = at.get(p), px = pn.x + T / 2, pb = pn.y + T;
  const cx = (l) => l.n.x + T / 2;
  // The block: the reports in its rows and columns (the first row's, and the centre under the lead);
  // any other report of the lead (dragged out, MAP-GOLD-drag) is fed from the trunk (outRoute).
  const under = legs.filter((l) => l.n.y - TAG_H > pb + 8);
  const top = rowsOf(under.map((l) => l.n));
  if (!top.length) return [];
  const cols = new Set([...top[0].map((n) => Math.round(n.x)), Math.round(px - T / 2)]);
  // The rows, of the reports in the block's columns only: one dropped near a row is no part of it.
  const rows0 = rowsOf(under.filter((l) => cols.has(Math.round(l.n.x))).map((l) => l.n));
  const pitch = rows0.length > 1 ? rows0[1][0].y - rows0[0][0].y : 0;
  const inRow = (n) => { const r = pitch > 0 ? Math.round((n.y - rows0[0][0].y) / pitch) : 0; return r >= 0 && Math.abs(n.y - rows0[0][0].y - r * pitch) < 1 && (r === 0 || pitch > T); };
  const ls = under.filter((l) => cols.has(Math.round(l.n.x)) && inRow(l.n));
  const free = legs.filter((l) => !ls.includes(l));
  if (ls.length < 2) return [];
  if (free.length && !laid) return null;
  const rows = rowsOf(ls.map((l) => l.n));
  if (rows.length < 2 && !free.length) return [];
  const left = ls.filter((l) => cx(l) < px - 0.5), right = ls.filter((l) => cx(l) > px + 0.5);
  // A short last row may be centred under the channel: its one report goes straight down the trunk.
  const mid = ls.filter((l) => Math.abs(cx(l) - px) <= 0.5);
  if (mid.length > 1 || !left.length || !right.length) return [];
  const inL = Math.max(...left.map((l) => l.n.x + T)), inR = Math.min(...right.map((l) => l.n.x));
  if (!(inL < px && px < inR)) return [];
  const x0 = Math.min(...ls.map((l) => l.n.x)), x1 = Math.max(...ls.map((l) => l.n.x + T)), bottom = Math.max(...ls.map((l) => l.n.y + T));
  const mine = new Set([p, ...ls.map((l) => l.n.id)]);
  if ([...at.values()].some((o) => !mine.has(o.id) && o.x < x1 && o.x + T > x0 && o.y < bottom && o.y + T > pb)) return [];
  const rowOf = new Map(rows.flatMap((r, i) => r.map((n) => [n.id, i])));
  const ri = (l) => rowOf.get(l.n.id), far = (l) => Math.abs(cx(l) - px);
  if (mid.length && ri(mid[0]) !== rows.length - 1) return [];
  const twoCols = new Set(left.map((l) => l.n.x)).size === 1 && new Set(right.map((l) => l.n.x)).size === 1;
  // The bundle, left to right: the first row's left reports, the trunk, the first row's right reports.
  const deepL = left.filter((l) => ri(l) > 0).sort((a, b) => ri(a) - ri(b) || far(b) - far(a));
  const deepR = right.filter((l) => ri(l) > 0).sort((a, b) => ri(a) - ri(b) || far(b) - far(a));
  const firstL = left.filter((l) => ri(l) === 0).sort((a, b) => cx(a) - cx(b));
  const firstR = right.filter((l) => ri(l) === 0).sort((a, b) => cx(a) - cx(b));
  // A report out of the block leaves the trunk where its route turns out of the channel; on its side
  // of the trunk, the pipe leaving first is the outermost, so none crosses those going on.
  /** @type {Map<Leg, MapPoint[]>} */
  const routes = new Map();
  for (const l of free) {
    const r = outRoute(l.n, px, pb, rows, at, new Set([p, l.n.id]), laid);
    if (!r) return [];
    routes.set(l, r);
  }
  for (const l of free) outs.add(l.n.id);
  const turnY = (l) => (routes.has(l) ? routes.get(l)[1].y : l.n.y + T / 2);
  const goesRight = (l) => routes.get(l)[2].x > px;
  // Within one row the order stays the block's own: the farthest tile outermost.
  const trunkL = [...deepL, ...free.filter((l) => !goesRight(l))].sort((a, b) => turnY(a) - turnY(b) || deepL.indexOf(a) - deepL.indexOf(b));
  const trunkR = [...deepR, ...free.filter(goesRight)].sort((a, b) => turnY(b) - turnY(a) || deepR.indexOf(b) - deepR.indexOf(a));
  const order = [...firstL, ...trunkL, ...mid, ...trunkR, ...firstR];
  const ex = new Map(order.map((l, i) => [l, px + laneK(i, order.length) * GAP]));
  if ([...trunkL, ...trunkR].some((l) => ex.get(l) < inL + LANE_PAD || ex.get(l) > inR - LANE_PAD)) return [];
  // The turns above each lower row of a wider block: the farthest tile on a side turns highest.
  /** @type {Map<Leg, number>} */
  const branch = new Map();
  for (let r = 1; r < rows.length; r++) {
    const above = Math.max(...rows[r - 1].map((n) => n.y + T));
    for (const side of [deepL, deepR]) side.filter((l) => ri(l) === r).sort((a, b) => far(b) - far(a)).forEach((l, j) => branch.set(l, above + BRANCH_TOP + j * GAP));
  }
  const out = [];
  for (const l of free) {
    const x = ex.get(l), pts = routes.get(l);
    l.via = 'block';
    l.x = x;
    out.push(mkPipe(p, l.n.id, [{ x, y: pb }, ...pts.slice(1).map((q, i) => (i === 0 ? { x, y: q.y } : q))]));
  }
  for (const l of ls) {
    const x = ex.get(l), n = l.n;
    l.via = 'block';
    l.x = x;
    if (mid.includes(l)) out.push(mkPipe(p, n.id, [{ x, y: pb }, { x, y: n.y }]));
    else if (ri(l) > 0 && twoCols) {
      const my = n.y + T / 2;
      out.push(mkPipe(p, n.id, [{ x, y: pb }, { x, y: my }, { x: cx(l) < px ? n.x + T : n.x, y: my }]));
    } else if (ri(l) > 0) {
      const y = branch.get(l);
      out.push(mkPipe(p, n.id, [{ x, y: pb }, { x, y }, { x: cx(l), y }, { x: cx(l), y: n.y }]));
    } else if (Math.abs(cx(l) - x) < 0.5) out.push(mkPipe(p, n.id, [{ x, y: pb }, { x, y: n.y }]));
    else {
      const k = cx(l) < x ? firstL.indexOf(l) : firstR.length - 1 - firstR.indexOf(l); // outermost first
      const rr = R0 + k * GAP, y = pb + cOff + rr;
      out.push(mkPipe(p, n.id, [{ x, y: pb }, { x, y }, { x: cx(l), y }, { x: cx(l), y: n.y }], [rr]));
    }
  }
  const first = Math.min(lp, ...ls.map((l) => l.li)), last = Math.max(...ls.map((l) => l.li));
  for (let k = first + 1; k <= last; k++) chans.set(k, [...(chans.get(k) || []), { p, lo: x0 - LANE_PAD, hi: x1 + LANE_PAD, dlo: x0, dhi: x1, bus: false }]);
  for (let k = first; k < last; k++) held.set(k, [...(held.get(k) || []), [inL, inR]]);
  return out;
}

const JOG_COST = 40; // a corridor that needs a run across costs this much more than a straight one
// A unit of run under the lead costs this much more than one between rows further down, where
// there is more room: pipes to far reports go down near their lead and spread out lower.
const FAN_COST = 0.3;

/** openings: the stretches [left, right] a descent from y0 to y1 can take, clear of every tile
 * and its tag. @param {Map<string, MapNode>} at @param {number} y0 @param {number} y1 @returns {number[][]} */
function openings(at, y0, y1) {
  const lo = Math.min(y0, y1), hi = Math.max(y0, y1);
  const xs = [...at.values()].filter((o) => o.y - TAG_H < hi && o.y + T > lo).map((o) => [o.x, o.x + T]).sort((p, q) => p[0] - q[0]);
  const out = [];
  let x = -Infinity;
  for (const [a, b] of xs) {
    if (a > x) out.push([x, a]);
    x = Math.max(x, b);
  }
  out.push([x, Infinity]);
  return out.filter(([a, b]) => b - a >= 2 * LANE_PAD + 2);
}

/** hitsAcross: how many zones a run across at y from a to b goes through. @param {Zone[]} zs
 * @param {number} y @param {number} a @param {number} b */
function hitsAcross(zs, y, a, b) {
  let n = 0;
  for (const z of zs) if (y > z.top + 0.5 && y < z.bottom - 0.5 && Math.max(a, b) > z.lo + 0.5 && Math.min(a, b) < z.hi - 0.5) n++;
  return n;
}

/** hitsDown: how many zones a descent at x from y0 to y1 goes through. @param {Zone[]} zs
 * @param {number} x @param {number} y0 @param {number} y1 */
function hitsDown(zs, x, y0, y1) {
  let n = 0;
  for (const z of zs) if (x > z.lo + 0.5 && x < z.hi - 0.5 && Math.max(y0, y1) > z.top + 0.5 && Math.min(y0, y1) < z.bottom - 0.5) n++;
  return n;
}

/** layBus: the bus to these legs (one lead's, all below it): a line over each row of them, the
 * trunk coming down into each line where the lines and descents go through the fewest zones and
 * tiles, and then where they are shortest.
 * @param {string} p @param {Leg[]} legs @param {Map<string, MapNode>} at @param {Zone[]} zones
 * @param {number} lp the first layer under the lead @param {number} px @param {number} y0 the bundle's
 * run, as near as it is known @param {number[]} own where the lead's other pipes go down under it
 * @returns {Bus} */
function layBus(p, legs, at, zones, lp, px, y0, own) {
  const nrows = rowsOf(legs.map((l) => l.n));
  const legOf = new Map(legs.map((l) => [l.n.id, l]));
  const first = nrows[0].every((n) => legOf.get(n.id).li === lp);
  /** @type {BusRow[]} */
  // A line runs BUS_UP over its row, or RUN_FLOOR where the gap above the row is too short for that.
  const over = (r) => {
    const top = Math.min(...r.map((n) => n.y)), lo = Math.min(...r.map((n) => n.x)) - T, hi = Math.max(...r.map((n) => n.x)) + 2 * T;
    const above = [...at.values()].filter((o) => o.y + T <= top - TAG_H && o.x < hi && o.x + T > lo).map((o) => o.y + T);
    return top - (!above.length || top - Math.max(...above) >= BUS_UP + 3 * GAP ? BUS_UP : RUN_FLOOR);
  };
  const rows = nrows.map((r, i) => ({ y: i === 0 && first ? y0 : over(r), x: NaN, li: legOf.get(r[0].id).li, legs: r.map((n) => legOf.get(n.id)) }));
  const tiles = [...at.values()].map((o) => ({ lo: o.x, hi: o.x + T, top: o.y - RUN_FLOOR, bottom: o.y + T }));
  const ends = rows.map((r) => { const xs = r.legs.map((l) => l.n.x + T / 2); return [Math.min(...xs), Math.max(...xs)]; });
  const n = rows.length;
  // The line over row r, from the trunk coming in at u to its reports and on down at out.
  const line = (r, u, out) => {
    const on = !Number.isNaN(out);
    const dlo = on ? Math.min(ends[r][0], out) : ends[r][0], dhi = on ? Math.max(ends[r][1], out) : ends[r][1];
    const lo = Math.min(dlo, u), hi = Math.max(dhi, u), y = rows[r].y;
    // A first line is the bundle's run: the bundle nests it among the lead's other runs, so only
    // the stretch over its drops can meet anything.
    const [a, b] = r === 0 && first ? [dlo, dhi] : [lo, hi];
    let k = hitsAcross(zones, y, a, b) + hitsAcross(tiles, y, a, b);
    if (r === 0 && first) for (const t of own) if (t > dlo - 1 && t < dhi + 1) k++;
    return k * CROSS_COST + (hi - lo);
  };
  const above = (r) => (r === 0 ? y0 : rows[r - 1].y);
  const down = (r, x) => hitsDown(zones, x, above(r), rows[r].y) * CROSS_COST;
  const off = LANE_PAD + 2 * GAP;
  const spots = rows.map((row, r) => {
    if (r === 0 && first) return [px];
    const xs = [];
    const want = [...ends[r], ...(r > 0 ? ends[r - 1] : [px])];
    for (const [a, b] of openings(at, above(r), row.y)) {
      const fa = Number.isFinite(a), fb = Number.isFinite(b);
      if (fa && fb) { xs.push((a + b) / 2); if (b - a > 4 * off) xs.push(a + off, b - off); } else if (fa) xs.push(a + off); else if (fb) xs.push(b - off);
      const l = fa ? a + off : -Infinity, h = fb ? b - off : Infinity;
      if (l <= h) for (const w of want) xs.push(Math.min(Math.max(w, l), h));
    }
    // On the half grid, as every other lane: the nearest GAP point still inside its opening.
    const fit = (x) => openings(at, above(r), row.y).some(([a, b]) => x >= a + LANE_PAD - 0.01 && x <= b - LANE_PAD + 0.01);
    return [...new Set(xs.map((x) => { const g = Math.round(x / GAP) * GAP; return fit(g) ? g : x; }))];
  });
  // The cheapest trunk, a row at a time: cost[q] is the cheapest way to spot q of the row.
  let cost = spots[0].map((x) => (first ? 0 : down(0, x) + Math.abs(x - px) * FAN_COST));
  /** @type {number[][]} for each row after the first, the best spot before each of its own */
  const back = [];
  for (let r = 1; r < n; r++) {
    const from = [], next = [];
    for (const x of spots[r]) {
      let best = 0, bc = Infinity;
      const d = down(r, x);
      spots[r - 1].forEach((u, q) => { const c = cost[q] + line(r - 1, u, x) + d; if (c < bc) { bc = c; best = q; } });
      from.push(best); next.push(bc);
    }
    back.push(from);
    cost = next;
  }
  let k = 0, total = Infinity;
  spots[n - 1].forEach((u, q) => { const c = cost[q] + line(n - 1, u, NaN); if (c < total) { total = c; k = q; } });
  for (let r = n - 1; r >= 0; r--) { rows[r].x = spots[r][k]; if (r > 0) k = back[r - 1][k]; }
  if (first) rows[0].x = NaN;
  let to = rows[0].x;
  if (first) {
    const xs = [...rows[0].legs.map((l) => l.n.x + T / 2), ...(n > 1 ? [rows[1].x] : [])];
    to = xs.every((x) => x > px + 1) ? Math.min(...xs) : xs.every((x) => x < px - 1) ? Math.max(...xs) : NaN;
  } else if (Math.abs(to - px) < 1) to = NaN;
  return { p, rows, first, to, legs, cost: total };
}

/** busGroups: what a bus puts in the way of the pipes laid after it: groups in the channels and
 * corridor stretches held for the pipes further down, and zones for the next buses.
 * @param {Bus} b @param {number} px @param {number} y0 the bundle's run, as near as it is known
 * @param {Layer[]} layers @param {Map<number, Group[]>} chans @param {Map<number, number[][]>} held @param {Zone[]} zones */
function busGroups(b, px, y0, layers, chans, held, zones) {
  const add = (k, g) => chans.set(k, [...(chans.get(k) || []), g]);
  b.rows.forEach((row, r) => {
    const u = Number.isNaN(row.x) ? px : row.x;
    const drops = row.legs.map((l) => l.n.x + T / 2);
    if (r + 1 < b.rows.length) drops.push(b.rows[r + 1].x);
    const dlo = Math.min(...drops), dhi = Math.max(...drops), lo = Math.min(dlo, u), hi = Math.max(dhi, u);
    add(row.li, { p: b.p, lo, hi, dlo, dhi, bus: true });
    if (Number.isNaN(row.x)) {
      // The bundle's run: the bundle nests it with the next buses' runs, which cross it only to go
      // down among its drops.
      zones.push({ lo: dlo - GAP, hi: dhi + GAP, top: y0 - 4 * GAP, bottom: Math.min(...row.legs.map((l) => l.n.y)) });
      return;
    }
    zones.push({ lo: lo - GAP, hi: hi + GAP, top: row.y - GAP, bottom: row.y + GAP });
    const ya = r === 0 ? y0 : b.rows[r - 1].y, yb = row.y, x = row.x;
    zones.push({ lo: x - GAP, hi: x + GAP, top: ya, bottom: yb });
    layers.forEach((l, k) => {
      if (l.top < yb && l.bottom > ya) held.set(k, [...(held.get(k) || []), [x - GAP, x + GAP]]);
      if (k > 0 && layers[k - 1].bottom < yb && l.top > ya) add(k, { p: b.p, lo: x, hi: x, dlo: x, dhi: x, bus: true });
    });
  });
}

/** bunchesOf: these legs' reports in bunches: tiles less than a column's or a row's gap apart.
 * @param {Leg[]} legs @returns {Leg[][]} */
function bunchesOf(legs) {
  const up = legs.map((l, i) => i);
  const root = (i) => (up[i] === i ? i : (up[i] = root(up[i])));
  legs.forEach((a, i) => legs.forEach((b, j) => {
    if (j > i && Math.abs(a.n.x - b.n.x) < T + 2 * TAG_H + 20 && Math.abs(a.n.y - b.n.y) < T + ROW_GAP + 40) up[root(i)] = root(j);
  }));
  const by = new Map();
  legs.forEach((l, i) => by.set(root(i), [...(by.get(root(i)) || []), l]));
  return [...by.values()];
}

/** busesOf: a lead's buses: one bus, or one per bunch of its reports, whichever crosses and runs
 * less (each bus more costs BUS_SPLIT_COST). What the buses kept put in the way goes into chans,
 * held and zones. @param {string} p @param {Leg[]} legs @param {Map<string, MapNode>} at
 * @param {Layer[]} layers @param {Map<number, Group[]>} chans @param {Map<number, number[][]>} held
 * @param {Zone[]} zones @param {number} lp @param {number} px @param {number} y0 @param {number[]} own @returns {Bus[]} */
function busesOf(p, legs, at, layers, chans, held, zones, lp, px, y0, own) {
  const lay = (parts) => {
    const ch = new Map([...chans].map(([k, gs]) => [k, [...gs]]));
    const hd = new Map([...held].map(([k, hs]) => [k, [...hs]]));
    const zs = [...zones];
    const out = parts.map((ls) => {
      const b = layBus(p, ls, at, zs, lp, px, y0, own);
      busGroups(b, px, y0, layers, ch, hd, zs);
      return b;
    });
    return { out, ch, hd, zs, cost: out.reduce((s, b) => s + b.cost, 0) + (parts.length - 1) * BUS_SPLIT_COST };
  };
  let best = lay([legs]);
  // Nearest the lead first: those buses take the openings near it, the outer ones go round them.
  const dist = (ls) => Math.min(...ls.map((l) => Math.abs(l.n.x + T / 2 - px) + (l.n.y - y0)));
  const parts = bunchesOf(legs).sort((a, b) => dist(a) - dist(b));
  if (parts.length > 1) {
    const split = lay(parts);
    if (split.cost < best.cost) best = split;
  }
  for (const [k, gs] of best.ch) chans.set(k, gs);
  for (const [k, hs] of best.hd) held.set(k, hs);
  zones.splice(0, zones.length, ...best.zs);
  return best.out;
}

/** routeLeg: the corridors a pipe takes down to a report below other rows of tiles, one per block,
 * crossing the fewest groups in chans, then with as few runs across and as short as it can.
 * @param {Leg} leg @param {Layer[]} layers @param {number} lp the first layer under the lead
 * @param {number} px the lead's centre @param {Map<number, Group[]>} chans @param {Map<number, number[][]>} held */
function routeLeg(leg, layers, lp, px, chans, held) {
  const cx = leg.n.x + T / 2;
  /** @type {number[][]} [first layer, last layer] of each block crossed */
  const segs = [];
  for (let i = lp; i < leg.li; i++) {
    const s = segs[segs.length - 1];
    if (s && layers[s[1]].block === layers[i].block) s[1] = i; else segs.push([i, i]);
  }
  const want = ([a, b]) => (b - a < 2 * R0 + 2 * LANE_PAD ? (a + b) / 2 : Math.min(Math.max(cx, a + R0), b - R0));
  // In each block, the corridors nearest the report and the nearest the lead are enough to choose
  // from, and the open sides, round everything.
  const near = (os, x, k) => [...os].sort((p, q) => Math.abs(p.x - x) - Math.abs(q.x - x)).slice(0, k);
  const opts = segs.map(([i, j]) => {
    const os = corridors(layers, i, j, held).map((span) => ({ span, x: want(span) }));
    return [...new Set([...near(os, cx, 8), ...near(os, px, 4), os[0], os[os.length - 1]])];
  });
  // Crossings down through a block in a lane at x: the channels inside it.
  const down = ([i, j], x) => { let n = 0; for (let k = i + 1; k <= j; k++) n += crossings(chans, k, leg.p, x, x); return n; };
  // The cheapest way down: a run across costs its length and JOG_COST, a crossing CROSS_COST.
  const jog = (a, b) => (Math.abs(a - b) < 1 ? 0 : Math.abs(a - b) + JOG_COST);
  let cost = opts[0].map((o) => Math.abs(o.x - px) * FAN_COST + (crossings(chans, lp, leg.p, px, o.x) + down(segs[0], o.x)) * CROSS_COST);
  /** @type {number[][]} for each block after the first, the best corridor before each of its own */
  const back = [];
  for (let s = 1; s < opts.length; s++) {
    const prev = opts[s - 1], from = [], next = [];
    for (const o of opts[s]) {
      let best = 0, bc = Infinity;
      const own = down(segs[s], o.x) * CROSS_COST;
      prev.forEach((q, k) => { const c = cost[k] + jog(q.x, o.x) + crossings(chans, segs[s][0], leg.p, q.x, o.x) * CROSS_COST + own; if (c < bc) { bc = c; best = k; } });
      from.push(best); next.push(bc);
    }
    back.push(from);
    cost = next;
  }
  let k = 0, bc = Infinity;
  opts[opts.length - 1].forEach((o, q) => { const c = cost[q] + jog(o.x, cx) + crossings(chans, leg.li, leg.p, o.x, cx) * CROSS_COST; if (c < bc) { bc = c; k = q; } });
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
    const next = ([leg, s]) => (s + 1 < leg.passes.length ? leg.passes[s + 1].want : leg.n.x + T / 2);
    const mid = g.reduce((t, e) => t + e[0].passes[e[1]].want, 0) / g.length;
    // A corridor open to the map's edge reaches as far out as its pipes want to go.
    const room = 2 * R0 + 2 * LANE_PAD + g.length * GAP;
    const a = Number.isFinite(a0) ? a0 : Math.min(b0 - room, mid - room / 2);
    const b = Number.isFinite(b0) ? b0 : Math.max(a0 + room, mid + room / 2);
    const key = (e) => {
      const nx = next(e), out = e[0].passes[e[1]].j;
      if (Math.abs(nx - mid) < 1) return [1, 0, 0];
      return nx < mid ? [0, out, nx] : [2, -out, nx];
    };
    g.sort((p, q) => { const u = key(p), v = key(q); return u[0] - v[0] || u[1] - v[1] || u[2] - v[2]; });
    const sg = spread(b - a - 2 * LANE_PAD, g.length, GAP), half = ((g.length - 1) * sg) / 2;
    const c = Math.min(Math.max(mid, a + LANE_PAD + half), b - LANE_PAD - half);
    if (sg === GAP) { // the lanes on the half grid, as a bundle's: the centre on a GAP point, if it still fits
      const k0 = laneK(0, g.length), k1 = laneK(g.length - 1, g.length);
      const cs = [Math.round(c / GAP) * GAP, Math.floor(c / GAP) * GAP, Math.ceil(c / GAP) * GAP];
      const cg = cs.find((x) => x + k0 * GAP >= a + LANE_PAD - 0.01 && x + k1 * GAP <= b - LANE_PAD + 0.01);
      if (cg !== undefined) { g.forEach(([leg, s], j) => { leg.passes[s].x = cg + laneK(j, g.length) * GAP; }); continue; }
    }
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

/**
 * The map's router: it lays out a pipe for every lead and report pair. The map reaches its routing
 * only through this: drawing (hierarchyPipes, and the hit-testing and comets that use its pipes)
 * and MAP-13's preview of a line being drawn (snapPipe). pipeRouter, below, is the one
 * implementation today; an ELK-based router would be a second implementation of this same typedef.
 * @typedef {Object} Router
 * @property {(lines: string[][], at: Map<string, MapNode>, dflt: Set<string>) => MapPipe[]} layPipes
 *   one pipe for every [lead, report] in lines, each with its a, b and path, given where the tiles
 *   are (at) and which reports' leads are theirs by default (dflt, drawn faint)
 */

// hierarchyPipes: one pipe for every lead and report pair (see above). First the fans of reports
// right under their leads, which have no choice; then the buses, round those; then the pipes to
// reports further down, round both.
/**
 * The last pipes hierarchyPipes laid out, and what they were laid out for: comets draw a frame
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

/** layPipes lays out the pipes of these lines: bundled, as MAP-01, and those to a parent by
 * default on buses. @param {string[][]} lines [lead, report] @param {Map<string, MapNode>} at
 * @param {Set<string>} dflt the reports whose lead is theirs by default @returns {MapPipe[]} */
function layPipes(lines, at, dflt) {
  const led = new Set(lines.map((l) => l[1]));
  const kids = new Map();
  for (const [p, c] of lines) {
    if (at.has(p) && at.has(c) && p !== c) kids.set(p, [...(kids.get(p) || []), at.get(c)]);
  }
  const layers = layersOf(at);
  const layerOf = (n) => layers.findIndex((l) => n.y >= l.top && n.y < l.bottom);
  const firstUnder = (pb) => layers.findIndex((l) => l.top >= pb);
  /** @type {Leg[]} */
  const legs = [];
  for (const [p, cs] of kids) {
    const pn = at.get(p);
    const px = pn.x + T / 2, pb = pn.y + T;
    const lp = firstUnder(pb);
    for (const c of [...cs].sort((u, v) => u.x - v.x)) {
      const li = layerOf(c), faint = dflt.has(c.id);
      if (c.y - TAG_H > pb + 8 && lp >= 0 && li >= lp) {
        legs.push({ p, n: c, via: li === lp ? 'down' : 'lanes', x: c.x + T / 2, passes: [], li, faint });
        continue;
      }
      const right = c.x + T / 2 > px; // the report is to the right: in at its left side
      legs.push({ p, n: c, via: 'side', x: freeX(at, pb + 8, c.y + T / 2, right ? c.x - 15 : c.x + T + 15, 15), passes: [], li, faint });
    }
  }
  const onBus = (l) => l.faint && l.via !== 'side';
  /** @type {Map<number, Group[]>} */
  const chans = new Map();
  /** @type {Map<number, number[][]>} */
  const held = new Map();
  // Bunches in a block under their lead: the lower rows down the block's sides (MAP-14).
  /** @type {Map<string, MapPipe[]>} */
  const blocks = new Map();
  /** @type {Map<Leg, Rail>} */
  const rails = new Map();
  // Whole blocks first, then blocks with a report out of them, routed round the pipes laid by then.
  /** @type {MapPipe[]} */
  const laid = [];
  /** @type {string[]} */
  const later = [];
  /** @type {Set<string>} reports dragged out of their blocks */
  const outs = new Set();
  const lay = (p, done) => {
    const bp = blockPipes(p, legs.filter((l) => l.p === p), at, firstUnder(at.get(p).y + T), led.has(p) ? DROP : DROP_TOP, chans, held, done, outs);
    if (!bp) { later.push(p); return; }
    laid.push(...bp);
    if (bp.length) blocks.set(p, bp);
    else blockRails(p, legs.filter((l) => l.p === p), layers, at, firstUnder(at.get(p).y + T), rails, chans, held);
  };
  for (const [p] of kids) if (!legs.some((l) => l.p === p && onBus(l))) lay(p, null);
  for (const p of later.splice(0)) lay(p, laid);
  // The fans of reports right under their leads, as groups in the channel under each lead.
  for (const [p] of kids) {
    const pn = at.get(p), px = pn.x + T / 2;
    const xs = legs.filter((l) => l.p === p && (l.via === 'down' || l.via === 'block') && !onBus(l)).map((l) => l.x);
    if (!xs.length) continue;
    const k = firstUnder(pn.y + T);
    const lo = Math.min(px, ...xs), hi = Math.max(px, ...xs);
    chans.set(k, [...(chans.get(k) || []), { p, lo, hi, dlo: lo, dhi: hi, bus: false }]);
  }
  // The buses, round the fans and round the tops of the reports further down, where those pipes
  // will have to come in (kept only while the buses are laid).
  /** @type {Set<Group>} */
  const tops = new Set();
  for (const l of legs) {
    if (l.via !== 'lanes' || onBus(l)) continue;
    const cx = l.n.x + T / 2, g = { p: '', lo: cx - R0, hi: cx + R0, dlo: cx, dhi: cx, bus: false };
    tops.add(g);
    chans.set(l.li, [...(chans.get(l.li) || []), g]);
  }
  /** @type {Map<string, Bus[]>} */
  const buses = new Map();
  for (const [p] of kids) {
    const mine = legs.filter((l) => l.p === p && onBus(l));
    if (!mine.length) continue;
    const pn = at.get(p), px = pn.x + T / 2, pb = pn.y + T;
    const others = legs.filter((l) => l.p === p && !onBus(l));
    const own = others.filter((l) => l.via === 'down' || l.via === 'block').map((l) => l.x);
    // The other leads' fans and blocks, from their bottoms to their reports' tops, and the tops of
    // this lead's own reports further down.
    /** @type {Zone[]} */
    const zones = [];
    for (const [q] of kids) {
      // A report dragged out of a block is no part of its zone: its route is crossed, if need be, once.
      const ls = legs.filter((l) => l.p === q && !onBus(l) && l.via !== 'side' && !outs.has(l.n.id));
      if (q === p || !ls.length) continue;
      const qn = at.get(q), xs = [qn.x + T / 2, ...ls.flatMap((l) => [l.x, l.n.x + T / 2])];
      zones.push({ lo: Math.min(...xs) - LANE_PAD, hi: Math.max(...xs) + LANE_PAD, top: qn.y + T, bottom: Math.max(...ls.map((l) => l.n.y)) });
    }
    for (const l of others) if (l.via === 'lanes') zones.push({ lo: l.n.x + T / 2 - R0, hi: l.n.x + T / 2 + R0, top: l.n.y - ROW_GAP, bottom: l.n.y });
    buses.set(p, busesOf(p, mine, at, layers, chans, held, zones, firstUnder(pb), px, pb + (led.has(p) ? DROP : DROP_TOP) + R0, own));
  }
  for (const [k, gs] of chans) chans.set(k, gs.filter((g) => !tops.has(g)));
  // The pipes to reports further down, round both.
  const solid = legs.filter((l) => !onBus(l));
  for (const leg of solid) {
    if (leg.via !== 'lanes') continue;
    const pn = at.get(leg.p);
    routeLeg(leg, layers, firstUnder(pn.y + T), pn.x + T / 2, chans, held);
  }
  shareLanes(solid);
  // The runs across between rows: in the channel above the layer each one goes down into, over
  // any bus line there.
  /** @type {Map<number, Jog[]>} */
  const jogChans = new Map();
  /** @type {Map<Leg, Jog[]>} */
  const jogsOf = new Map();
  for (const leg of solid) {
    if (leg.via !== 'lanes') continue;
    leg.x = leg.passes[0].x;
    const js = [];
    const add = (li, from, to) => {
      if (Math.abs(from - to) < 0.5) return;
      const j = { leg, from, to };
      jogChans.set(li, [...(jogChans.get(li) || []), j]);
      js.push(j);
    };
    leg.passes.forEach((ps, s) => { if (s > 0) add(ps.i, leg.passes[s - 1].x, ps.x); });
    add(leg.li, leg.passes[leg.passes.length - 1].x, leg.n.x + T / 2);
    jogsOf.set(leg, js);
  }
  const busYs = [...buses.values()].flat().flatMap((b) => b.rows.map((r) => [r.li, r.y]));
  for (const [li, js] of jogChans) {
    let y1 = layers[li].top + TAG_H - 12;
    for (const [k, y] of busYs) if (k === li) y1 = Math.min(y1, y - GAP);
    shareChannel(js, layers[li - 1].bottom + DROP + R0, y1);
  }
  const out = [];
  for (const [p] of kids) {
    if (blocks.has(p)) { out.push(...blocks.get(p)); continue; }
    const pn = at.get(p), mine = solid.filter((l) => l.p === p), bs = buses.get(p) || [];
    const px = pn.x + T / 2, pb = pn.y + T;
    // The bundle: its runs fit between the lead and the tops of the row under it. A bus is one
    // more pipe of it, running to its first line's nearest way down.
    const xs = [...mine.map((l) => l.x), ...bs.map((b) => (Number.isNaN(b.to) ? px : b.to))];
    const reach = bs.flatMap((b) => (b.first ? b.rows[0].legs.map((l) => l.x) : [b.rows[0].x]));
    const lo = Math.min(px, ...xs, ...reach) - R0, hi = Math.max(px, ...xs, ...reach) + R0;
    const under = [...at.values()].filter((o) => o.y - TAG_H > pb + 8 && o.x < hi && o.x + T > lo).map((o) => o.y);
    const top0 = under.length ? Math.min(...under) : pb + ROW_GAP;
    const cOff = led.has(p) ? DROP : DROP_TOP;
    const slots = bundle(px, pb, xs, cOff, top0);
    mine.forEach((l, i) => {
      const { at: s0, y: y, r } = slots[i];
      const n = l.n, cx = n.x + T / 2;
      const pts = Number.isNaN(y) ? [s0] : [s0, { x: s0.x, y }];
      const radii = Number.isNaN(y) ? [] : [r];
      let x = l.x;
      pts.push({ x, y: pts[pts.length - 1].y });
      const rail = rails.get(l);
      if (l.via === 'side') {
        const my = n.y + T / 2;
        pts.push({ x, y: my }, { x: cx > px ? n.x : n.x + T, y: my });
      } else if (rail) {
        pts.push({ x, y: rail.y }, { x: cx, y: rail.y }, { x: cx, y: n.y });
      } else {
        for (const j of jogsOf.get(l) || []) { pts.push({ x, y: j.y }, { x: j.to, y: j.y }); x = j.to; }
        pts.push({ x: cx, y: pts[pts.length - 1].y }, { x: cx, y: n.y });
      }
      const pipe = mkPipe(p, n.id, pts, radii);
      if (l.faint) pipe.faint = true;
      out.push(pipe);
    });
    // A bus going straight down runs under the bundle's other runs.
    const runs = slots.slice(0, mine.length).map((s) => s.y).filter((y) => !Number.isNaN(y));
    bs.forEach((b, i) => {
      const slot = slots[mine.length + i];
      let y0 = slot.y, r0 = slot.r;
      if (Number.isNaN(y0)) { y0 = Math.min(top0 - RUN_FLOOR, runs.length ? Math.max(...runs) + GAP : pb + cOff + R0); r0 = R0; }
      for (const l of b.legs) out.push(busPipe(b, l, slot.at, y0, r0));
    });
  }
  // The routes out of blocks once more, now round every other pipe, the buses included: a bus is
  // laid round the blocks alone, so a route that crosses one crosses it once, where it costs least.
  for (const p of [...blocks.keys()].filter((q) => blocks.get(q).some((pp) => outs.has(pp.b)))) {
    const rest = out.filter((pp) => pp.a !== p);
    const bp = blockPipes(p, legs.filter((l) => l.p === p), at, firstUnder(at.get(p).y + T), led.has(p) ? DROP : DROP_TOP, chans, held, rest, new Set());
    if (bp && bp.length) out.splice(0, out.length, ...rest, ...bp);
  }
  return freeRepair(out, at);
}

// ---- tiles placed freely: each line on its own shortest clean way ----------------------------
// A lead whose reports are out of any arranged shape (placed by hand) gets lines the bundles above
// can't draw cleanly: looping up past the lead, passing behind a tile, or sharing a run with another
// line. freeRepair finds those leads and lays their lines again, one at a time, each on the
// shortest orthogonal way from the lead's bottom (or side) into the report's top (or side) that
// stays off every other tile, crosses nothing it can go round, and shares runs only with its own
// lead's other lines (a tree: one trunk branching), never with another lead's.

const FREE_AIR = GAP - 0.5; // a line keeps this far from a tile it doesn't join: the middle of a 24 gap
const FREE_BEND = 40; // a corner costs this much length
const FREE_UP = 3; // a run back up past where it left costs this much per unit
const FREE_SHARE = 0.25; // a run on one of its own lead's lines costs this share of its length
const FREE_REACH = 240; // how far round the lead and its reports a way is looked for
const FREE_HUG = 0.5; // a run within GAP of a tile it doesn't join costs this much more per unit: it would read as that tile's

/** freeRepair: the pipes, with each lead whose lines aren't clean laid again by freeRoutes.
 * @param {MapPipe[]} out @param {Map<string, MapNode>} at @returns {MapPipe[]} */
function freeRepair(out, at) {
  const bad = new Set(out.filter((p) => !p.faint && !cleanPipe(p, out, at)).map((p) => p.a));
  if (!bad.size) return out;
  let rest = out.filter((p) => !bad.has(p.a) || p.faint);
  for (const lead of bad) {
    const kids = out.filter((p) => p.a === lead && !p.faint).map((p) => at.get(p.b));
    rest = [...rest, ...freeRoutes(lead, kids, at, rest)];
  }
  return rest;
}

/** cleanPipe: whether a pipe leaves its lead without going back up past it, passes behind no tile
 * and shares no run with another lead's line. @param {MapPipe} p @param {MapPipe[]} all
 * @param {Map<string, MapNode>} at @returns {boolean} */
function cleanPipe(p, all, at) {
  const ln = at.get(p.a), pts = p.pts;
  if (pts.length < 2) return true;
  const fromBottom = Math.abs(pts[0].y - (ln.y + T)) < 0.5;
  const lowest = Math.min(pts[0].y, pts[pts.length - 1].y);
  if (fromBottom && pts.some((q) => q.y < lowest - 0.5)) return false;
  for (let i = 0; i < pts.length - 1; i++) {
    if (behindTile(pts[i], pts[i + 1], at, p)) return false;
    for (const q of all) {
      if (q === p || (q.faint && p.faint && q.a === p.a)) continue;
      for (let j = 0; j < q.pts.length - 1; j++) if (q.a !== p.a && runsShare(pts[i], pts[i + 1], q.pts[j], q.pts[j + 1])) return false;
    }
  }
  // A line to a report beside its lead (or above its bottom) through the lead's own bundle: the
  // bundles draw these as runs along other lines; one that shares a sibling's run sideways is no tree.
  for (const q of all) {
    if (q === p || q.a !== p.a || q.faint) continue;
    for (let i = 0; i < pts.length - 1; i++) for (let j = 0; j < q.pts.length - 1; j++) {
      if (runsShare(pts[i], pts[i + 1], q.pts[j], q.pts[j + 1]) && !sameStart(p, q, i, j)) return false;
    }
  }
  return true;
}

/** behindTile: whether a stretch of pipe p runs over a tile it doesn't join, so it would be hidden
 * behind it (a tag it grazes is no reason to lay a lead's lines again). @param {MapPoint} a
 * @param {MapPoint} b @param {Map<string, MapNode>} at @param {MapPipe} p @returns {boolean} */
function behindTile(a, b, at, p) {
  const x0 = Math.min(a.x, b.x), x1 = Math.max(a.x, b.x), y0 = Math.min(a.y, b.y), y1 = Math.max(a.y, b.y);
  for (const o of at.values()) if (o.id !== p.a && o.id !== p.b && x1 > o.x + 0.5 && x0 < o.x + T - 0.5 && y1 > o.y + 0.5 && y0 < o.y + T - 0.5) return true;
  return false;
}

/** sameStart: whether two pipes of one lead share these runs as one trunk from the lead (the same
 * points up to them), not as two lines meeting again. @param {MapPipe} p @param {MapPipe} q
 * @param {number} i @param {number} j @returns {boolean} */
function sameStart(p, q, i, j) {
  if (i !== j) return false;
  for (let k = 0; k <= i; k++) if (Math.abs(p.pts[k].x - q.pts[k].x) > 0.5 || Math.abs(p.pts[k].y - q.pts[k].y) > 0.5) return false;
  return true;
}

/** runsShare: whether two stretches lie along each other for more than a point.
 * @param {MapPoint} a @param {MapPoint} b @param {MapPoint} c @param {MapPoint} d @returns {boolean} */
function runsShare(a, b, c, d) {
  if (Math.abs(a.y - b.y) < 0.5 && Math.abs(c.y - d.y) < 0.5 && Math.abs(a.y - c.y) < 0.5) {
    return Math.min(Math.max(a.x, b.x), Math.max(c.x, d.x)) - Math.max(Math.min(a.x, b.x), Math.min(c.x, d.x)) > 1;
  }
  if (Math.abs(a.x - b.x) < 0.5 && Math.abs(c.x - d.x) < 0.5 && Math.abs(a.x - c.x) < 0.5) {
    return Math.min(Math.max(a.y, b.y), Math.max(c.y, d.y)) - Math.max(Math.min(a.y, b.y), Math.min(c.y, d.y)) > 1;
  }
  return false;
}

/**
 * A spot a free line can go through, on the grid of ways round the tiles (freeRoutes).
 * @typedef {Object} FreeStep
 * @property {number} i  the index of the spot's x
 * @property {number} j  the index of its y
 * @property {number} d  the way it came in: 0 down, 1 up, 2 right, 3 left
 * @property {number} cost
 */

/** freeRoutes: the lines from a lead to these reports, each on its shortest clean way, nearest
 * report first, round the other pipes (laid). @param {string} lead @param {MapNode[]} kids
 * @param {Map<string, MapNode>} at @param {MapPipe[]} laid @returns {MapPipe[]} */
function freeRoutes(lead, kids, at, laid) {
  const ln = at.get(lead);
  const x0 = Math.min(ln.x, ...kids.map((k) => k.x)) - FREE_REACH, x1 = Math.max(ln.x, ...kids.map((k) => k.x)) + T + FREE_REACH;
  const y0 = Math.min(ln.y, ...kids.map((k) => k.y)) - FREE_REACH, y1 = Math.max(ln.y, ...kids.map((k) => k.y)) + T + FREE_REACH;
  const near = [...at.values()].filter((o) => o.x < x1 && o.x + T > x0 && o.y < y1 && o.y + T > y0);
  // The ways round: the middles of the gaps by every tile, and the lines into its top and sides.
  const ends = [ln, ...kids];
  const xs = [...new Set([...near.flatMap((o) => [o.x - GAP, o.x + T + GAP, o.x - 2 * GAP, o.x + T + 2 * GAP]), ...ends.flatMap((o) => [o.x, o.x + T / 2, o.x + T])].map(Math.round))].sort((a, b) => a - b);
  const ys = [...new Set([...near.flatMap((o) => [o.y - TAG_H - GAP, o.y + T + GAP, o.y + T + 2 * GAP]), ...ends.flatMap((o) => [o.y, o.y + T / 2, o.y + T])].map(Math.round))].sort((a, b) => a - b);
  /** @type {MapPipe[]} */
  const mine = [];
  const order = [...kids].sort((a, b) => Math.abs(a.x - ln.x) + Math.abs(a.y - ln.y) - Math.abs(b.x - ln.x) - Math.abs(b.y - ln.y));
  for (const k of order) {
    const pts = freeWay(ln, k, xs, ys, near, laid, mine);
    const p = mkPipe(lead, k.id, pts, pts.slice(1, -1).map(() => R0));
    mine.push(p);
  }
  return mine;
}

/** freeWay: the cheapest orthogonal way from lead ln into report k (A* on the grid xs by ys).
 * @param {MapNode} ln @param {MapNode} k @param {number[]} xs @param {number[]} ys
 * @param {MapNode[]} near the tiles round @param {MapPipe[]} laid other leads' pipes
 * @param {MapPipe[]} mine this lead's lines laid so far @returns {MapPoint[]} */
function freeWay(ln, k, xs, ys, near, laid, mine) {
  const px = ln.x + T / 2, pb = ln.y + T, my = ln.y + T / 2, cx = k.x + T / 2, cy = k.y + T / 2;
  // A spot is open when it is off every tile (and tag) by FREE_AIR, the lead's and report's own
  // ports aside.
  const boxes = near.map((o) => [o.x - FREE_AIR, o.y - TAG_H - FREE_AIR, o.x + T + FREE_AIR, o.y + T + FREE_AIR, o.id === ln.id || o.id === k.id ? 1 : 0]);
  const inBox = (x, y, b) => x > b[0] && x < b[2] && y > b[1] && y < b[3];
  const port = (x, y) => (Math.abs(x - px) < 0.5 && Math.abs(y - pb) < 0.5) || (Math.abs(y - my) < 0.5 && (Math.abs(x - ln.x) < 0.5 || Math.abs(x - ln.x - T) < 0.5))
    || (Math.abs(x - cx) < 0.5 && Math.abs(y - k.y) < 0.5) || (Math.abs(y - cy) < 0.5 && (Math.abs(x - k.x) < 0.5 || Math.abs(x - k.x - T) < 0.5));
  const open = (x, y) => port(x, y) || !boxes.some((b) => inBox(x, y, b));
  const segOpen = (a, b) => {
    const lo = { x: Math.min(a.x, b.x), y: Math.min(a.y, b.y) }, hi = { x: Math.max(a.x, b.x), y: Math.max(a.y, b.y) };
    for (const bx of boxes) {
      // Its own tile is entered only at the port, straight in: never along or through it.
      const ix0 = Math.max(lo.x, bx[0]), ix1 = Math.min(hi.x, bx[2]), iy0 = Math.max(lo.y, bx[1]), iy1 = Math.min(hi.y, bx[3]);
      if (lo.x === hi.x ? (lo.x > bx[0] && lo.x < bx[2] && iy1 - iy0 > 0.5) : (lo.y > bx[1] && lo.y < bx[3] && ix1 - ix0 > 0.5)) {
        if (!bx[4]) return false;
        const end = port(a.x, a.y) ? a : port(b.x, b.y) ? b : null;
        if (!end) return false;
        const o = end === a ? b : a; // the stretch must come into the port from outside the tile box
        const t = near.find((n) => Math.abs(n.x - bx[0] - FREE_AIR) < 0.5 && Math.abs(n.y - TAG_H - bx[1] - FREE_AIR) < 0.5);
        if (!t) return false;
        const out = o.x <= t.x - 0.5 || o.x >= t.x + T + 0.5 || o.y <= t.y - TAG_H - 0.5 || o.y >= t.y + T + 0.5;
        const straight = (Math.abs(end.y - (t.y + T / 2)) < 0.5 && lo.y === hi.y) || (Math.abs(end.x - (t.x + T / 2)) < 0.5 && lo.x === hi.x);
        if (!out || !straight) return false;
        // Into the report's top from above only, out of the lead's bottom downwards only.
        if (t.id === k.id && lo.x === hi.x && o.y > end.y) return false;
        if (t.id === ln.id && lo.x === hi.x && o.y < end.y) return false;
      }
    }
    return true;
  };
  const xi = (x) => xs.indexOf(Math.round(x)), yi = (y) => ys.indexOf(Math.round(y));
  const gx0 = xs[0], gx1 = xs[xs.length - 1], gy0 = ys[0], gy1 = ys[ys.length - 1];
  const segs = laid.flatMap((p) => p.pts.slice(1).map((q, i) => [p.pts[i], q]))
    .filter(([u, v]) => Math.max(u.x, v.x) >= gx0 && Math.min(u.x, v.x) <= gx1 && Math.max(u.y, v.y) >= gy0 && Math.min(u.y, v.y) <= gy1);
  const own = mine.flatMap((p) => p.pts.slice(1).map((q, i) => [p.pts[i], q]));
  const stepCost = (a, b, d0, d1, startY) => {
    let c = Math.abs(a.x - b.x) + Math.abs(a.y - b.y);
    if (d0 >= 0 && d0 !== d1) c += FREE_BEND;
    if (b.y < a.y && b.y < startY) c += FREE_UP * (Math.min(a.y, startY) - b.y);
    const flat = Math.abs(a.y - b.y) < 0.5, lo = flat ? Math.min(a.x, b.x) : Math.min(a.y, b.y), hi = flat ? Math.max(a.x, b.x) : Math.max(a.y, b.y);
    for (const o of near) {
      if (o.id === k.id || o.id === ln.id) continue;
      const hug = flat ? (Math.abs(a.y - o.y - T) <= GAP + 0.5 || Math.abs(a.y - o.y + TAG_H) <= GAP + 0.5) && hi > o.x && lo < o.x + T
        : (Math.abs(a.x - o.x) <= GAP + 0.5 || Math.abs(a.x - o.x - T) <= GAP + 0.5) && hi > o.y - TAG_H && lo < o.y + T;
      if (hug) c += FREE_HUG * (hi - lo);
    }
    for (const [u, v] of segs) {
      if (cuts(a, b, u, v)) c += CROSS_COST;
      else if (runsShare(a, b, u, v)) c += CROSS_COST;
    }
    if (own.some(([u, v]) => runsShare(a, b, u, v) && onStretch(a, u, v) && onStretch(b, u, v))) c -= (1 - FREE_SHARE) * (Math.abs(a.x - b.x) + Math.abs(a.y - b.y));
    return c;
  };
  // Starts: the lead's bottom middle (going down), its sides' middles (going out sideways).
  const starts = [[px, pb, 0], [ln.x, my, 3], [ln.x + T, my, 2]];
  const goal = (x, y, d) => (Math.abs(x - cx) < 0.5 && Math.abs(y - k.y) < 0.5 && d === 0) || (Math.abs(y - cy) < 0.5 && ((Math.abs(x - k.x) < 0.5 && d === 2) || (Math.abs(x - k.x - T) < 0.5 && d === 3)));
  const best = new Map(), from = new Map();
  /** @type {FreeStep[]} */
  let q = [];
  for (const [x, y, d] of starts) {
    const s = { i: xi(x), j: yi(y), d, cost: 0 };
    if (s.i < 0 || s.j < 0) continue;
    best.set(`${s.i},${s.j},${d}`, 0); q.push(s);
  }
  const h = (x, y) => Math.abs(x - cx) + Math.abs(y - k.y) * 0.5;
  let end = null;
  const f = (n) => n.cost + h(xs[n.i], ys[n.j]);
  const push = (n) => { // a binary heap on cost plus the estimate left
    q.push(n);
    for (let c = q.length - 1; c > 0;) { const pa = (c - 1) >> 1; if (f(q[pa]) <= f(q[c])) break; [q[pa], q[c]] = [q[c], q[pa]]; c = pa; }
  };
  const pop = () => {
    const top = q[0], last = q.pop();
    if (q.length) {
      q[0] = last;
      for (let c = 0; ;) {
        const l = 2 * c + 1, r = l + 1; let m = c;
        if (l < q.length && f(q[l]) < f(q[m])) m = l;
        if (r < q.length && f(q[r]) < f(q[m])) m = r;
        if (m === c) break;
        [q[m], q[c]] = [q[c], q[m]]; c = m;
      }
    }
    return top;
  };
  const seed = q; q = [];
  for (const n of seed) push(n);
  while (q.length) {
    const s = pop();
    const key = `${s.i},${s.j},${s.d}`;
    if (s.cost > best.get(key)) continue;
    const x = xs[s.i], y = ys[s.j];
    if (goal(x, y, s.d) && from.has(key)) { end = key; break; }
    const startY = pb;
    for (const [d, di, dj] of [[0, 0, 1], [1, 0, -1], [2, 1, 0], [3, -1, 0]]) {
      if ((s.d === 0 && d === 1) || (s.d === 1 && d === 0) || (s.d === 2 && d === 3) || (s.d === 3 && d === 2)) continue;
      if (!from.has(key) && d !== s.d) continue; // out of a port straight first
      const i2 = s.i + di, j2 = s.j + dj;
      if (i2 < 0 || j2 < 0 || i2 >= xs.length || j2 >= ys.length) continue;
      const a = { x, y }, b = { x: xs[i2], y: ys[j2] };
      if (!open(b.x, b.y) && !goal(b.x, b.y, d)) continue;
      if (!segOpen(a, b)) continue;
      const c = s.cost + stepCost(a, b, from.has(key) ? s.d : -1, d, startY);
      const k2 = `${i2},${j2},${d}`;
      if (c < (best.get(k2) ?? Infinity)) { best.set(k2, c); from.set(k2, key); push({ i: i2, j: j2, d, cost: c }); }
    }
  }
  if (!end) return [{ x: px, y: pb }, { x: px, y: (pb + k.y) / 2 }, { x: cx, y: (pb + k.y) / 2 }, { x: cx, y: k.y }];
  const pts = [];
  for (let key = end; key; key = from.get(key)) { const [i, j] = key.split(',').map(Number); pts.unshift({ x: xs[i], y: ys[j] }); }
  // Only the corners stay.
  return pts.filter((p, n) => n === 0 || n === pts.length - 1 || !((Math.abs(pts[n - 1].x - p.x) < 0.5 && Math.abs(pts[n + 1].x - p.x) < 0.5) || (Math.abs(pts[n - 1].y - p.y) < 0.5 && Math.abs(pts[n + 1].y - p.y) < 0.5)));
}

/** onStretch: whether a point lies on a straight stretch. @param {MapPoint} a @param {MapPoint} u
 * @param {MapPoint} v @returns {boolean} */
function onStretch(a, u, v) {
  return a.x >= Math.min(u.x, v.x) - 0.5 && a.x <= Math.max(u.x, v.x) + 0.5 && a.y >= Math.min(u.y, v.y) - 0.5 && a.y <= Math.max(u.y, v.y) + 0.5;
}

/** busPipe: the pipe from a bus's lead to one of its reports: out of the bundle at s0 and across
 * at y0, down the trunk from line to line, along the line over the report's row, and down into its
 * top. @param {Bus} b @param {Leg} l @param {MapPoint} s0 @param {number} y0 @param {number} r0 the
 * first corner's radius @returns {MapPipe} */
function busPipe(b, l, s0, y0, r0) {
  const cx = l.n.x + T / 2;
  const pts = [s0, { x: s0.x, y: y0 }];
  // The turn out of the bundle's run and down the trunk is a corner of R0; where the trunk meets a
  // line, and where a branch leaves one, the junction is square (MAP-GOLD), so the bus reads as T's.
  const radii = [r0];
  let y = y0;
  for (const row of b.rows) {
    if (!Number.isNaN(row.x)) { pts.push({ x: row.x, y }); radii.push(y === y0 ? R0 : 0); y = row.y; pts.push({ x: row.x, y }); radii.push(0); } else y = y0;
    if (row.legs.includes(l)) { pts.push({ x: cx, y }, { x: cx, y: l.n.y }); radii.push(0); break; }
  }
  const pipe = mkPipe(b.p, l.n.id, pts, radii);
  pipe.faint = true;
  return pipe;
}

/** The map's router (see Router): MAP-01's bundles, the buses of the reports to a parent by
 * default, MAP-14's team blocks (blockPipes) and the corridors between rows. Nothing outside the
 * router calls these directly. @type {Router} */
const pipeRouter = { layPipes };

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

// trafficPipes: the way the messages between two agents in the last 24 hours travel (MAP-GOLD, row
// b). Agents that share a reporting line send their comets along the lines they have: a lead and its
// report along its pipe (a hierarchy pipe, so nothing here), two reports of one lead up the one's
// pipe, along the lead's bottom and down the other's (a ride route: no new pipe). Only agents with
// no line in common get a route of their own: out of the tiles' bottoms, along a lane in the gap
// under a row, never along a hierarchy run; agents in different rows are joined down a free column
// beside the higher one. A route of its own is no hierarchy line: it is drawn only while a comet
// runs on it, or while one of its agents is hovered or selected, dashed and thinner (strokeRoute).
// It stays outside the Router: it is laid out from the Router's pipes, whatever lays those out.
/** @param {MapData} m @param {Map<string, MapNode>} at @param {MapPipe[]} hier @returns {MapPipe[]} */
function trafficPipes(m, at, hier) {
  const has = new Set(hier.flatMap((p) => [`${p.a}>${p.b}`, `${p.b}>${p.a}`]));
  const out = [];
  /** @type {Map<string, MapPipe>} */
  const pipeTo = new Map(hier.map((p) => [p.b, p])); // the pipe into each report, faint ones on a bus too
  // The hierarchy's level runs, a lane under a row is checked against.
  const runs = hier.flatMap((p) => p.pts.slice(1).flatMap((q, i) => (Math.abs(p.pts[i].y - q.y) < 0.5 ? [[q.y, Math.min(q.x, p.pts[i].x), Math.max(q.x, p.pts[i].x)]] : [])));
  /** @type {Map<number, number[][]>} a lane's height -> the [x0, x1] spans routes take on it */
  const taken = new Map();
  const lane = (y, x0, x1) => { // the first lane under the row at y free between x0 and x1
    const lo = Math.min(x0, x1) - GAP / 2, hi = Math.max(x0, x1) + GAP / 2;
    const free = (k) => !runs.some(([ry, a, b]) => Math.abs(ry - (y + k)) < 0.5 && a < hi && b > lo)
      && !(taken.get(Math.round(y + k)) || []).some(([a, b]) => a < hi && b > lo);
    const k = LANES.find(free) ?? LANES[0];
    taken.set(Math.round(y + k), [...(taken.get(Math.round(y + k)) || []), [lo, hi]]);
    return y + k;
  };
  for (const t of m.traffic || []) {
    if (t.from === UNKNOWN && at.has(t.to)) { // a dashed line from a "?" beside the agent
      const id = unknownID(t.to);
      if (has.has(id)) continue;
      has.add(id);
      out.push({ pts: qnodeSpot(at.get(t.to), at), radii: [], a: id, b: t.to, unknown: true, traffic: true });
      continue;
    }
    const key = `${t.from}>${t.to}`;
    if (has.has(key) || !at.has(t.from) || !at.has(t.to) || t.from === t.to) continue;
    has.add(key); has.add(`${t.to}>${t.from}`);
    const pa = pipeTo.get(t.from), pb = pipeTo.get(t.to);
    if (pa && pb && pa.a === pb.a) { // two reports of one lead: up the one's pipe, along the lead's bottom, down the other's
      // Pipes that share their first stretch (a bus) part where they part: the comet turns there.
      const same = (p, q) => Math.abs(p.x - q.x) < 0.5 && Math.abs(p.y - q.y) < 0.5;
      let k = 0;
      while (k < pa.pts.length - 1 && k < pb.pts.length - 1 && same(pa.pts[k], pb.pts[k])) k++;
      const pts = k ? [...pa.pts.slice(k - 1).reverse(), ...pb.pts.slice(k)] : [...[...pa.pts].reverse(), ...pb.pts];
      const radii = k ? [...pa.radii.slice(k - 1).reverse(), 0, ...pb.radii.slice(k - 1)] : [...[...pa.radii].reverse(), 0, 0, ...pb.radii];
      out.push({ pts, radii, a: t.from, b: t.to, traffic: true, ride: true });
      continue;
    }
    const an = at.get(t.from), bn = at.get(t.to);
    const ax = an.x + T / 2, bx = bn.x + T / 2, ab = an.y + T, bb = bn.y + T;
    if (Math.abs(an.y - bn.y) < T / 2) {
      const y = lane(Math.max(ab, bb), ax, bx);
      out.push({ ...mkPipe(t.from, t.to, [{ x: ax, y: ab }, { x: ax, y }, { x: bx, y }, { x: bx, y: bb }]), traffic: true });
    } else {
      // The higher agent's line goes down the free column beside it, then along under the lower
      // agent's row: the long run stays under the lower row, clear of the buses above it.
      const up = an.y < bn.y ? an : bn, lo = up === an ? bn : an;
      const ux = up.x + T / 2, lx = lo.x + T / 2, ub = up.y + T, lb = lo.y + T;
      const want = lo.x > up.x ? up.x + T + GAP : up.x - GAP; // off the gap's centre, where gutter lanes run
      const gx = clearX(at, hier, ub + LANES[0], lb + LANES[0], want);
      const yu = lane(ub, ux, gx), yl = lane(lb, gx, lx);
      const pts = [{ x: ux, y: ub }, { x: ux, y: yu }, { x: gx, y: yu }, { x: gx, y: yl }, { x: lx, y: yl }, { x: lx, y: lb }];
      out.push({ ...mkPipe(t.from, t.to, up === an ? pts : pts.reverse()), traffic: true });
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

// A traffic route as drawn: dashed and thinner than a pipe, in the comets' pale ink, so it never
// reads as a hierarchy line. Widths and dashes in screen pixels.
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

/** legendLink: one sample line, 64 x 20: a reporting pipe, or a traffic route with comets held still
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
  // A reporting line is a solid pipe; every traffic sample sits on a route as the map draws it (ROUTE).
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
// agent map board MAP-10 (agents-deck-design/agent-map build10.py, "MAP-10 tooltip v2"). A small
// window above the tile (below it when the map's top edge is too near): its state glyph, its full
// name and its state; then one line, cut to fit. It has nothing to press (a click opens the
// sidebar, which holds the actions), so it never takes the pointer, and it hides while a drag, a
// pan, a marquee, a wheel gesture or a menu is on.

/**
 * What the tooltip says for an agent now.
 * @typedef {Object} TipLook
 * @property {'working' | 'waiting' | 'check' | 'idle' | 'error'} state  MAP-10's state: its glyph and colour
 * @property {string} word  the state as written in the corner
 * @property {keyof typeof TIP_ICON} icon  the line's icon
 * @property {string} line  the line ("" leaves it out)
 * @property {string} cls  the line's look: "tp-cmd" a command, "tp-ask" a question, "tp-bad" an error
 */

// The state glyphs (MAP-10's GLY), each drawn in its state's colour (settings.css).
const TIP_GLYPH = {
  working: '<path d="M7 5l11 7-11 7z" fill="currentColor"></path>',
  idle: '<path d="M15.5 4.5a7.5 7.5 0 1 0 4 12.6 6 6 0 0 1-4-12.6z" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linejoin="round"></path>',
  waiting: '<circle cx="12" cy="12" r="9" fill="none" stroke="currentColor" stroke-width="2.4"></circle><path d="M9.4 9.4a2.7 2.7 0 1 1 3.8 2.5c-.8.4-1.2 1-1.2 1.9v.6" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round"></path><circle cx="12" cy="17.4" r="1.4" fill="currentColor"></circle>',
  check: '<circle cx="12" cy="12" r="6" fill="currentColor"></circle>',
  error: '<rect x="4.5" y="4.5" width="15" height="15" rx="2" fill="none" stroke="currentColor" stroke-width="2.6"></rect>',
};
// The line's icons (MAP-10's IC).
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

/** tipLook: MAP-10's state and line for an agent, from GET /v1/state. @param {DeckAgent} a @returns {TipLook} */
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
    // Exited agents get none: MAP-10 draws no exited state.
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

// ---- reporting lines: editing them on the map (board MAP-13) ---------------------------------

/**
 * One reporting line: a lead and its report (a hierarchy MapPipe's a and b).
 * @typedef {Object} LinkRef
 * @property {string} a  the lead
 * @property {string} b  the report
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
 * A line being drawn from a connector dot or a selected line's handle. mode "report": src is the
 * lead, the agent it is dropped on becomes its report; mode "lead": src is the report, the agent
 * it is dropped on becomes its lead.
 * @typedef {Object} LinkWire
 * @property {string} kind  "wire"
 * @property {string} mode  "report" or "lead"
 * @property {string} src  the agent the line starts from
 * @property {string} side  the dot it leaves by: t, r, b or l
 * @property {MapPoint} from  where it starts
 * @property {MapPoint} at  the pointer
 * @property {string} over  the valid agent under the pointer ("" for none)
 * @property {string} hot  that agent's dot nearest the pointer
 * @property {Set<string>} bad  the agents it can't be dropped on
 * @property {LinkRef} [old]  the line being moved, when re-targeting
 * @property {boolean} sticky  started from the action bar: it follows the pointer until the next press
 */
/**
 * A change to who reports to whom: reportsTo[id] = to, or no entry for "".
 * @typedef {Object} LinkChange
 * @property {string} id
 * @property {string} to
 */
/**
 * A line dropped on an agent, waiting for the tick or the cross.
 * @typedef {Object} LinkPlan
 * @property {string} lead
 * @property {string} report
 * @property {string} src  the agent the drag started from: the confirm bar sits under it
 * @property {LinkRef|null} old  the line it replaces, drawn as a ghost
 * @property {LinkChange[]} changes
 */
/**
 * A short message for an agent about its reporting line.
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
 * The confirm route for a lead and report, kept while they stay put.
 * @typedef {Object} SnapMemo
 * @property {string} key
 * @property {MapPipe|null} pipe
 */

// LINK: how an edited line looks (board MAP-13), widths and dashes in screen pixels; hit is how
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

// TELL: what both agents are told when a reporting line changes, typed in through the deck
// (POST /v1/agents/{id}/prompt, mode queue: when the agent is idle, never in the middle of a turn).
// Every message an agent gets about its reporting line is worded here.
const TELL = {
  name: (title, id) => `${title} (agent ${id})`,
  report: (lead) => `You now report to ${lead}. You can message them through the agents deck.`,
  lead: (report) => `${report} now reports to you. You can message them through the agents deck.`,
  unReport: (old, now) => `You no longer report to ${old}.${now ? ` You report to ${now} again.` : ''}`,
  unLead: (report) => `${report} no longer reports to you.`,
};

const lkSvg = (d, s, sw) => `<svg width="${s}" height="${s}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="${sw}" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${d}</svg>`;
const LK_ICON = {
  retarget: lkSvg('<path d="M5 19V13a5 5 0 0 1 5-5h9"/><path d="M15.5 4.5L19 8l-3.5 3.5"/><circle cx="5" cy="19" r="1.6" fill="currentColor"/>', 18, 1.9),
  delete: lkSvg('<path d="M4.5 7h15M9.5 7V4.5h5V7M6.5 7l1 13h9l1-13"/>', 18, 1.9),
  ok: lkSvg('<path d="M5 12.5l4.5 4.5L19 7.5"/>', 18, 2.4),
  x: lkSvg('<path d="M6.5 6.5l11 11M17.5 6.5l-11 11"/>', 18, 2.2),
  no: lkSvg('<circle cx="12" cy="12" r="8.5"/><path d="M6 18L18 6"/>', 16, 2.4),
};

/** sameLink: the same reporting line. @param {LinkRef|null} x @param {LinkRef|null} y */
const sameLink = (x, y) => !!x && !!y && x.a === y.a && x.b === y.b;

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
// gap of a no-lead grid's cells (144 apart), so a pipe can still pass between them.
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

/** strokeLink strokes a pipe in one of MAP-13's line looks. @param {CanvasRenderingContext2D} c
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
    this.data = { view: { name: 'Desk', zoom: 1, center: { x: 0, y: 0 } }, nodes: [], lines: [], traffic: [] };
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
      filt('stuck', 'Show stuck agents', ICON.stuck), filt('error', 'Show agents in error', ICON.error), filt('orphan', 'Show orphans', ICON.orphan),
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
    this.picker = el('div', { class: 'mappick', role: 'dialog', 'aria-label': 'Who it reports to', hidden: true });
    this.menu.addEventListener('keydown', (e) => { if (e.key === 'Escape') { e.preventDefault(); this.closeMenus(); this.cv.focus({ preventScroll: true }); } });
    // Editing a reporting line (MAP-13): the selected line's handles and action bar, and the
    // confirm bar of a line just dropped. Screen pixels, over the tiles.
    /** @type {LinkRef|null} the line under the pointer */
    this.lkHover = null;
    /** @type {LinkRef|null} the selected line */
    this.lkSel = null;
    /** @type {LinkPlan|null} */
    this.plan = null;
    /** @type {SnapMemo} */
    this.snapMemo = { key: '', pipe: null };
    this.lkA = el('i', { class: 'lkh', 'data-end': 'a', title: 'Drag to give the report another lead', hidden: true });
    this.lkB = el('i', { class: 'lkh', 'data-end': 'b', title: 'Drag to another agent: it reports to this lead instead', hidden: true });
    this.lkRe = el('button', { type: 'button', class: 'lkb', 'aria-label': 'Move the line to another agent', title: 'Move the line to another agent', html: LK_ICON.retarget, onclick: () => this.startRetarget('b', true) });
    this.lkDel = el('button', { type: 'button', class: 'lkb del', 'aria-label': 'Delete the line: back to the default lead', title: 'Delete the line: back to the default lead', html: LK_ICON.delete, onclick: () => this.unlink() });
    this.lkBar = el('div', { class: 'lkbar', role: 'toolbar', 'aria-label': 'Reporting line', hidden: true }, this.lkRe, this.lkDel);
    this.lkConf = el('div', { class: 'lkconf', role: 'dialog', 'aria-label': 'Save the reporting line', hidden: true });
    this.lk = el('div', { class: 'maplk' }, this.lkA, this.lkB, this.lkBar, this.lkConf);
    this.lk.addEventListener('keydown', (e) => { if (e.key === 'Escape') { e.preventDefault(); this.cancelPlan(); this.lkSel = null; this.schedule(); this.cv.focus({ preventScroll: true }); } });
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
        // Connector dots at the edge midpoints, shown on hover (MAP-13), and the badge of an agent a line can't go to.
        for (const side of Object.keys(DOT_AT)) box.append(el('i', { class: `mdot ${side}`, 'data-side': side, 'aria-hidden': 'true' }));
        box.append(el('span', { class: 'lknob', 'aria-hidden': 'true', html: LK_ICON.no }));
        this.nodes.set(n.id, box);
        this.world.append(box);
      }
      this.fill(box, n, agents.get(n.id));
      const q = at.get(n.id);
      // A tile the server moved (a new lead, Tidy up) glides to its new spot; nothing else does.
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
    let look = n.gone || !a ? 'gone' : lookOf(a);
    if (look === 'vivid' && this.filters.size && ![...this.filters].some((f) => FILTERS[f](n, a))) look = 'half';
    if (look === 'vivid' && this.drag?.kind === 'wire' && this.drag.bad.has(n.id) && n.id !== this.drag.src) look = 'half'; // a line can't go to it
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
    // Faint pipes go into one path stroked once, and the hovered tile's into another in the pipe
    // colour: where they share their bus, it is one line, never the sum of them.
    const faint = new Path2D(), lit = new Path2D();
    const isLit = (p) => this.lit && (p.a === this.lit || p.b === this.lit);
    const moved = this.drag?.kind === 'wire' ? this.drag.old : this.plan?.old; // drawn as a ghost instead
    const shownLine = (p) => !moved || p.traffic || !sameLink(p, moved);
    for (const p of this.pipes) if (p.faint && shownLine(p)) tracePipe(isLit(p) ? lit : faint, p);
    c.strokeStyle = this.light ? PIPE_FAINT_LIGHT : PIPE_FAINT;
    c.stroke(faint);
    c.strokeStyle = pipeColor(false, this.light);
    c.stroke(lit);
    // At rest only the hierarchy is drawn. A traffic route shows while a comet runs on it, or
    // while one of its agents is hovered or selected.
    const now = performance.now();
    this.comets = (this.comets || []).filter((m) => now < m.t0 + m.ms);
    const flying = new Set(this.comets.map((m) => `${m.pipe.a}>${m.pipe.b}`)); // routes are laid out again each frame
    const shown = (p) => flying.has(`${p.a}>${p.b}`) || [p.a, p.b].some((id) => id === this.lit || this.sel.has(id));
    for (const p of this.pipes) {
      if (p.faint) continue;
      if (p.traffic) {
        if (p.ride || !shown(p)) continue; // a ride route's comets run along the lines already drawn
        if (p.unknown) this.drawUnknown(c, p, half(p.b)); else strokeRoute(c, p, this.s, this.light, half(p.a) && half(p.b));
        continue;
      }
      if (!shownLine(p)) continue;
      c.strokeStyle = pipeColor(half(p.a) && half(p.b), this.light);
      strokePipe(c, p);
    }
    this.drawLinks(c, at);
    this.drawComets(c);
    this.placeLinkUi();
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
      await this.deps.api('PUT', `/v1/map/views/${encodeURIComponent(this.data.view.name)}`, all ? { arrange: true, all: true } : { arrange: true });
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

  // placeSelbox: a box with handles around two or more selected agents, in screen pixels. Each
  // selected tile also shows its own orange edge (MAP-11).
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
      const ok = !!over && over !== d.src && !d.bad.has(over) && !(d.mode === 'report' && over === d.old?.b);
      d.over = ok ? over : '';
      d.hot = '';
      const n = ok && this.positions().get(over);
      if (n) {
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
      const off = this.wall || this.moving || e.target.closest('.mnode, .mapbar, .maphint, .maplegend, .mapmenu, .mappick, .maptip, .lkbar, .lkconf, .lkh');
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
      if (this.drag?.kind === 'wire' && this.drag.sticky) { // re-target from the action bar: this press drops it
        e.preventDefault();
        const d = /** @type {LinkWire} */ (this.drag);
        if (e.button === 0) wireMove(e); else d.over = '';
        this.endWire(d);
        return;
      }
      if (e.target.closest('.mapbar, .maphint, .maplegend, .mapmenu, .mappick, .maptip, .lkbar, .lkconf')) return;
      this.closeMenus();
      if (this.plan) this.cancelPlan(); // a press anywhere else drops the line not yet confirmed
      const p = local(e);
      const node = e.target.closest('.mnode');
      const edit = !this.wall && e.button === 0 && this.tool !== 'hand' && !this.space;
      const dot = edit && node && e.target.closest('.mdot');
      const hdl = edit && e.target.closest('.lkh');
      e.preventDefault();
      cv.focus({ preventScroll: true, focusVisible: false });
      cv.setPointerCapture(e.pointerId);
      if (hdl) {
        this.startRetarget(hdl.dataset.end, false);
      } else if (dot) {
        // From a connector dot: the top one takes the agent a lead, the others give it a report.
        const id = node.dataset.id, side = dot.dataset.side, n = this.positions().get(id);
        const mode = side === 't' ? 'lead' : 'report';
        const from = { x: n.x + DOT_AT[side].x, y: n.y + DOT_AT[side].y };
        this.lkSel = null;
        this.beginWire({ kind: 'wire', mode, src: id, side, from, at: from, over: '', hot: '', bad: this.badTargets(mode, id), sticky: false });
      } else if (e.button === 0 && e.altKey && node && !this.wall && this.tool !== 'hand' && !this.space) {
        // Option drag: a line from this tile to the one it should report to.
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
      if (!d || (d.kind === 'wire' && d.sticky)) return; // a sticky line waits for the next press
      if (d.kind === 'wire') { this.endWire(/** @type {LinkWire} */ (d)); return; }
      this.drag = null;
      this.marq.hidden = true;
      cv.classList.remove('tagdrag', 'dragging');
      if (d.kind === 'pan') this.saveView();
      if (d.kind === 'link') {
        this.linkSvg.classList.add('off');
        this.nodes.get(d.id)?.classList.remove('linkfrom');
        if (d.over) { this.nodes.get(d.over)?.classList.remove('linkto'); this.relink(d.id, d.over); }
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
    // Hovering a tile lights its faint pipes (a parent by default), the top agent's all of them,
    // and shows its traffic routes.
    const hover = (e) => {
      const id = e.type === 'pointerout' ? '' : e.target.closest('.mnode')?.dataset.id || '';
      if (id === this.lit) return;
      this.lit = id;
      if (this.pipes?.some((p) => p.faint || p.traffic)) this.schedule();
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
        else if (this.plan) this.cancelPlan();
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
   * the default), and tells both agents. @param {string} id @param {string} to */
  relink(id, to) {
    return this.saveLinks([{ id, to }]);
  }

  /** saveLinks saves changes to who reports to whom in one PUT /v1/teams. The server checks the
   * whole file and refuses a loop; the map comes back with event: map. Then each agent whose line
   * changed is told, through the deck's queue (TELL). A message that can't be typed in leaves the
   * change saved, and the toast says who wasn't told. @param {LinkChange[]} changes */
  async saveLinks(changes) {
    const who = this.titleOf(changes[0].id);
    /** @type {Object<string, string>} */
    let was = {};
    try {
      /** @type {TeamFileBody} */
      const f = (await this.deps.api('GET', '/v1/teams')) || {};
      f.version = f.version || 1;
      was = { ...(f.reportsTo || {}) };
      f.reportsTo = { ...was };
      for (const ch of changes) { if (ch.to) f.reportsTo[ch.id] = ch.to; else delete f.reportsTo[ch.id]; }
      await this.deps.api('PUT', '/v1/teams', f);
      this.teamFile = f;
    } catch (e) {
      this.deps.toast(`Couldn't change who ${who} reports to: ${e.message || e}`, true);
      return;
    }
    const name = (id) => TELL.name(this.titleOf(id), id);
    /** @type {LinkNote[]} */
    const notes = [];
    for (const ch of changes) {
      if (ch.to && was[ch.id] !== ch.to) {
        notes.push({ to: ch.id, text: TELL.report(name(ch.to)) }, { to: ch.to, text: TELL.lead(name(ch.id)) });
      } else if (!ch.to && was[ch.id]) {
        const now = this.defaultParent(ch.id);
        notes.push({ to: ch.id, text: TELL.unReport(name(was[ch.id]), now ? name(now) : '') }, { to: was[ch.id], text: TELL.unLead(name(ch.id)) });
      }
    }
    const lead = changes[0].to || this.defaultParent(changes[0].id);
    let msg = lead ? `${who} now reports to ${this.titleOf(lead)}` : `${who} reports to nobody now`;
    const missed = await this.tell(notes);
    if (missed.ids.length) {
      const names = missed.ids.map((id) => this.titleOf(id)).join(' and ');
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

  // ---- editing reporting lines on the map (MAP-13) --------------------------------------------

  /** linkAt: the reporting line within LINK.hit screen pixels of a map point, the nearest.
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

  /** linkPipe: the pipe drawn for a reporting line now. @param {LinkRef|null} r @returns {MapPipe|null} */
  linkPipe(r) {
    return (r && (this.pipes || []).find((p) => !p.traffic && sameLink(p, r))) || null;
  }

  /** canDelete: the line was set by hand (reportsTo), so deleting it changes something. A line to a
   * default lead (faint) or a team's lead has nothing to delete. @param {LinkRef} r */
  canDelete(r) {
    return this.teamFile?.reportsTo?.[r.b] === r.a;
  }

  /** badTargets: the agents a line from src can't be dropped on: itself, gone agents, the lead it
   * has already (or the reports it has, for mode "report"), and any that would make a loop.
   * @param {string} mode @param {string} src @returns {Set<string>} */
  badTargets(mode, src) {
    const parent = new Map(this.data.nodes.map((n) => [n.id, n.parent || '']));
    const kids = new Map();
    for (const [id, p] of parent) if (p) kids.set(p, [...(kids.get(p) || []), id]);
    const under = (id) => { // every agent below id
      const out = new Set(), todo = [id];
      while (todo.length) for (const k of kids.get(todo.pop()) || []) if (!out.has(k)) { out.add(k); todo.push(k); }
      return out;
    };
    const root = this.teamFile?.root || '';
    const bad = new Set([src]);
    const below = under(src);
    for (const n of this.data.nodes) {
      const x = n.id;
      if (n.gone || !this.agentOn(x)) bad.add(x);
      else if (mode === 'report' && (parent.get(x) === src || x === root || under(x).has(src))) bad.add(x);
      else if (mode === 'lead' && (src === root || parent.get(src) === x || below.has(x))) bad.add(x);
    }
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

  /** endWire: the line was let go (or, sticky, the next press): over a valid agent it waits for the
   * confirm bar, anywhere else it goes. @param {LinkWire} d */
  endWire(d) {
    this.drag = null;
    this.cv.classList.remove('wiring');
    if (d.over) {
      const lead = d.mode === 'report' ? d.src : d.over, report = d.mode === 'report' ? d.over : d.src;
      /** @type {LinkChange[]} */
      const changes = [{ id: report, to: lead }];
      // Moving a line's lower end hands the lead a new report; the old one goes back to its default.
      if (d.old && d.mode === 'report' && this.canDelete(d.old)) changes.push({ id: d.old.b, to: '' });
      this.plan = { lead, report, src: d.src, old: d.old || null, changes };
      this.lkSel = null;
      this.fillConfirm();
    }
    this.render();
    if (this.pending) { const m = this.pending; this.pending = null; this.setData(m); }
  }

  cancelWire() {
    const d = /** @type {LinkWire} */ (this.drag);
    d.over = '';
    this.endWire(d);
  }

  cancelPlan() {
    if (!this.plan) return;
    this.plan = null;
    this.lkConf.hidden = true;
    this.schedule();
  }

  /** stopEditing drops every line edit in progress (the wall came on). */
  stopEditing() {
    if (this.drag?.kind === 'wire') this.cancelWire();
    this.cancelPlan();
    this.lkSel = null;
    this.lkHover = null;
    this.cv.classList.remove('lkhov');
  }

  /** startRetarget: drag one end of the selected line to another agent. End "b" moves the report
   * end (the lead gets another report), "a" the lead end (the report gets another lead).
   * @param {string} end @param {boolean} sticky from the action bar: it follows the pointer until the next press */
  startRetarget(end, sticky) {
    const r = this.lkSel, p = this.linkPipe(r);
    if (!p || this.wall) return;
    const first = p.pts[0], last = p.pts[p.pts.length - 1];
    const mode = end === 'a' ? 'lead' : 'report', src = end === 'a' ? r.b : r.a;
    const bad = this.badTargets(mode, src);
    if (mode === 'report') bad.delete(r.b); // its own report: no change, but not a wrong one
    const from = end === 'a' ? last : first;
    this.beginWire({ kind: 'wire', mode, src, side: end === 'a' ? 't' : 'b', from, at: end === 'a' ? first : last, over: '', hot: '', bad, old: r, sticky });
    if (sticky) this.cv.focus({ preventScroll: true });
  }

  /** unlink deletes the selected line: its reportsTo entry goes, and the report is back with its
   * team's lead or the top agent. */
  unlink() {
    const r = this.lkSel;
    if (!r || !this.canDelete(r)) return;
    this.lkSel = null;
    this.schedule();
    this.saveLinks([{ id: r.b, to: '' }]);
    this.cv.focus({ preventScroll: true });
  }

  /** markWire puts each tile in its part of the line being drawn: the start, a valid agent (small
   * dots), the one under the pointer (orange edge and dot), or one it can't go to (half chroma and
   * the no badge). */
  markWire() {
    const d = this.drag?.kind === 'wire' ? /** @type {LinkWire} */ (this.drag) : null;
    const root = this.teamFile?.root || '';
    for (const [id, box] of this.nodes) {
      box.classList.toggle('lkroot', id === root);
      const src = !!d && (id === d.src || (d.mode === 'report' && id === d.old?.b));
      box.classList.toggle('lksrc', src);
      box.classList.toggle('lkhot', !!d && id === d.over);
      box.classList.toggle('lkno', !!d && !src && d.bad.has(id));
      box.classList.toggle('lkok', !!d && !src && !d.bad.has(id) && id !== d.over);
      const hot = !d ? '' : id === d.over ? d.hot : id === d.src && !d.old ? d.side : '';
      if (hot) box.dataset.hot = hot; else delete box.dataset.hot;
    }
  }

  /** snapPipe: the pipe a lead and report would get, routed by the map's own pipe layout.
   * @param {string} lead @param {string} report @param {Map<string, MapNode>} at @returns {MapPipe|null} */
  snapPipe(lead, report, at) {
    const l = at.get(lead), r = at.get(report);
    if (!l || !r) return null;
    const key = `${lead}:${l.x}:${l.y}>${report}:${r.x}:${r.y}`;
    if (this.snapMemo.key !== key) {
      this.snapMemo = { key, pipe: this.router.layPipes([[lead, report]], at, new Set()).find((p) => p.a === lead && p.b === report) || null };
    }
    return this.snapMemo.pipe;
  }

  /** drawLinks: the hovered line, the selected one, a moved line's ghost, and the line being drawn
   * or waiting for its confirm. @param {CanvasRenderingContext2D} c @param {Map<string, MapNode>} at */
  drawLinks(c, at) {
    const s = this.s;
    const d = this.drag?.kind === 'wire' ? /** @type {LinkWire} */ (this.drag) : null;
    const hov = !sameLink(this.lkHover, this.lkSel) && this.linkPipe(this.lkHover);
    if (hov) {
      strokeLink(c, hov, s, LINK.halo, LINK.haloW, undefined, 'round');
      strokeLink(c, hov, s, LINK.hover, LINK.w);
    }
    const ghost = this.linkPipe(d ? d.old : this.plan?.old);
    if (ghost) strokeLink(c, ghost, s, LINK.ghost, LINK.ghostW, LINK.ghostDash);
    const sel = !ghost && this.linkPipe(this.lkSel);
    if (sel) strokeLink(c, sel, s, LINK.sel, LINK.w);
    let line = null;
    if (d) {
      if (d.over) line = this.snapPipe(d.mode === 'report' ? d.src : d.over, d.mode === 'report' ? d.over : d.src, at);
      if (!line) line = freeRoute(d.from, d.side, d.at);
    } else if (this.plan) line = this.snapPipe(this.plan.lead, this.plan.report, at);
    if (line) strokeLink(c, line, s, LINK.sel, LINK.w, LINK.dash);
  }

  /** placeLinkUi puts the selected line's handles and action bar, and the confirm bar, where the
   * camera has them now. */
  placeLinkUi() {
    if (this.lkSel && !this.linkPipe(this.lkSel)) this.lkSel = null; // the line is gone
    const d = this.drag?.kind === 'wire' ? /** @type {LinkWire} */ (this.drag) : null;
    const scr = (q) => ({ x: q.x * this.s + this.tx, y: q.y * this.s + this.ty });
    const put = (box, q) => { box.style.setProperty('left', `${Math.round(q.x)}px`); box.style.setProperty('top', `${Math.round(q.y)}px`); };
    const sel = this.linkPipe(d?.old || this.lkSel);
    const first = sel?.pts[0], last = sel?.pts[sel.pts.length - 1];
    // While an end is dragged only the other end keeps its handle.
    this.lkA.hidden = !sel || this.wall || (!!d && d.mode === 'lead');
    this.lkB.hidden = !sel || this.wall || (!!d && d.mode === 'report');
    if (!this.lkA.hidden) put(this.lkA, scr(first));
    if (!this.lkB.hidden) put(this.lkB, scr(last));
    this.lkBar.hidden = !sel || !!d || this.wall;
    if (!this.lkBar.hidden) {
      this.lkDel.hidden = !this.canDelete(this.lkSel);
      // Over the line's longest run across (MAP-13: centred on it, its bottom 14 px above).
      let run = null, best = -1;
      for (let i = 1; i < sel.pts.length; i++) {
        const u = sel.pts[i - 1], v = sel.pts[i];
        if (Math.abs(u.y - v.y) < 0.5 && Math.abs(u.x - v.x) > best) { best = Math.abs(u.x - v.x); run = { x: (u.x + v.x) / 2, y: u.y }; }
      }
      const q = scr(run || { x: (first.x + last.x) / 2, y: (first.y + last.y) / 2 });
      const w = this.lkBar.offsetWidth, h = this.lkBar.offsetHeight;
      put(this.lkBar, { x: Math.max(8, Math.min(q.x - w / 2, this.cv.clientWidth - w - 8)), y: Math.max(8, Math.min(q.y - h - 14, this.cv.clientHeight - h - 8)) });
    }
    this.lkConf.hidden = !this.plan || !!d || this.wall;
    if (!this.lkConf.hidden) {
      const n = this.positions().get(this.plan.src);
      if (!n) { this.cancelPlan(); return; }
      const q = scr({ x: n.x, y: n.y + T });
      const w = this.lkConf.offsetWidth, h = this.lkConf.offsetHeight;
      put(this.lkConf, {
        x: Math.max(8, Math.min(q.x - 30, this.cv.clientWidth - w - 8)),
        y: Math.max(8, Math.min(q.y + Math.max(16, 62 * this.s), this.cv.clientHeight - h - 8)),
      });
    }
  }

  /** fillConfirm builds the confirm bar for the plan: lead's pet, an arrow, the report's pet, tick and cross. */
  fillConfirm() {
    const p = this.plan;
    const pet = (id) => {
      const spr = this.nodes.get(id)?.querySelector('.tile .spr');
      return el('span', { class: 'lkpet' }, spr ? spr.cloneNode(true) : '');
    };
    const what = `${this.titleOf(p.report)} reports to ${this.titleOf(p.lead)}`;
    const ok = el('button', { type: 'button', class: 'lkcb ok', 'aria-label': `Save: ${what}`, title: `Save: ${what}`, html: LK_ICON.ok,
      onclick: () => { const changes = p.changes; this.cancelPlan(); this.saveLinks(changes); this.cv.focus({ preventScroll: true }); } });
    const no = el('button', { type: 'button', class: 'lkcb', 'aria-label': 'Cancel', title: 'Cancel', html: LK_ICON.x,
      onclick: () => { this.cancelPlan(); this.cv.focus({ preventScroll: true }); } });
    this.lkConf.replaceChildren(pet(p.lead), el('i', { class: 'lkar', title: what }), pet(p.report), ok, no);
    this.lkConf.hidden = false;
    requestAnimationFrame(() => ok.focus({ preventScroll: true }));
  }

  /** @param {string} id */
  agentOn(id) { return this.deps.agents().some((a) => a.id === id); }

  // drop saves a move once, when the drag ends: only the nodes that moved. They stay where they were
  // dropped (MAP-GOLD-drag, option 2), on the grid; if that spot is taken by another tile or its tag,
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
  arrangeAll: svgI('<rect x="3.5" y="3.5" width="7" height="7"/><rect x="13.5" y="3.5" width="7" height="7"/><rect x="3.5" y="13.5" width="7" height="7"/><path d="M13.5 17a3.5 3.5 0 1 0 1-2.5M13.5 12.5v2.5h2.5"/>'),
  arrange: svgI('<rect x="3.5" y="3.5" width="7" height="7"/><rect x="13.5" y="3.5" width="7" height="7"/><rect x="3.5" y="13.5" width="7" height="7"/><rect x="13.5" y="13.5" width="7" height="7"/>'),
  wall: svgI('<rect x="3" y="4.5" width="18" height="12" rx="1"/><path d="M8.5 20h7M12 16.5V20"/>'),
  light: svgI('<circle cx="12" cy="12" r="4"/><path d="M12 3v2M12 19v2M3 12h2M19 12h2M5.6 5.6l1.4 1.4M17 17l1.4 1.4M5.6 18.4 7 17M17 7l1.4-1.4"/>'),
  help: svgI('<circle cx="12" cy="12" r="9"/><path d="M9.6 9.3a2.5 2.5 0 0 1 4.8.9c0 1.7-2.4 2.1-2.4 3.6M12 17h.01"/>'),
  minus: svgI('<path d="M6 12h12"/>'),
  plus: svgI('<path d="M6 12h12M12 6v12"/>'),
};
