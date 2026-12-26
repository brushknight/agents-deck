// The map's pipes as geometry: a link's line (laid out by rules/mapRouter.js), the route two
// agents' messages take, the "?" of an unknown sender, a pipe's drawn path with its round corners,
// how far a point is from one, the comets' trains and timing, and where a dropped tile lands on
// the grid. Pure functions: nothing here draws (atoms/mapPaint.js strokes these paths).

import { T, GRID, R0, TAG_H, mkPipe, Grid, gapOf, route, mark } from './mapRouter.js';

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

// UNKNOWN: the sender of a message the deck couldn't tie to an agent (an MCP call without one).
// Such messages come from a small "?" node beside the agent that got them.
export const UNKNOWN = 'unknown';
/** @param {string} to */
export const unknownID = (to) => `?>${to}`;

// QNODE: the "?" node, in map units: how far from its agent, and its radius.
export const QNODE = { off: 70, r: 13 };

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
 * @property {Object|null} router
 * @property {MapPipe[]} pipes
 */
/** @type {PipeMemo} */
const hierMemo = { key: '', router: null, pipes: [] };

/** hierarchyPipes: a pipe for every link. @param {MapData} m @param {Map<string, MapNode>} at
 * @param {{ layPipes: Function }} router @param {Map<string, string>} groups an agent's project @returns {MapPipe[]} */
export function hierarchyPipes(m, at, router, groups) {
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
// tile to the receiver's (AgentMap's comet). Two linked agents' comets fly along their link's line,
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
export function pipePath(p) {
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

/** traceAlong adds to a path (a canvas's, or a Path2D: anything with moveTo, lineTo and arc) the
 * part of a pipe's path between two distances from its start. @param {CanvasRenderingContext2D|Path2D} c
 * @param {PipePath} path @param {number} from @param {number} to */
export function traceAlong(c, path, from, to) {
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
export function tracePipe(c, p) {
  const path = pipePath(p);
  traceAlong(c, path, 0, path.len);
}

/** pipeDist: how far a point is from a pipe as drawn, corners included. @param {MapPipe} p
 * @param {MapPoint} q @returns {number} */
export function pipeDist(p, q) {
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

// ---- comets: trains and timing --------------------------------------------------------------

/** busyness: the pair's messages in the last hour, both ways. @param {MapTraffic[]} traffic @param {string} a @param {string} b */
export function busyness(traffic, a, b) {
  let n = 0;
  for (const t of traffic || []) if ((t.from === a && t.to === b) || (t.from === b && t.to === a)) n += t.count1h || 0;
  return n;
}

/** trainOf: comets per message, 1, 2 or 3, from the pair's last hour (1, 2 to 5, 6 or more). @param {number} n */
export const trainOf = (n) => (n >= 6 ? 3 : n >= 2 ? 2 : 1);

/** cometMs: how long one comet takes on a line of len map units, at the motion's speed (art/mapArt.js
 * MOTION.comet). @param {number} len @param {{ speed: number, tail: number }} comet */
export const cometMs = (len, comet) => ((len + comet.tail) / comet.speed) * 1000;

// ---- dropping tiles on the grid -------------------------------------------------------------

// SNAP_ANCHOR: the point of a tile that lands on the grid when it is dragged: 'centre' puts tile
// centres on grid points, so ports and pipes run on grid lines; 'corner' puts top-left corners there
// (a tile is 5 grid steps wide, so its centre then sits half a step off). One line to switch; the
// server's arranged positions must follow the same anchor.
/** @type {'centre' | 'corner'} */
const SNAP_ANCHOR = 'centre';
const ANCHOR = SNAP_ANCHOR === 'centre' ? T / 2 : 0; // from a tile's top-left to its anchor, both axes

/** onGrid: where a tile's top-left goes so its anchor sits on the nearest grid point, on one axis.
 * @param {number} v a top-left coordinate @returns {number} */
export const onGrid = (v) => Math.round((v + ANCHOR) / GRID) * GRID - ANCHOR;

// A dropped tile keeps at least this much air to every other tile and its tag: a grid step, the
// gap of a cluster's cells (144 apart), so a pipe can still pass between them.
const DROP_AIR = GRID;

/** freeSpot: the move nearest d, on the grid steps round it, that puts none of the tiles moved on
 * or against another tile or its tag (DROP_AIR); d itself when it already does.
 * @param {MapNode[]} moved @param {MapNode[]} others @param {MapPoint} d @returns {MapPoint} */
export function freeSpot(moved, others, d) {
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
