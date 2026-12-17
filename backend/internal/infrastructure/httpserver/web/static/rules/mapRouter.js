// The router for the agent map's lines (organisms/AgentMap.js draws them): one line per link between two tiles,
// laid out on a grid of 12 by A*, from the middle of a tile's edge to the middle of an edge of the
// other, round tiles, tags and project blocks, never two lines on one run.

/**
 * A spot on the map, in map units.
 * @typedef {Object} MapPoint
 * @property {number} x
 * @property {number} y
 */
/**
 * One agent on the map (GET /v1/map "nodes"): its tile's top-left corner.
 * @typedef {Object} MapNode
 * @property {string} id
 * @property {number} x
 * @property {number} y
 */
/**
 * A pipe: corner points, and the corner radius at each inner point.
 * @typedef {Object} MapPipe
 * @property {MapPoint[]} pts
 * @property {number[]} radii
 * @property {string} a  one agent's id
 * @property {string} b  the other's
 * @property {boolean} [unknown]  from a "?" node: a sender the deck couldn't name
 * @property {boolean} [traffic]  a route two agents' messages took (rules/mapPipes.js trafficPipes), not a link's line
 * @property {Object} [path]  how it is drawn (rules/mapPipes.js pipePath), built once
 */

export const T = 120; // a tile, in map units
// The map's grid: a fifth of a tile. The background's dots sit on it, and a dragged tile lands on it.
export const GRID = T / 5;
// The pipes run on half the grid: every lane, bundle and corner the
// router lays out is set from these two.
export const GAP = GRID / 2; // between bundled pipes: a bundle's lanes land on 12 points
export const R0 = GRID / 2; // a pipe's corner; nested corners grow by GAP (12, 24, 36), so they stay concentric

export const TAG_H = 26; // the project tag above a tile, and a little air
const TAG_TOP = 23; // where the tag is drawn from, above its tile (settings.css .ptag): a tile's wall, with MARGIN

/** tagHalf: half the width of a project's tag (settings.css .ptag: 10px Roboto Mono, 0.04em
 * apart, 6px padding each side, at most 150 wide), centred over its tile; 0 with no tag.
 * @param {string} [name] @returns {number} */
export const tagHalf = (name) => (name ? Math.min(150, 6.4 * name.length + 12) / 2 : 0);

/** mkPipe: a pipe through pts, with repeated and straight-through points dropped and a round
 * corner at every turn. @param {string} a @param {string} b @param {MapPoint[]} pts
 * @param {number[]} [radii] the radius at each inner point of pts (R0 when left out) @returns {MapPipe} */
export function mkPipe(a, b, pts, radii = []) {
  const at = pts.map((p, i) => i).filter((i) => i === 0 || Math.hypot(pts[i].x - pts[i - 1].x, pts[i].y - pts[i - 1].y) > 0.5);
  const keep = at.filter((j, k) => {
    if (k === 0 || k === at.length - 1) return true;
    const s = pts[at[k - 1]], p = pts[j], e = pts[at[k + 1]];
    return Math.abs((p.x - s.x) * (e.y - p.y) - (p.y - s.y) * (e.x - p.x)) > 0.5; // not on the line through its neighbours
  });
  return { pts: keep.map((i) => pts[i]), radii: keep.slice(1, -1).map((i) => radii[i - 1] ?? R0), a, b };
}
// ---- the router: one grid, A* ----------------------------------------------------------------
//
// Every line is found on one grid of GAP (12) points over the map, by A*. Tiles and their project
// tags (as drawn, TAG_TOP) are walls, with a margin of GAP round them, so no line runs under a
// tile or along its edge;
// a tag wider than its tile is a wall by its own width. A project's tiles that stand together make
// a cluster: a line that doesn't start or end in it goes round it. A line that has one end in it
// (or a tile of another project standing in its box) never runs between its tiles (gaps: a tile of
// it on both sides, the line's own end tile not counted), and comes in at an edge that faces out
// of it (facesIn); only when the map leaves no other way does it go through a gap, at INNER a step.
//
// A line leaves its tile at the middle of one edge, whichever edge gives the better route (the
// upper tile's bottom and the lower tile's top unless another way is shorter; the lower tile's
// bottom only when nothing else will do), never a corner. On a top it lands beside the project
// tag, never through it, and never under the tile's badge (top right): a single line on the left
// of the tag, unless it has a lane right of it, a short tag, and comes from the right.
// Several lines on one edge leave as a bundle centred on it, GAP apart, never wider than the
// tile, in the order they fan out in, so they don't cross; a bundle slides a lane or two off the
// middle so a line of it drops straight, rather than step a lane (JOG). Then no two lines share a run: they
// keep GAP apart, and they cross as little as the map allows. A line runs out straight, takes its
// turns (TURN, so few corners), keeps to the middle of a gap (NEAR) and its level runs close to
// its upper tile, so it drops, runs across and drops into the other tile.
//
// It goes in two passes. The first finds each line's edges, with lines allowed to share runs. The
// second spreads each edge's lines into their lanes and lays every line again, apart, in a few
// orders. Then, while it helps, two lines of one tile that cross are put in another order on
// their edge, or one moves into the other's bundle (REPAIRS passes at most).

/**
 * Where a line leaves a tile: the point on its edge, the free grid point out from it, and the way
 * out (0 down, 1 up, 2 right, 3 left).
 * @typedef {Object} Port
 * @property {string} id  the tile's agent
 * @property {number} off  from the edge's middle
 * @property {MapPoint} at  on the edge
 * @property {number} i  the grid point out from it, a column
 * @property {number} j  and a row
 * @property {number} d  the way out
 * @property {number} cost  the edge's
 */

const STEP = GAP; // the grid
const MARGIN = GAP; // a line's distance from any tile
const TURN = 3 * STEP;
// Two turns one step apart: the map can't draw their corners at R0 (a corner takes half the run
// between two turns), so a line lines up or jogs two steps at least, unless nothing else will do.
const JOG = 24 * STEP;
const HINT = STEP / 2; // off a step on the way a line took before, when its bundle slides a lane
const NEAR = [0.35, 0.12, 0]; // extra per step, 0 or 1 or 2 free points from a wall
const SHARE = 8 * STEP; // first pass: a run along another pair's line
const CROSS = 8 * STEP; // a line crossing another
// A tile's status badge (settings.css .mk: 30 across, 16 out past its top right corner) covers
// the top's last lane and the right side's first: every tile can turn stuck, so no line ends there.
const BADGE = 14; // how far in from the corner it reaches, along the top and down the right side
const DETOUR = 20 * STEP; // a way this much longer than straight across: worth trying other edges
const JOGS = 24; // and at most this many lining up lines that jog a step
const SKIPPED = 1e5; // a lane left free in a bundle: worse than any way's length, not a crossing
const JOGGED = 2 * SKIPPED; // a line that jogs a step (a corner at half its radius): worse still
const LONG = 8 * STEP, LONGS = 8; // a way this much longer than straight across: at most LONGS passes try other edges for it
const REPAIRS = 24; // at most this many passes spent undoing crossings
// A*'s estimate of what is left, a hair over: of two ways as cheap so far, the one nearer the
// end goes on first, so a search doesn't fan out over every way of the same length.
const TIE = 1.001;

const INSIDE = 0.5 * STEP; // a step inside the cluster of only one of the line's tiles: it comes in by the shortest way
const INNER = 12 * STEP; // and in a gap between its tiles: a line from outside comes in at an edge that faces out
const RISE = 0.02 * STEP; // a level step, per row away from the line's start: runs keep near the upper tile
const RISE_ROWS = 8; // and no more than this many rows: past them, a sidestep near the start doesn't pay
const LANES = Math.round(T / STEP) - 1; // per edge: 9 on a tile of 120
const DIRS = [[0, 1], [0, -1], [1, 0], [-1, 0]]; // down, up, right, left
const BACK = [1, 0, 3, 2];
const CLUSTER_GAP = 4 * GRID; // two tiles of one project this close (or closer) stand together

/** lanes: where n lines leave one edge, from its middle: GAP apart; an even bundle sits half a
 * lane past the middle, so every lane is on the grid. @param {number} n @returns {number[]} */
const lanes = (n) => Array.from({ length: n }, (_, i) => GAP * Math.floor(i - (n - 1) / 2 + 0.5));

