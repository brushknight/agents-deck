// Links on the map, as rules: which line is which, the lines the server will have once two agents
// are linked, the connector dots on a tile's edges, the line being drawn from one, and what both
// agents are told when a link changes. Pure functions.

import { T, mkPipe } from './mapRouter.js';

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

// LINK_HIT: how near (screen pixels) the pointer must come to a line to hover it. LINK_STUB: how
// far (map units) a drawn line leaves its dot before it turns.
export const LINK_HIT = 6;
const LINK_STUB = 24;

/** @type {Object<string, DotSpot>} */
export const DOT_AT = {
  t: { x: T / 2, y: 0, nx: 0, ny: -1 },
  r: { x: T, y: T / 2, nx: 1, ny: 0 },
  b: { x: T / 2, y: T, nx: 0, ny: 1 },
  l: { x: 0, y: T / 2, nx: -1, ny: 0 },
};

// TELL: what both agents are told when a link changes, typed in through the deck
// (POST /v1/agents/{id}/prompt, mode queue: when the agent is idle, never in the middle of a turn).
// Every message an agent gets about its links is worded here.
export const TELL = {
  // A title is cut at 60 characters, so a long one doesn't flood the prompt.
  name: (title, id) => `${title.length > 60 ? `${title.slice(0, 59)}…` : title} (agent ${id})`,
  linked: (other) => `You are now linked with ${other}. You can message them through the agents deck.`,
  unlinked: (other) => `You are no longer linked with ${other}.`,
};

/** sameLink: the same link, either way round (the router lays a line from the upper tile, whatever
 * order it came in). @param {LinkRef|null} x @param {LinkRef|null} y */
export const sameLink = (x, y) => !!x && !!y && (x.a === y.a && x.b === y.b || x.a === y.b && x.b === y.a);

/** linkedLines: the lines as the server has them once x and y are linked (and old, a line being
 * moved, is gone): each pair smaller id first, in order. The router lays lines in the order it
 * gets them, so a preview laid in any other order can differ from the line it becomes.
 * @param {string[][]} lines @param {string} x @param {string} y @param {LinkRef|null} [old] @returns {string[][]} */
export function linkedLines(lines, x, y, old) {
  const out = lines.filter((l) => !sameLink({ a: l[0], b: l[1] }, { a: x, b: y }) && !sameLink({ a: l[0], b: l[1] }, old));
  out.push(x < y ? [x, y] : [y, x]);
  return out.sort((u, v) => (u[0] < v[0] ? -1 : u[0] > v[0] ? 1 : u[1] < v[1] ? -1 : u[1] > v[1] ? 1 : 0));
}

/** sideAt: the edge of tile n a pipe's end q is on: t, r, b or l. @param {{x: number, y: number}} q
 * @param {{x: number, y: number}} n @returns {string} */
export function sideAt(q, n) {
  if (Math.abs(q.y - n.y) < 0.5) return 't';
  if (Math.abs(q.y - n.y - T) < 0.5) return 'b';
  return Math.abs(q.x - n.x) < 0.5 ? 'l' : 'r';
}

/** freeRoute: a line being drawn, from its dot to the pointer: out of the dot, then square
 * corners, as a pipe turns. @param {{x: number, y: number}} from @param {string} side
 * @param {{x: number, y: number}} to */
export function freeRoute(from, side, to) {
  const s = DOT_AT[side] || DOT_AT.b;
  const o = { x: from.x + s.nx * LINK_STUB, y: from.y + s.ny * LINK_STUB };
  return mkPipe('', '', [from, o, s.nx ? { x: o.x, y: to.y } : { x: to.x, y: o.y }, to]);
}