/** upperFirst: a line's two agents, the tile higher on the map first (where it is drawn now,
 * dragged or not). Two tiles level with each other keep the order they came in. A pipe's a and b
 * follow this order; ranks play no part. @param {Map<string, MapNode>} at @returns {(l: string[]) => string[]} */
const upperFirst = (at) => (l) => {
  const x = at.get(l[0]), y = at.get(l[1]);
  return x && y && y.y < x.y - T / 2 ? [l[1], l[0]] : l;
};

/**
 * A cluster: a project's tiles that stand together, and the box round them and their tags.
 * @typedef {Object} Cluster
 * @property {number} x0
 * @property {number} y0
 * @property {number} x1
 * @property {number} y1
 * @property {string[]} ids  its tiles
 */

/** clustersOf: the clusters on the map: each project's tiles, joined while they stand within
 * CLUSTER_GAP of each other; a lone tile is no cluster. @param {Map<string, MapNode>} at
 * @param {Map<string, string>} [groups] an agent's project @returns {Cluster[]} */
export function clustersOf(at, groups) {
  if (!groups) return [];
  const ns = [...at.values()].filter((n) => groups.get(n.id));
  const up = ns.map((_, i) => i);
  const root = (i) => (up[i] === i ? i : (up[i] = root(up[i])));
  const near = (u, v) => Math.abs(u.x - v.x) <= T + CLUSTER_GAP && Math.abs(u.y - v.y) <= T + TAG_H + CLUSTER_GAP;
  for (let i = 0; i < ns.length; i++) {
    for (let k = i + 1; k < ns.length; k++) if (groups.get(ns[i].id) === groups.get(ns[k].id) && near(ns[i], ns[k])) up[root(i)] = root(k);
  }
  const by = new Map();
  ns.forEach((n, i) => { const r = root(i); if (!by.has(r)) by.set(r, []); by.get(r).push(n); });
  // A tag wider than its tile overhangs it on both sides.
  const over = (n) => Math.max(0, tagHalf(groups.get(n.id)) - T / 2);
  return [...by.values()].filter((m) => m.length > 1).map((m) => ({
    x0: Math.min(...m.map((n) => n.x - over(n))) - MARGIN, y0: Math.min(...m.map((n) => n.y)) - TAG_H - MARGIN,
    x1: Math.max(...m.map((n) => n.x + T + over(n))) + MARGIN, y1: Math.max(...m.map((n) => n.y)) + T + MARGIN,
    ids: m.map((n) => n.id),
  }));
}

/** A grid over every tile, with the walls and the lines laid on it so far. */
export class Grid {
  /** @param {Map<string, MapNode>} at @param {Map<string, string>} [groups] */
  constructor(at, groups) {
    this.at = at;
    this.groups = groups;
    const ns = [...at.values()];
    const pad = 8 * STEP;
    this.x0 = Math.floor((Math.min(0, ...ns.map((n) => n.x)) - pad) / STEP) * STEP;
    this.y0 = Math.floor((Math.min(0, ...ns.map((n) => n.y)) - TAG_H - pad) / STEP) * STEP;
    this.w = Math.ceil((Math.max(0, ...ns.map((n) => n.x + T)) + pad - this.x0) / STEP) + 1;
    this.h = Math.ceil((Math.max(0, ...ns.map((n) => n.y + T)) + pad - this.y0) / STEP) + 1;
    const cells = this.w * this.h;
    this.wall = new Uint8Array(cells);
    /** @type {Int32Array} a wall point -> the tile it is round (its index in at), -1: none */
    this.wallOf = new Int32Array(cells).fill(-1);
    this.index = new Map(ns.map((n, k) => [n.id, k]));
    this.ids = ns.map((n) => n.id);
    ns.forEach((n, k) => {
      const mark = (p) => { this.wall[p] = 1; this.wallOf[p] = k; };
      this.box(n.x - MARGIN, n.y - TAG_TOP - MARGIN, n.x + T + MARGIN, n.y + T + MARGIN, mark);
      // A tag wider than the tile is a wall by its own width.
      const h = tagHalf(groups?.get(n.id));
      if (h > T / 2) this.box(n.x + T / 2 - h - MARGIN, n.y - TAG_TOP - MARGIN, n.x + T / 2 + h + MARGIN, n.y, mark);
    });
    // The clusters: a bit each (the first 32), on the points inside their boxes.
    this.clusters = clustersOf(at, groups).slice(0, 32);
    this.cmask = new Uint32Array(cells);
    this.clusters.forEach((c, k) => this.box(c.x0, c.y0, c.x1, c.y1, (p) => { this.cmask[p] |= 1 << k; }));
    /** @type {Map<string, Uint8Array>} "cluster/tile" -> its gaps for a line from outside to that tile (gaps) */
    this.gapsAt = new Map();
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
    // A* states: a point, the way it goes, and whether it turned on the step just made (JOG).
    this.best = new Float64Array(cells * 8);
    this.from = new Int32Array(cells * 8);
    /** @type {Int32Array} the search a state's best and from are of (stale for any other) */
    this.seen = new Int32Array(cells * 8);
    this.searches = 0;
    this.reset();
  }

  /** reset takes every line off the grid. */
  reset() {
    /** @type {Map<number, string[][]>} a grid edge (2 * point, + 1 going down) -> the pairs whose lines run on it */
    this.edges = new Map();
    /** @type {Uint8Array} a grid edge (as in edges) -> whether a line runs on it */
    this.used = new Uint8Array(this.w * this.h * 2);
    /** @type {Uint8Array} the lines on a point: 1 one running level, 2 one running up or down, 3 a turn, an end or a crossing */
    this.state = new Uint8Array(this.w * this.h);
    this.crossings = 0;
    /** @type {Int32Array} a point -> the last line laid on it (-1: none) */
    this.owner = new Int32Array(this.w * this.h).fill(-1);
    /** @type {number[][]} the lines (as grid.me) that cross */
    this.xs = [];
    /** @type {Int32Array} the grid point just out of a port -> the line that holds it (-1: none), kept off by the others */
    this.held = new Int32Array(this.w * this.h).fill(-1);
    this.me = -1;
  }

  /** box calls f on every grid point strictly inside a box. */
  box(x0, y0, x1, y1, f) {
    const i0 = Math.floor((x0 - this.x0) / STEP) + 1, i1 = Math.ceil((x1 - this.x0) / STEP) - 1;
    const j0 = Math.floor((y0 - this.y0) / STEP) + 1, j1 = Math.ceil((y1 - this.y0) / STEP) - 1;
    for (let j = Math.max(0, j0); j <= Math.min(this.h - 1, j1); j++) {
      for (let i = Math.max(0, i0); i <= Math.min(this.w - 1, i1); i++) f(j * this.w + i);
    }
  }

  isWall(i, j) { return i < 0 || j < 0 || i >= this.w || j >= this.h || this.wall[j * this.w + i] === 1; }

  /** open: the clusters a line between a and b may run in: those its two tiles stand in.
   * @param {string} a @param {string} b @returns {number} a mask of cluster bits */
  open(a, b) { return this.inside(a) | this.inside(b); }

  /** inside: the clusters a tile stands in (its middle in their boxes), of its project or not.
   * @param {string} id @returns {number} a mask of cluster bits */
  inside(id) {
    let m = 0;
    const n = this.at.get(id), x = n.x + T / 2, y = n.y + T / 2;
    this.clusters.forEach((c, k) => { if (x > c.x0 && x < c.x1 && y > c.y0 && y < c.y1) m |= 1 << k; });
    return m;
  }

  /** member: the clusters a tile is one of the tiles of. @param {string} id @returns {number} a mask of cluster bits */
  member(id) {
    let m = 0;
    this.clusters.forEach((c, k) => { if (c.ids.includes(id)) m |= 1 << k; });
    return m;
  }

  /** gaps: the gaps between the tiles of cluster k, for a line from outside that ends at tile id
   * (or at none of them): the free points of its box with a tile of it on both sides, across or
   * up and down, the end's own tile not counted. @param {number} k @param {string|null} id
   * @returns {Uint8Array} a point -> 1 in a gap */
  gaps(k, id) {
    const key = `${k}/${id}`;
    let g = this.gapsAt.get(key);
    if (g) return g;
    g = new Uint8Array(this.w * this.h);
    const c = this.clusters[k], W = this.w;
    const mine = new Set(c.ids.filter((m) => m !== id).map((m) => this.index.get(m)));
    const i0 = Math.max(0, Math.floor((c.x0 - this.x0) / STEP) + 1), i1 = Math.min(W - 1, Math.ceil((c.x1 - this.x0) / STEP) - 1);
    const j0 = Math.max(0, Math.floor((c.y0 - this.y0) / STEP) + 1), j1 = Math.min(this.h - 1, Math.ceil((c.y1 - this.y0) / STEP) - 1);
    const of = (i, j) => mine.has(this.wallOf[j * W + i]);
    for (let j = j0; j <= j1; j++) {
      let lo = -1, hi = -1;
      for (let i = i0; i <= i1; i++) if (of(i, j)) { if (lo < 0) lo = i; hi = i; }
      for (let i = lo + 1; i < hi; i++) if (!this.wall[j * W + i]) g[j * W + i] = 1;
    }
    for (let i = i0; i <= i1; i++) {
      let lo = -1, hi = -1;
      for (let j = j0; j <= j1; j++) if (of(i, j)) { if (lo < 0) lo = j; hi = j; }
      for (let j = lo + 1; j < hi; j++) if (!this.wall[j * W + i]) g[j * W + i] = 1;
    }
    this.gapsAt.set(key, g);
    return g;
  }

  /** facesIn: whether a port of a tile looks into its block from inside, for a line from outside:
   * another tile of the block straight out from it. @param {Port} p @returns {boolean} */
  facesIn(p) {
    const m = this.member(p.id);
    if (!m) return false;
    const [di, dj] = DIRS[p.d], W = this.w, me = this.index.get(p.id);
    for (let i = p.i, j = p.j; i >= 0 && j >= 0 && i < W && j < this.h; i += di, j += dj) {
      const q = j * W + i;
      if (!(this.cmask[q] & m)) return false;
      const o = this.wallOf[q];
      if (o >= 0 && o !== me && this.clusters.some((c, k) => m & (1 << k) && c.ids.includes(this.ids[o]))) return true;
    }
    return false;
  }

  /** gapsFor: the gaps a line between a and b keeps out of: those of every cluster it runs in
   * but doesn't have both its tiles in. @param {string} a @param {string} b @returns {Uint8Array[]} */
  gapsFor(a, b) {
    const ma = this.member(a), mb = this.member(b), one = (this.inside(a) | this.inside(b) | ma | mb) & ~(ma & mb);
    const out = [];
    this.clusters.forEach((c, k) => {
      if (!(one & (1 << k))) return;
      out.push(this.gaps(k, ma & (1 << k) ? a : mb & (1 << k) ? b : null));
    });
    return out;
  }

  /** tops: the lanes of a tile's top a line may use: beside its project's tag, a half step (6)
   * clear of it at least, never under it; every lane with no tag. @param {string} id @returns {number[]} */
  tops(id) {
    const h = tagHalf(this.groups?.get(id));
    return lanes(LANES).filter((o) => !h || Math.abs(o) >= h + GAP / 2);
  }

  /** tagged: whether a tile has a project tag over its top. @param {string} id */
  tagged(id) { return tagHalf(this.groups?.get(id)) > 0; }

  /** edgeLanes: the lanes of edge d of a tile a line may use: never under its badge. @param {string} id
   * @param {number} d @returns {number[]} */
  edgeLanes(id, d) {
    const l = d === 1 ? this.tops(id) : lanes(LANES);
    return d === 1 ? l.filter((o) => o < T / 2 - BADGE) : d === 2 ? l.filter((o) => o > BADGE - T / 2) : l;
  }

  /** mids: where a line leaves edge d of a tile when it is the only one there: the middle, or on a
   * tagged top the lanes nearest the tag, one each side. @param {string} id @param {number} d @param {number} cost @returns {Port[]} */
  mids(id, d, cost) {
    const l = this.edgeLanes(id, d);
    if (l.includes(0)) return [this.port(id, d, 0, cost)];
    const left = l.filter((o) => o < 0), right = l.filter((o) => o > 0);
    return [...(left.length ? [left[left.length - 1]] : []), ...(right.length ? [right[0]] : [])].map((o) => this.port(id, d, o, cost));
  }

  /** port: the spot off on edge d of a tile, off from its middle. @param {string} id @param {number} d
   * @param {number} off @param {number} cost @returns {Port} */
  port(id, d, off, cost = 0) {
    const n = this.at.get(id), S = STEP;
    const cx = n.x + T / 2 + off, cy = n.y + T / 2 + off;
    const i = Math.round((cx - this.x0) / S), j = Math.round((cy - this.y0) / S);
    if (d === 0) return { id, off, at: { x: cx, y: n.y + T }, i, j: Math.ceil((n.y + T + MARGIN - this.y0) / S), d, cost };
    if (d === 1) return { id, off, at: { x: cx, y: n.y }, i, j: Math.floor((n.y - TAG_TOP - MARGIN - this.y0) / S), d, cost };
    if (d === 2) return { id, off, at: { x: n.x + T, y: cy }, i: Math.ceil((n.x + T + MARGIN - this.x0) / S), j, d, cost };
    return { id, off, at: { x: n.x, y: cy }, i: Math.floor((n.x - MARGIN - this.x0) / S), j, d, cost };
  }

  /** search: the cheapest way from one of starts to one of ends, for the pair, or null.
   * hard: no run on another line, no turn on one, crossing it only square on. shut: no step in
   * a gap of a block it comes into from outside. boxes: none in the box of a block of neither of
   * its tiles; without it, only none between that block's tiles.
   * @param {string[]} pair @param {Port[]} starts @param {Port[]} ends @param {boolean} hard
   * @returns {{cells: number[], s: Port, e: Port, cost: number}|null} */
  search(pair, starts, ends, hard, shut = true, boxes = true) {
    // Two turns a step apart (JOG) are rare: they are looked for only when the way found has them.
    const r = this.find(pair, starts, ends, hard, shut, boxes, false);
    return r && shortRun(this.path(r)) ? this.find(pair, starts, ends, hard, shut, boxes, true) || r : r;
  }

  /** find: search's A*, with jog: telling a step just after a turn from the others, so two turns
   * a step apart pay JOG. */
  find(pair, starts, ends, hard, shut, boxes, jog) {
    const W = this.w, open = this.open(pair[0], pair[1]), mask = boxes ? ~open : 0, one = this.inside(pair[0]) ^ this.inside(pair[1]);
    const held = this.held, me = this.me, hint = this.hints && this.hints[me];
    const gs = this.gapsFor(pair[0], pair[1]);
    if (!boxes) this.clusters.forEach((c, k) => { if (!(open & (1 << k))) gs.push(this.gaps(k, null)); });
    const g0 = gs[0], g1 = gs[1], gn = gs.length;
    const gap = (q) => gn > 0 && (g0[q] === 1 || (gn > 1 && (g1[q] === 1 || (gn > 2 && gs.some((g) => g[q] === 1)))));
    const free = (i, j) => !this.isWall(i, j) && !(this.cmask[j * W + i] & mask) && !(hard && this.state[j * W + i] === 3)
      && !(hard && held[j * W + i] >= 0 && held[j * W + i] !== me) && !(shut && gap(j * W + i));
    // From outside a block, a line comes into it at an edge that faces out of it.
    const out = (p) => !shut || !gn || !this.facesIn(p) || !(this.member(p.id) & ~this.member(p.id === pair[0] ? pair[1] : pair[0]));
    starts = starts.filter((s) => free(s.i, s.j) && !(hard && this.state[s.j * W + s.i]) && out(s));
    ends = ends.filter((e) => free(e.i, e.j) && !(hard && this.state[e.j * W + e.i]) && out(e));
    if (!starts.length || !ends.length) return null;
    const best = this.best, from = this.from, seen = this.seen, now = ++this.searches;
    const cost = (st) => (seen[st] === now ? best[st] : Infinity);
    const set = (st, g, f) => { seen[st] = now; best[st] = g; from[st] = f; };
    /** @type {Map<number, Port[]>} */
    const endAt = new Map();
    for (const e of ends) { const p = e.j * W + e.i; if (!endAt.has(p)) endAt.set(p, []); endAt.get(p).push(e); }
    // What is left at least: the steps to the nearest end, and a turn if it isn't in line.
    const h = (p) => {
      const i = p % W, j = Math.floor(p / W);
      let m = Infinity;
      for (const e of ends) {
        const di = Math.abs(e.i - i), dj = Math.abs(e.j - j);
        m = Math.min(m, STEP * (di + dj) + (di && dj ? TURN : 0));
      }
      return m;
    };
    const j0 = starts.length === 1 ? starts[0].j : null; // the row it sets out from (RISE)
    const heap = new Heap();
    /** @type {Map<number, Port>} */
    const startOf = new Map();
    for (const s of starts) {
      const p = s.j * W + s.i, st = (p * 4 + s.d) * 2;
      if (s.cost < cost(st)) { set(st, s.cost, -1); startOf.set(st, s); heap.push(st, s.cost + TIE * h(p)); }
    }
    let done = -1, doneCost = Infinity, doneEnd = null;
    while (heap.size) {
      const st = heap.pop(), f = heap.last;
      if (f >= doneCost) break;
      const g = best[st], p = st >> 3, d = (st >> 1) & 3, fresh = st & 1;
      if (f - TIE * h(p) > g + 1e-6) continue; // a stale entry
      for (const e of endAt.get(p) || []) {
        if (d === e.d && !startOf.has(st)) continue; // in at this port: it must not arrive going out of it
        const c = g + e.cost + (d === BACK[e.d] || startOf.has(st) ? 0 : TURN + fresh * JOG);
        if (c < doneCost) { doneCost = c; done = st; doneEnd = e; }
      }
      const i = p % W, j = Math.floor(p / W);
      const on = hard ? this.state[p] : 0; // another line's point: straight on only
      for (let d2 = 0; d2 < 4; d2++) {
        if (d2 === BACK[d] || (on && d2 !== d)) continue;
        const i2 = i + DIRS[d2][0], j2 = j + DIRS[d2][1];
        if (!free(i2, j2)) continue;
        const q = j2 * W + i2;
        const there = hard ? this.state[q] : 0;
        if (there && (there === 1) === (d2 >= 2)) continue; // along another line
        const key = d2 < 2 ? 2 * Math.min(p, q) + 1 : 2 * Math.min(p, q);
        let c = STEP * (1 + NEAR[this.near[q]]) + (d2 === d ? 0 : TURN + fresh * JOG);
        if (this.used[key]) {
          if (hard) continue;
          if (!this.edges.get(key).some((o) => shares(o, pair))) c += SHARE;
        }
        if (there) c += CROSS;
        if (gap(q)) c += INNER;
        else if (this.cmask[q] & one) c += INSIDE;
        if (hint && hint.has(q)) c -= HINT;
        if (d2 >= 2 && j0 !== null) c += RISE * Math.min(RISE_ROWS, Math.abs(j - j0));
        const st2 = (q * 4 + d2) * 2 + (jog && d2 !== d ? 1 : 0);
        if (g + c < cost(st2)) { set(st2, g + c, st); heap.push(st2, g + c + TIE * h(q)); }
      }
    }
    if (done < 0) return null;
    const cells = [];
    let st = done;
    for (; from[st] >= 0; st = from[st]) cells.unshift(st >> 3);
    cells.unshift(st >> 3);
    return { cells, s: /** @type {Port} */ (startOf.get(st)), e: doneEnd, cost: doneCost };
  }

  /** lay puts a line's points and runs on the grid. @param {string[]} pair @param {number[]} cells */
  lay(pair, cells) {
    const W = this.w;
    for (let k = 0; k < cells.length; k++) {
      const p = cells[k], u = cells[k - 1], v = cells[k + 1];
      const level = u !== undefined && v !== undefined && Math.abs(p - u) === 1 && Math.abs(v - p) === 1;
      const upright = u !== undefined && v !== undefined && Math.abs(p - u) === W && Math.abs(v - p) === W;
      const mine = level ? 1 : upright ? 2 : 3;
      if (this.state[p]) {
        this.crossings++;
        if (this.owner[p] >= 0 && this.owner[p] !== this.me) this.xs.push([this.me, this.owner[p]]);
      }
      this.owner[p] = this.me;
      this.state[p] = this.state[p] ? 3 : mine;
      if (k) {
        const key = Math.abs(p - u) === 1 ? 2 * Math.min(p, u) : 2 * Math.min(p, u) + 1;
        if (!this.edges.has(key)) this.edges.set(key, []);
        this.edges.get(key).push(pair);
        this.used[key] = 1;
      }
    }
  }

  /** path: a laid line's points on the map, from its port to its other port. */
  path(r) {
    const pt = (p) => ({ x: this.x0 + (p % this.w) * STEP, y: this.y0 + Math.floor(p / this.w) * STEP });
    return [r.s.at, ...r.cells.map(pt), r.e.at];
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
  /** pop takes the lowest off: its state; its priority goes in last. */
  pop() {
    const K = this.k, V = this.v, top = K[0];
    this.last = V[0];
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
export function fallback(u, v) {
  const ux = u.x + T / 2, vx = v.x + T / 2, mid = (u.y + T + v.y) / 2;
  return [{ x: ux, y: u.y + T }, { x: ux, y: mid }, { x: vx, y: mid }, { x: vx, y: v.y }];
}

/** gapOf: how far apart a line's tiles are. @param {Map<string, MapNode>} at */
export const gapOf = (at) => ([a, b]) => { const u = at.get(a), v = at.get(b); return Math.abs(u.x - v.x) + Math.abs(u.y - v.y); };

/** edgeCosts: what each edge of a line's end costs: the upper end leaves by its bottom, the lower
 * comes in at its top, level tiles join side to side; the sides cost a little more, the far edge
 * more again, and the lower end's bottom most: it comes in there only when its top and sides
 * would take a long way round. @param {boolean} first the upper end @param {boolean} level */
const edgeCosts = (first, level) => (level ? [4 * STEP, 4 * STEP, 0, 0] : first ? [0, 12 * STEP, 8 * STEP, 8 * STEP] : [48 * STEP, 0, 8 * STEP, 8 * STEP]);

/** sides: the first pass: each line's two edges, and its way, found with lines free to share runs.
 * @param {Grid} grid @param {string[][]} pairs (upper first)
 * @returns {{ds: number[][], ways: number[][]}} [edge at a, edge at b] per pair, and the grid points it took */
function sides(grid, pairs) {
  const at = grid.at, ds = new Array(pairs.length), ways = new Array(pairs.length);
  grid.reset();
  const order = pairs.map((_, k) => k).sort((x, y) => gapOf(at)(pairs[x]) - gapOf(at)(pairs[y]));
  for (const k of order) {
    const [a, b] = pairs[k];
    const level = Math.abs(at.get(a).y - at.get(b).y) < T / 2;
    const ca = edgeCosts(true, level), cb = edgeCosts(false, level);
    const s = [0, 1, 2, 3].flatMap((d) => grid.mids(a, d, ca[d])), e = [0, 1, 2, 3].flatMap((d) => grid.mids(b, d, cb[d]));
    const r = grid.search(pairs[k], s, e, false) || grid.search(pairs[k], s, e, false, true, false) || grid.search(pairs[k], s, e, false, false);
    if (r) grid.lay(pairs[k], r.cells);
    ds[k] = r ? [r.s.d, r.e.d] : level ? [2, 3] : [0, 1];
    ways[k] = r ? r.cells : [];
  }
  return { ds, ways };
}

/** handed: which of two lines out of one edge keeps to the right, walking out of it: where their
 * ways part, the one turning right (or going on while the other turns left) is on the right.
 * Negative: x first. @param {number[]} x @param {number[]} y grid points, from the edge out
 * @param {number} d the way out of the edge @param {number} W the grid's width */
function handed(x, y, d, W) {
  let k = 0;
  while (k < x.length && k < y.length && x[k] === y[k]) k++;
  if (k === 0 || k >= x.length || k >= y.length) return 0;
  const step = (u, v) => (v - u === 1 ? [1, 0] : v - u === -1 ? [-1, 0] : v - u === W ? [0, 1] : [0, -1]);
  const [hx, hy] = k > 1 ? step(x[k - 2], x[k - 1]) : DIRS[d];
  const turn = (w) => { const [nx, ny] = step(w[k - 1], w[k]); return hx * ny - hy * nx; }; // > 0: a right turn, on screen
  return turn(y) - turn(x);
}

/** fanKey: where a line goes in a bundle of lines laid apart, along the edge. A line turns off
 * the way out to one side (to low x or y, or high), runs across, then turns back or goes on. The
 * one that turns first takes the outer lane, so the corners nest. It turns first when it must stay
 * above the others' runs: a line that turns back (into the near side of a tile) before one that
 * runs past it, the nearer first; one that goes on after one that runs past where it turns, the
 * farther first. A line with no turn goes in the middle. @param {number[]} w grid points, from the
 * edge out @param {number} d the way out @param {number} W the grid's width */
function fanKey(w, d, W) {
  const out = DIRS[d][0] + DIRS[d][1] * W, pos = (p) => (d < 2 ? p % W : Math.floor(p / W));
  let k = 1;
  while (k < w.length && w[k] - w[k - 1] === out) k++;
  if (k >= w.length) return 0;
  const m = w[k] - w[k - 1], s = Math.sign(m);
  while (k < w.length && w[k] - w[k - 1] === m) k++;
  const a = s * pos(w[k - 1]); // how far across it runs, on its side
  const back = k < w.length && w[k] - w[k - 1] === -out;
  return s * (3e6 - (back ? a - 1e6 : 1e6 - a));
}

/** spread: each edge's lines into lanes, in the order they go (handed), so a bundle's lines don't
 * cross; past LANES on an edge, the outer lines move to the edge beside, on their side.
 * @param {Grid} grid @param {string[][]} pairs
 * @param {{ds: number[][], ways: number[][], offs?: number[][]}} first the edges, the ways, and
 * the lanes of a pass before @returns {Port[][]} [port at a, port at b] per pair */
function spread(grid, pairs, { ds, ways, offs, fan, geo }) {
  const at = grid.at;
  const mid = (id, d) => grid.port(id, d, 0).at;
  const ports = pairs.map(() => [null, null]);
  for (let round = 0; round < 4; round++) {
    /** @type {Map<string, number[][]>} "id/edge" -> [pair, end] */
    const on = new Map();
    pairs.forEach((pr, k) => [0, 1].forEach((e) => {
      const key = `${pr[e]}/${ds[k][e]}`;
      if (!on.has(key)) on.set(key, []);
      on.get(key).push([k, e]);
    }));
    let moved = false;
    for (const [key, list] of on) {
      const [id, ds0] = key.split('/'), d = Number(ds0);
      const along = (x) => { const [k, e] = x, o = mid(pairs[k][1 - e], ds[k][1 - e]); return d < 2 ? o.x + o.y * 1e-6 : o.y + o.x * 1e-6; };
      const way = ([k, e]) => (e ? [...ways[k]].reverse() : ways[k]);
      // Lanes go up the edge's x (or y); walking out, the right hand is low x out of a bottom
      // edge, low y out of a left one, and high out of the other two.
      const up = d === 0 || d === 3 ? 1 : -1;
      // Spread again after a pass, lines keep the order they had.
      // A block's fan (a tile's lines all to tiles of its block), if asked: by where they go, so
      // its order doesn't hang on the rest of the map.
      if (geo && list.every(([k, e]) => grid.member(id) & grid.member(pairs[k][1 - e]))) list.sort((x, y) => along(x) - along(y));
      else if (offs) list.sort((x, y) => offs[x[0]][x[1]] - offs[y[0]][y[1]]);
      else if (fan) list.sort((x, y) => fanKey(way(x), d, grid.w) - fanKey(way(y), d, grid.w) || along(x) - along(y));
      else list.sort((x, y) => up * handed(way(x), way(y), d, grid.w) || along(x) - along(y));
      const free = grid.edgeLanes(id, d), cap = free.length, tagged = d === 1 && grid.tagged(id);
      const c = d < 2 ? at.get(id).x + T / 2 : at.get(id).y + T / 2;
      if (list.length > cap) {
        for (const x of [...list.slice(0, Math.floor((list.length - cap) / 2)), ...list.slice(list.length - Math.ceil((list.length - cap) / 2))]) {
          const o = along(x) < c;
          ds[x[0]][x[1]] = d < 2 ? (o ? 3 : 2) : (o ? 1 : 0);
        }
        if (round < 3 || !cap) { moved = true; continue; }
      }
      const n = Math.min(list.length, cap);
      let at0 = lanes(n);
      // An edge short of a lane (the badge's): the bundle moves off it.
      if (!at0.every((o) => free.includes(o))) at0 = at0.map((o) => o - GAP).every((o) => free.includes(o)) ? at0.map((o) => o - GAP) : at0.map((o) => o + GAP);
      if (tagged) {
        // A tagged top: the lines from the left take the lanes left of the tag, nearest it first.
        const left = free.filter((o) => o < 0), right = free.filter((o) => o > 0);
        // One line alone takes the left lane, unless it comes from the right and there is a lane
        // right of the tag (a short tag): then that one, the nearest.
        const m = n === 1 ? (right.length && along(list[0]) > c + GAP / 2 ? 0 : Math.min(1, left.length)) : Math.max(n - right.length, Math.min(left.length, list.slice(0, n).filter((x) => along(x) < c).length));
        at0 = [...left.slice(left.length - m), ...right.slice(0, n - m)];
      }
      list.forEach(([k, e], i) => { ports[k][e] = grid.port(id, d, at0[Math.min(i, at0.length - 1)]); });
    }
    if (!moved) break;
  }
  return ports;
}

/** allLanes: every lane of every edge of one of a line's tiles, the middle ones and the line's
 * own edges first. @param {Grid} grid @param {string[]} pair @param {boolean} first the pair's
 * first tile, else its second @returns {Port[]} */
function allLanes(grid, [a, b], first) {
  const u = grid.at.get(a), v = grid.at.get(b);
  const level = Math.abs(u.y - v.y) < T / 2, costs = edgeCosts(first === u.y <= v.y, level);
  // Near the middle of an edge, never the lanes by its corners (a tagged top has only those).
  return [0, 1, 2, 3].flatMap((d) => grid.edgeLanes(first ? a : b, d).filter((o) => d === 1 || Math.abs(o) < T / 2 - GAP)
    .map((o) => grid.port(first ? a : b, d, o, costs[d] + 2 * Math.abs(o))));
}

/** nestOrder: an order to lay lines in, with each bundle's lines (one tile's edge, at the upper
 * end) laid from the inside of their fan out: the one that turns off first, so the others' runs
 * stay outside its corner. The bundle keeps its places in the order. @param {number[]} order
 * @param {Port[][]} ports @returns {number[]} */
function nestOrder(order, ports) {
  const by = new Map();
  order.forEach((k, i) => {
    const key = `${ports[k][0].id}/${ports[k][0].d}`;
    if (!by.has(key)) by.set(key, []);
    by.get(key).push(i);
  });
  const out = [...order];
  for (const at of by.values()) {
    if (at.length < 2) continue;
    const ks = at.map((i) => order[i]);
    const inner = (k) => {
      const [s, e] = ports[k], v = s.d < 2 ? e.at.x - s.at.x : e.at.y - s.at.y;
      return Math.abs(v) < GAP / 2 ? Infinity : v > 0 ? -s.off : s.off;
    };
    ks.sort((x, y) => inner(x) - inner(y) || order.indexOf(x) - order.indexOf(y));
    at.forEach((i, j) => { out[i] = ks[j]; });
  }
  return out;
}

/** layOn lays the pipes of pairs on grid, each from its top end. @param {Grid} grid
 * @param {string[][]} pairs @returns {MapPipe[]} */
function layOn(grid, pairs) {
  const at = grid.at;
  pairs = pairs.map(upperFirst(at));
  const gap = gapOf(at);
  const idx = pairs.map((_, k) => k);
  const orders = [[...idx].sort((x, y) => gap(pairs[y]) - gap(pairs[x])), [...idx].sort((x, y) => gap(pairs[x]) - gap(pairs[y]))];
  // The second pass, in two orders (the long lines first, so they take the outer lanes and the
  // runs nearest their tiles; then the short first): the one with fewer lines that had to share
  // a run, then fewer crossings, then the shorter, wins. A line that had to find other edges there
  // leaves a gap in its old bundle, and the first pass's shared runs can hide the order its lines
  // fan out in, so the lanes are spread again from the winner's ways (fanKey), while that helps.
  // Also, from the same edges: each bundle's lines in the order of where they go along its edge,
  // laid as a fan (fanned): the outer line turns off first, the inner ones a lane further out
  // each, so the order a block's fan takes doesn't hang on the rest of the map.
  const first = sides(grid, pairs);
  let firsts = [first, { ...first, ds: first.ds.map((x) => [...x]), geo: true, fanned: true }], win = null, fanWin = null;
  /** @type {Map<number[], Object>} the last pass in each order, to start the next from */
  const last = new Map();
  for (let round = 0; round < 3; round++) {
    let best = null;
    for (const first of firsts) {
      const ports = spread(grid, pairs, first);
      // (laid as a fan: in the order that has done best, and nested)
      const nested = nestOrder(orders[0], ports);
      for (const order of !first.fanned ? [...orders, nested] : best && best.order !== nested ? [best.order, nested] : [nested]) {
        const r = pass(grid, pairs, ports, order, last.get(order), first.fanned);
        last.set(order, r);
        if (!best || r.score < best.score) best = r;
        if (r.fanned && (!fanWin || r.score < fanWin.score)) fanWin = r;
      }
    }
    if (win && best.score >= win.score) break;
    win = best;
    if (!best.moved && !best.xs.length) break;
    firsts = [{ ds: best.ds.map((x) => [...x]), ways: best.ways, fan: true, fanned: best.fanned }];
  }
  // Then, while that helps and the passes last: two lines of one tile that cross, one moved
  // into the other's bundle at each place in it (the other's lanes swapped, on one edge), or
  // the two laid in the other order.
  for (let budget = REPAIRS; budget > 0 && win.xs.length;) {
    let better = null;
    const tryIt = (ports, order) => {
      if (budget-- <= 0) return;
      const r = pass(grid, pairs, ports, order, last.get(order), win.fanned);
      last.set(order, r);
      if (r.score < (better || win).score) better = r;
    };
    // Each crossing pair once, those of one tile first.
    const seen = new Set(), xs = [];
    for (const [k1, k2] of win.xs) {
      const key = Math.min(k1, k2) * 1e4 + Math.max(k1, k2);
      if (!seen.has(key)) { seen.add(key); xs.push([k1, k2]); }
    }
    xs.sort((x, y) => Number(shares(pairs[y[0]], pairs[y[1]])) - Number(shares(pairs[x[0]], pairs[x[1]])));
    for (const [k1, k2] of xs) {
      if (better || budget <= 0) break;
      for (const [e1, e2] of [[0, 0], [0, 1], [1, 0], [1, 1]]) {
        if (better || budget <= 0 || pairs[k1][e1] !== pairs[k2][e2]) continue;
        const id = pairs[k1][e1];
        for (const [mk, me, ak, ae] of [[k1, e1, k2, e2], [k2, e2, k1, e1]]) {
          const d = win.ds[ak][ae], ds = win.ds.map((x) => [...x]);
          ds[mk][me] = d;
          const on = [];
          pairs.forEach((pr, k) => [0, 1].forEach((e) => { if (pr[e] === id && ds[k][e] === d && !(k === mk && e === me)) on.push(win.offs[k][e]); }));
          on.sort((x, y) => x - y);
          for (let i = 0; i <= on.length && !better; i++) {
            const offs = win.offs.map((x) => [...x]);
            offs[mk][me] = i === 0 ? on[0] - 1 : i === on.length ? on[i - 1] + 1 : (on[i - 1] + on[i]) / 2;
            tryIt(spread(grid, pairs, { ds, ways: win.ways, offs }), win.order);
          }
        }
      }
      if (!better) {
        // The later of the two laid first.
        const order = win.order.filter((k) => k !== k1 && k !== k2), i = Math.min(win.order.indexOf(k1), win.order.indexOf(k2));
        order.splice(i, 0, ...(win.order.indexOf(k1) < win.order.indexOf(k2) ? [k2, k1] : [k1, k2]));
        tryIt(pairs.map((pr, k) => [0, 1].map((e) => grid.port(pr[e], win.ds[k][e], win.offs[k][e]))), order);
      }
      // Two lines of no tile in common: the one that crosses more, from another edge at one end.
      if (!better && !shares(pairs[k1], pairs[k2])) {
        const n = (k) => win.xs.filter((x) => x.includes(k)).length, k = n(k2) > n(k1) ? k2 : k1;
        for (const e of [1, 0]) for (let d = 0; d < 4 && !better && budget > 0; d++) {
          if (d === win.ds[k][e] || !grid.edgeLanes(pairs[k][e], d).length) continue;
          const ds = win.ds.map((x) => [...x]);
          ds[k][e] = d;
          tryIt(spread(grid, pairs, { ds, ways: win.ways, offs: win.offs }), win.order);
        }
      }
    }
    if (!better) break;
    win = better;
  }
  // A line that found its way from a spare lane can leave its bundle off centre: spread once
  // more, kept if it crosses no more.
  if (win.moved) {
    const r = pass(grid, pairs, spread(grid, pairs, { ds: win.ds.map((x) => [...x]), ways: win.ways, offs: win.offs }), win.order, last.get(win.order), win.fanned);
    if (Math.floor(r.score / 1e6) <= Math.floor(win.score / 1e6)) win = r;
  }
  // A line that jogs a step (two turns GAP apart, too close for their corners) lines up: the
  // bundle at one of its ends slides a lane, all its lines together, so they stay GAP apart;
  // only when no slide does, the line alone moves a lane and the lines beside it on that side
  // move along (the bundle then skips a lane: better than a corner drawn at half its radius).
  // The winner's lanes with its blocks' fans laid as fans, if that crosses no more.
  if (!win.fanned) {
    const r = pass(grid, pairs, spread(grid, pairs, { ds: win.ds.map((x) => [...x]), ways: win.ways, offs: win.offs, geo: true }), win.order, null, true);
    if (Math.floor(r.score / 1e6) <= Math.floor(win.score / 1e6) && (!fanWin || r.score < fanWin.score)) fanWin = r;
  }
  // From the winner, and from the best pass laid as a fan (its fan in the order of where its
  // lines go, which a slide keeps): the better.
  const unjog = (win) => {
  for (let budget = JOGS; budget > 0;) {
    let better = null;
    for (const slide of [true, false]) {
      for (let k = 0; k < pairs.length && !better && budget > 0; k++) {
        for (const [e, v] of shortJogs(win.pts[k])) {
          if (better || budget <= 0) break;
          const id = pairs[k][e], d = win.ds[k][e], dv = d < 2 ? v.x : v.y;
          if (!dv) continue;
          const offs = win.offs.map((x) => [...x]), free = grid.edgeLanes(id, d), on = [];
          pairs.forEach((pr, k2) => [0, 1].forEach((e2) => { if (pr[e2] === id && win.ds[k2][e2] === d) on.push([k2, e2]); }));
          if (slide) for (const [k2, e2] of on) offs[k2][e2] += dv;
          else {
            const s = Math.sign(dv), ahead = on.filter(([k2, e2]) => s * (offs[k2][e2] - offs[k][e]) > 0).sort((x, y) => s * (offs[x[0]][x[1]] - offs[y[0]][y[1]]));
            let o = (offs[k][e] += dv);
            for (const [k2, e2] of ahead) { if (s * (offs[k2][e2] - o) < GAP) offs[k2][e2] = o + s * GAP; o = offs[k2][e2]; }
          }
          // Kept on the edge's lanes, and within two lanes of the middle.
          const mean = on.reduce((t, [k2, e2]) => t + offs[k2][e2], 0) / on.length, mid = lanes(on.length).reduce((t, o) => t + o, 0) / on.length;
          if (!on.every(([k2, e2]) => free.includes(offs[k2][e2])) || Math.abs(mean - mid) > 2 * GAP + 0.5) continue;
          const ports = pairs.map((pr, k2) => [0, 1].map((e2) => grid.port(pr[e2], win.ds[k2][e2], offs[k2][e2])));
          // Each line keeps to its way so far where it can, so the fan stays as it was; laid in
          // the order that won, else in each order a round starts with.
          grid.hints = win.ways.map((w) => new Set(w));
          for (const order of slide ? [win.order, ...orders, nestOrder(orders[0], ports)] : [win.order]) {
            if (better || budget <= 0) break;
            budget--;
            const r = pass(grid, pairs, ports, order, null, win.fanned);
            if (r.score < win.score) better = r;
          }
          grid.hints = null;
        }
      }
      if (better) break;
    }
    if (!better) break;
    win = better;
  }
  return win;
  };
  win = unjog(win);
  if (fanWin && fanWin !== win && fanWin.score < win.score + JOGGED + SKIPPED) {
    const w2 = unjog(fanWin);
    if (w2.score < win.score) win = w2;
  }
  // A line still a long way round: from another edge at one end, if the whole is better for it.
  const longer = (k) => { const q = win.pts[k], n = q.length - 1; let l = 0; for (let i = 0; i < n; i++) l += Math.abs(q[i + 1].x - q[i].x) + Math.abs(q[i + 1].y - q[i].y); return l - Math.abs(q[n].x - q[0].x) - Math.abs(q[n].y - q[0].y); };
  const jogs = (w) => w.pts.filter((p) => p && shortRun(p)).length;
  for (let budget = LONGS; budget > 0;) {
    let better = null;
    const long = pairs.map((_, k) => k).filter((k) => longer(k) > LONG).sort((x, y) => longer(y) - longer(x));
    for (const k of long) for (const e of [0, 1]) for (let d = 0; d < 4 && !better && budget > 0; d++) {
      // (an edge that faces the other tile, not a lower tile's bottom)
      const u = grid.at.get(pairs[k][e]), v = grid.at.get(pairs[k][1 - e]), [di, dj] = DIRS[d];
      if (d === win.ds[k][e] || di * (v.x - u.x) + dj * (v.y - u.y) <= 0 || d === 0 && u.y > v.y + T / 2 || !grid.edgeLanes(pairs[k][e], d).length) continue;
      const ds = win.ds.map((x) => [...x]);
      ds[k][e] = d;
      budget--;
      const r = pass(grid, pairs, spread(grid, pairs, { ds, ways: win.ways, offs: win.offs, geo: win.fanned }), win.order, null, win.fanned);
      // (never at the price of a line that jogs a step)
      if (r.score < win.score && jogs(r) <= jogs(win)) better = r;
    }
    if (!better) break;
    win = better;
  }
  return nest(pairs.map(([a, b], k) => mkPipe(a, b, win.pts[k])));
}

/** shortRun: whether a line has a run between two turns shorter than two corners (2 R0).
 * @param {MapPoint[]} pts */
function shortRun(pts) {
  const q = mkPipe('', '', pts).pts;
  for (let i = 1; i + 2 < q.length; i++) if (Math.abs(q[i + 1].x - q[i].x) + Math.abs(q[i + 1].y - q[i].y) < 2 * R0) return true;
  return false;
}

/** shortJogs: where a line steps a lane aside: a run between two turns shorter than two corners
 * (2 R0), or a hump round one (up, across, and down a step further); each as the move of one end
 * that would line it up: [end, by], the end nearer it first. @param {MapPoint[]} pts
 * @returns {[number, MapPoint][]} */
function shortJogs(pts) {
  const q = mkPipe('', '', pts).pts, out = [];
  const run = (i) => ({ x: q[i + 1].x - q[i].x, y: q[i + 1].y - q[i].y }), len = (v) => Math.abs(v.x) + Math.abs(v.y);
  const add = (i, v) => {
    const a = [0, v], b = [1, { x: -v.x, y: -v.y }];
    out.push(...(i - 1 <= q.length - 3 - i ? [a, b] : [b, a]));
  };
  for (let i = 1; i + 2 < q.length; i++) {
    const v = run(i);
    if (len(v) < 2 * R0) add(i, v);
    if (i >= 2 && i + 3 < q.length) {
      const u = run(i - 1), w = run(i + 1), side = { x: u.x + w.x, y: u.y + w.y };
      if (len(side) === GAP && len(u) <= 4 * GAP && len(w) <= 4 * GAP) add(i, side);
    }
  }
  return out;
}

/** nest grows the corners of a bundle that turns together, so they stay concentric: a corner
 * with k corners of the same turn inside it, GAP apart on the diagonal, takes R0 + k * GAP, as
 * far as its runs hold it. @param {MapPipe[]} pipes @returns {MapPipe[]} */
function nest(pipes) {
  const sign = (v) => (v > 0.5 ? 1 : v < -0.5 ? -1 : 0);
  /** @type {Map<string, boolean>} */
  const corners = new Map();
  const turnAt = (p, i) => {
    const u = p.pts[i - 1], q = p.pts[i], v = p.pts[i + 1];
    const ix = sign(q.x - u.x), iy = sign(q.y - u.y), ox = sign(v.x - q.x), oy = sign(v.y - q.y);
    return { q, key: `${ix},${iy},${ox},${oy}`, cx: ox - ix, cy: oy - iy }; // (cx, cy): towards the corner's centre
  };
  for (const p of pipes) for (let i = 1; i < p.pts.length - 1; i++) { const t = turnAt(p, i); corners.set(`${t.q.x},${t.q.y},${t.key}`, true); }
  for (const p of pipes) {
    p.radii = p.radii.map((r, k) => {
      const t = turnAt(p, k + 1);
      let n = 0;
      while (n < LANES && corners.has(`${t.q.x + (n + 1) * GAP * t.cx},${t.q.y + (n + 1) * GAP * t.cy},${t.key}`)) n++;
      // No more than its runs hold (pipePath would cut it): half a run between two corners, a
      // whole end run.
      const P = p.pts, i = k + 1, run = (u, v) => Math.abs(u.x - v.x) + Math.abs(u.y - v.y);
      const room = Math.min(run(P[i - 1], P[i]) / (i > 1 ? 2 : 1), run(P[i], P[i + 1]) / (i < P.length - 2 ? 2 : 1));
      return Math.max(R0, Math.min(R0 + n * GAP, Math.floor(room / GAP) * GAP));
    });
  }
  return pipes;
}

/** pass lays every line from its ports, in order, kept apart from the lines laid before it.
 * @param {Grid} grid @param {string[][]} pairs @param {Port[][]} ports @param {number[]} order
 * @returns {{score: number, pts: MapPoint[][], ds: number[][], offs: number[][], ways: number[][], moved: boolean}} */
function pass(grid, pairs, ports, order, prev, fanned = false) {
  const at = grid.at;
  grid.reset();
  /** @type {Map<string, number[]>} "id/edge" -> the lanes its lines hold */
  const use = new Map();
  const hold = (p, on, k) => {
    const key = `${p.id}/${p.d}`, l = (use.get(key) || []).filter((o) => o !== p.off);
    use.set(key, on ? [...l, p.off] : l);
    const c = p.j * grid.w + p.i;
    if (c >= 0 && c < grid.held.length) { if (on) grid.held[c] = k; else if (grid.held[c] === k) grid.held[c] = -1; }
  };
  ports.forEach((pp, k) => pp.forEach((p) => hold(p, true, k)));
  const pts = new Array(pairs.length), ds = ports.map(([s, e]) => [s.d, e.d]), offs = ports.map(([s, e]) => [s.off, e.off]), ways = pairs.map(() => []);
  /** @type {{r: Object|null, moved: boolean, gapped: boolean, bad: boolean}[]} how each line was laid */
  const lines = new Array(pairs.length);
  let bad = 0, gapped = 0, cost = 0, moved = false;
  // A pass before in this order: while the lines laid so far are its, and this one's ports are
  // too, its way stands, if it keeps off the ports' points it now must.
  const same = (p, q) => p.id === q.id && p.d === q.d && p.off === q.off;
  let again = !!prev && prev.order === order && !!prev.fanned === fanned;
  // Fanned: how many lanes out each line of a block's fan (a tile's lines on one edge, all to
  // tiles of its block) runs before it may turn: the lines going one way along the edge, the
  // outer first (0), each one further in a lane further out.
  const depth = new Array(pairs.length).fill(0);
  if (fanned) {
    const by = new Map();
    ports.forEach(([s0], k) => { const key = `${s0.id}/${s0.d}`; if (!by.has(key)) by.set(key, []); by.get(key).push(k); });
    for (const ks of by.values()) {
      if (!ks.every((k) => grid.member(pairs[k][0]) & grid.member(pairs[k][1]))) continue;
      const way = (k) => { const [s0, e0] = ports[k], v = s0.d < 2 ? e0.at.x - s0.at.x : e0.at.y - s0.at.y; return Math.abs(v) < GAP / 2 ? 0 : Math.sign(v); };
      ks.filter((k) => way(k) < 0).sort((x, y) => ports[x][0].off - ports[y][0].off).forEach((k, i) => { depth[k] = i; });
      ks.filter((k) => way(k) > 0).sort((x, y) => ports[y][0].off - ports[x][0].off).forEach((k, i) => { depth[k] = i; });
    }
  }
  /** fan: the way from s with its first depth[k] steps straight out, if they are free. */
  const fan = (k, s, e) => {
    const n = depth[k], [di, dj] = DIRS[s.d], W = grid.w, pre = [];
    for (let i = 0; i < n; i++) {
      const c = (s.j + dj * i) * W + s.i + di * i, h = grid.held[c];
      if (grid.isWall(s.i + di * i, s.j + dj * i) || grid.state[c] || (h >= 0 && h !== k)) return null;
      pre.push(c);
    }
    const s2 = { ...s, i: s.i + di * n, j: s.j + dj * n };
    const h2 = grid.held[s2.j * W + s2.i];
    if (h2 >= 0 && h2 !== k) return null;
    const r = grid.search(pairs[k], [s2], [e], true);
    return r && { ...r, s, cells: [...pre, ...r.cells], cost: r.cost + n * STEP };
  };
  for (const k of order) {
    const [s, e] = ports[k];
    grid.me = k;
    let L = again && same(s, prev.ports[k][0]) && same(e, prev.ports[k][1]) ? prev.lines[k] : null;
    if (L && (!L.r || L.bad || L.r.cells.some((c) => grid.held[c] >= 0 && grid.held[c] !== k && !(L.moved && (c === s.j * grid.w + s.i || c === e.j * grid.w + e.i))))) L = null;
    if (L) {
      if (L.moved) { hold(s, false, k); hold(e, false, k); hold(L.r.s, true, k); hold(L.r.e, true, k); }
    } else {
      again = false;
      L = { r: null, moved: false, gapped: false, bad: false };
      // Its lanes; else the middle of a free edge of its tiles, or the next lane of a bundle there,
      // kept apart from the other lines; only when the map has no such way does it share a run.
      let r = (depth[k] && fan(k, s, e)) || grid.search(pairs[k], [s], [e], true);
      if (!r) {
        L.moved = true;
        hold(s, false, k); hold(e, false, k);
        const ss = spare(grid, use, pairs[k], true), se = spare(grid, use, pairs[k], false);
        // Else by the edge of a block of neither tile, if not between its tiles.
        r = grid.search(pairs[k], ss, se, true) || grid.search(pairs[k], ss, se, true, true, false);
        // Only through a gap of a block: kept apart all the same.
        if (!r && (r = grid.search(pairs[k], ss, se, true, false))) L.gapped = true;
        hold(r ? r.s : s, true, k); hold(r ? r.e : e, true, k);
      } else if (STEP * (r.cells.length - 1) - Math.abs(s.at.x - e.at.x) - Math.abs(s.at.y - e.at.y) > DETOUR) {
        // A long way round from its lanes: the middle of another edge, or the next lane of a
        // bundle there, if that is cheaper (a closed lane by the badge, a bundle in the way).
        hold(s, false, k); hold(e, false, k);
        const r2 = grid.search(pairs[k], spare(grid, use, pairs[k], true), spare(grid, use, pairs[k], false), true);
        if (r2 && r2.cost < r.cost) { r = r2; L.moved = true; }
        hold(r.s, true, k); hold(r.e, true, k);
      }
      if (!r) { L.bad = true; r = grid.search(pairs[k], [s], [e], false) || grid.search(pairs[k], [s], [e], false, false); }
      L.r = r;
    }
    lines[k] = L;
    const r = L.r;
    if (L.moved) moved = true;
    if (L.gapped) gapped++;
    if (L.bad) bad++;
    if (r) {
      grid.lay(pairs[k], r.cells);
      // A way's cost as it is: without what keeping to a hinted way took off.
      const hint = grid.hints && grid.hints[k];
      pts[k] = grid.path(r); cost += r.cost + (hint ? HINT * r.cells.filter((c, i) => i && hint.has(c)).length : 0); ds[k] = [r.s.d, r.e.d]; offs[k] = [r.s.off, r.e.off]; ways[k] = r.cells;
    } else pts[k] = fallback(at.get(pairs[k][0]), at.get(pairs[k][1]));
  }
  // A bundle with a lane left free in it reads as a line missing: SKIPPED each.
  const lanesOn = new Map();
  ports.forEach((pp, k) => [0, 1].forEach((e) => {
    const id = pairs[k][e], d = ds[k][e];
    if (d === 1 && grid.tagged(id)) return;
    const key = `${id}/${d}`;
    lanesOn.set(key, [...(lanesOn.get(key) || []), offs[k][e]]);
  }));
  let skipped = 0;
  for (const l of lanesOn.values()) { l.sort((x, y) => x - y); skipped += l.filter((o, i) => i && o - l[i - 1] > GAP + 0.5).length; }
  const jogged = pts.filter((p) => p && shortRun(p)).length;
  return { score: bad * 1e9 + gapped * 1e8 + grid.crossings * 1e6 + jogged * JOGGED + skipped * SKIPPED + cost, pts, ds, offs, ways, moved, xs: grid.xs, order, ports, lines, fanned };
}

/** spare: where one more line can leave a tile: the middle of an edge with no lines, or the lane
 * that keeps an edge's bundle centred. @param {Grid} grid @param {Map<string, number[]>} use the
 * lanes held, per "id/edge" @param {string[]} pair @param {boolean} first the pair's first tile,
 * else its second @returns {Port[]} */
function spare(grid, use, [a, b], first) {
  const u = grid.at.get(a), v = grid.at.get(b);
  const costs = edgeCosts(first, Math.abs(u.y - v.y) < T / 2), id = first ? a : b;
  return [0, 1, 2, 3].flatMap((d) => {
    const l = use.get(`${id}/${d}`) || [], free = grid.edgeLanes(id, d);
    if (d === 1 && grid.tagged(id)) return free.filter((o) => !l.includes(o)).map((o) => grid.port(id, d, o, costs[d]));
    const o = !l.length ? 0 : l.length % 2 ? Math.max(...l) + GAP : Math.min(...l) - GAP;
    const o2 = free.includes(o) ? o : !l.length ? null : l.length % 2 ? Math.min(...l) - GAP : Math.max(...l) + GAP;
    return o2 !== null && free.includes(o2) && !l.includes(o2) ? [grid.port(id, d, o2, costs[d])] : [];
  });
}

/** layPipes lays out the pipes of these lines: one per link between two tiles on the map.
 * @param {string[][]} lines @param {Map<string, MapNode>} at @param {Map<string, string>} [groups]
 * an agent's project, for the clusters lines go round @returns {MapPipe[]} */
function layPipes(lines, at, groups) {
  const ok = lines.filter(([a, b]) => a !== b && at.has(a) && at.has(b));
  return layOn(new Grid(at, groups), ok);
}

/**
 * How the map lays out its pipes. Drawing, hit-testing, comets and the preview of a line being
 * drawn all take their pipes from here.
 * @typedef {Object} Router
 * @property {(lines: string[][], at: Map<string, MapNode>, groups?: Map<string, string>) => MapPipe[]} layPipes
 */
/** @type {Router} */
export const pipeRouter = { layPipes };

/** route: a route of its own from one tile to another, on a grid with lines on it already: from
 * a free lane of whichever edges serve best, kept off the other lines if it can be.
 * @param {Grid} grid @param {string} from @param {string} to @returns {MapPoint[]} */
export function route(grid, from, to) {
  const u = grid.at.get(from), v = grid.at.get(to);
  const s = allLanes(grid, [from, to], true), e = allLanes(grid, [from, to], false);
  const r = grid.search([from, to], s, e, true) || grid.search([from, to], s, e, false) || grid.search([from, to], s, e, false, false);
  if (!r) return fallback(u, v);
  grid.lay([from, to], r.cells);
  return grid.path(r);
}

/** mark puts a pipe already laid on a grid: its points and runs, off its tiles. @param {Grid} grid @param {MapPipe} p */
export function mark(grid, p) {
  const W = grid.w, cells = [];
  for (let k = 1; k < p.pts.length; k++) {
    const u = p.pts[k - 1], v = p.pts[k];
    const n = Math.round(Math.max(Math.abs(v.x - u.x), Math.abs(v.y - u.y)) / STEP);
    for (let s = k > 1 ? 1 : 0; s <= n; s++) {
      const i = Math.round((u.x + ((v.x - u.x) * s) / (n || 1) - grid.x0) / STEP), j = Math.round((u.y + ((v.y - u.y) * s) / (n || 1) - grid.y0) / STEP);
      if (!grid.isWall(i, j)) cells.push(j * W + i);
    }
  }
  grid.lay([p.a, p.b], cells);
}
