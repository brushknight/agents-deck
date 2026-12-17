// AgentMap: the agent map (Deck > Map): every agent as its deck tile on one layer that a single
// CSS transform pans and zooms, and one canvas underneath for the lines. The page reads the
// positions (GET /v1/map) and hands them in with setData; the map saves a drag, the view and the
// links through the commands it is given. Dragging never changes a link: there is one line per
// link between two agents, from the tile higher on the map, laid out by rules/mapRouter.js.
// Nothing is drawn while nothing changes.
//
// AgentMap(root, deps) draws the map into root and returns it: setData(m), render(),
// comet(ev), select(ids, add), sel, wall, cv. Its parts: organisms/MapLegend.js, MapTip.js; the
// geometry in rules/mapPipes.js and mapLinks.js; the looks in rules/mapLook.js; the canvas
// painting in atoms/mapPaint.js; the colours in art/mapArt.js.

import { h } from '../atoms/dom.js';
import { toolIcon, linkIcon, clockIcon } from '../atoms/mapIcons.js';
import { halfVars } from '../atoms/halfTint.js';
import { strokeRoute, strokeLink, strokeLines, paintUnknown, paintComet, dimLook } from '../atoms/mapPaint.js';
import { MapLegend } from './MapLegend.js';
import { MapTip } from './MapTip.js';
import { T, GRID, pipeRouter } from '../rules/mapRouter.js';
import { hierarchyPipes, trafficPipes, pipePath, pipeDist, UNKNOWN, unknownID, busyness, trainOf, cometMs, onGrid, freeSpot } from '../rules/mapPipes.js';
import { DOT_AT, LINK_HIT, TELL, sameLink, linkedLines, sideAt, freeRoute } from '../rules/mapLinks.js';
import { FILTERS, lookOf, tagOf } from '../rules/mapLook.js';
import { dim } from '../rules/halfChroma.js';
import { MOTION, LINE_PX, LINK_LOOK, TAG_COLORS } from '../art/mapArt.js';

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
 * An agent from /v1/state, as the service sends it (docs/protocol.md).
 * @typedef {Object<string, any>} DeckAgent
 */
/**
 * The writes the map makes (data/commands.js, through the page).
 * @typedef {Object} MapCommands
 * @property {(body: Object) => Promise<any>} positions  PUT /v1/map/positions: moved tiles, the view, or Tidy up
 * @property {(a: string, b: string) => Promise<any>} link  PUT /v1/links/{a}/{b}
 * @property {(a: string, b: string) => Promise<any>} unlink  DELETE /v1/links/{a}/{b}
 * @property {(id: string, body: Object) => Promise<any>} prompt  POST /v1/agents/{id}/prompt
 */
/**
 * What the map needs from the page around it.
 * @typedef {Object} MapDeps
 * @property {(a: DeckAgent, look: string) => HTMLElement} tile  the agent's deck tile, drawn in a look (lookOf)
 * @property {() => DeckAgent[]} agents  the deck's agents now
 * @property {MapCommands} commands
 * @property {(id: string) => void} open  opens an agent's sidebar
 * @property {(on: boolean) => void} wall  the wall came on or went off
 * @property {(msg: string, bad?: boolean) => void} toast
 * @property {() => boolean} hasProjects
 * @property {() => void} reload  asks for GET /v1/map again (an agent the map doesn't have yet)
 * @property {{ dpr: () => number, still: () => boolean }} screen  the window's pixel ratio; reduced motion is on
 * @property {{ wallLight: () => boolean, setWallLight: (on: boolean) => void }} prefs  the light wall, as this computer remembers it
 */
/**
 * One link, as its line is drawn (rules/mapLinks.js).
 * @typedef {Object} LinkRef
 * @property {string} a
 * @property {string} b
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
 * @property {Object|null} pipe
 */
/**
 * A comet in flight.
 * @typedef {Object} MapComet
 * @property {Object} pipe
 * @property {boolean} rev  runs from the pipe's b to its a
 * @property {number} t0  when it leaves the sender (performance.now)
 * @property {number} ms  its run, from cometMs
 */

const MIN_ZOOM = 0.125; // the server's floor (agentmap.MaxZoom 8)
const ZOOMS = [0.125, 0.15, 0.25, 0.35, 0.5, 0.67, 0.8, 1, 1.25, 1.5, 2];
// Wheel zoom, as in Figma: scale *= exp(-deltaY * WHEEL_K), at most WHEEL_STEP per event. A
// trackpad pinch (ctrl + small pixel deltas) zooms in proportion; a mouse notch (100 px or 3
// lines) is capped at a 10% step.
const WHEEL_K = 0.01;
const WHEEL_STEP = Math.log(1.1);
const SETTLE_MS = 150; // a wheel gesture ends this long after its last event

class MapView {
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
    this.cv = h('div', { class: 'mapcv', tabindex: '0', 'aria-label': 'The agent map: drag to move agents, scroll to pan, ctrl and scroll to zoom' });
    this.canvas = h('canvas', { class: 'mappipes', 'aria-hidden': 'true' });
    this.world = h('div', { class: 'mapworld' });
    this.marq = h('div', { class: 'mapmarq', hidden: true });
    this.selbox = h('div', { class: 'mapselbox', hidden: true }, h('i'), h('i'), h('i'), h('i'));
    this.hint = h('div', { class: 'maphint', hidden: true }, h('b', { text: 'No projects yet' }),
      h('span', { text: 'Agents group by project. Add your project folders, and each agent gets its project\'s tag.' }),
      h('a', { class: 'btn', href: '#agents/projects', text: 'Set up projects' }));
    this.pct = h('span', { class: 'mappct', text: '100%' });
    const btn = (label, icon, on) => h('button', { type: 'button', class: 'maptb', 'aria-label': label, title: label, onclick: on }, toolIcon(icon));
    this.arrowBtn = btn('Select and move (V)', 'arrow', () => this.setTool('arrow'));
    this.handBtn = btn('Pan (H, or hold space)', 'hand', () => this.setTool('hand'));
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
    const tools = h('div', { class: 'mapbar maptools', role: 'toolbar', 'aria-label': 'Tools' }, this.arrowBtn, this.handBtn,
      h('span', { class: 'mapsep' }),
      filt('stuck', 'Show stuck agents', 'stuck'), filt('error', 'Show agents in error', 'error'),
      h('span', { class: 'mapsep' }),
      this.arrangeBtn = btn('Tidy up: every tile you haven\'t moved goes back in order', 'arrange', () => this.arrange()),
      this.arrangeAllBtn = btn('Re-arrange all: every tile, including ones you placed', 'arrangeAll', () => this.askArrangeAll()),
      this.wallBtn = btn('Wall: full screen, for a screen on the wall (Esc leaves)', 'wall', () => this.setWall(!this.wall)));
    this.wallBtn.setAttribute('aria-pressed', 'false');
    this.arrangeBtn.classList.add('maparr');
    this.arrangeAllBtn.classList.add('maparr');
    this.lightBtn = btn('Light wall', 'light', () => this.setLight(!this.light));
    this.lightBtn.classList.add('maplight');
    tools.append(this.lightBtn);
    const zoom = h('div', { class: 'mapbar mapzoom', role: 'toolbar', 'aria-label': 'Zoom' },
      btn('Zoom out', 'minus', () => this.zoomStep(-1)), this.pct, btn('Zoom in', 'plus', () => this.zoomStep(1)),
      h('span', { class: 'mapsep' }), btn('Fit every agent', 'fit', () => this.fit()));
    this.linkSvg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    this.linkSvg.setAttribute('class', 'maplink');
    this.linkSvg.setAttribute('aria-hidden', 'true');
    this.linkLine = document.createElementNS('http://www.w3.org/2000/svg', 'line');
    this.linkSvg.append(this.linkLine);
    this.linkSvg.classList.add('off');
    this.menu = h('div', { class: 'mapmenu', role: 'menu', hidden: true });
    this.picker = h('div', { class: 'mappick', role: 'dialog', 'aria-label': 'Who it is linked with', hidden: true });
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
    this.lkA = h('i', { class: 'lkh', 'data-end': 'a', title: 'Drag this end to another agent: the link moves to it', hidden: true });
    this.lkB = h('i', { class: 'lkh', 'data-end': 'b', title: 'Drag this end to another agent: the link moves to it', hidden: true });
    this.lkDel = h('button', { type: 'button', class: 'lkb del', 'aria-label': 'Delete the link', title: 'Delete the link', onclick: () => this.unlink() }, linkIcon('delete'));
    this.lkBar = h('div', { class: 'lkbar', role: 'toolbar', 'aria-label': 'Link', hidden: true }, this.lkDel);
    this.lk = h('div', { class: 'maplk' }, this.lkA, this.lkB, this.lkBar);
    this.lk.addEventListener('keydown', (e) => { if (e.key === 'Escape') { e.preventDefault(); this.lkSel = null; this.schedule(); this.cv.focus({ preventScroll: true }); } });
    this.cv.append(this.canvas, this.world, this.marq, this.selbox, this.linkSvg, this.lk, tools, zoom, this.hint, this.menu, this.picker);
    this.legend = MapLegend({ cv: this.cv, tile: deps.tile });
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
        box = h('div', { class: 'mnode', 'data-id': n.id });
        // Connector dots at the edge midpoints, shown on hover (the design), and the badge of an agent a line can't go to.
        for (const side of Object.keys(DOT_AT)) box.append(h('i', { class: `mdot ${side}`, 'data-side': side, 'aria-hidden': 'true' }));
        box.append(h('span', { class: 'lknob', 'aria-hidden': 'true' }, linkIcon('no')));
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
    const [tagName, tagColor] = tagOf(a, this.deps.hasProjects(), TAG_COLORS);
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
    if (!a) box.append(h('div', { class: 'ghostnd', text: 'gone', title: `${n.id}: not on the deck now` }));
    if (a?.stuck) box.append(h('span', { class: 'mk', title: 'Stuck: no change for a while' }, clockIcon()));
    if (tagName) {
      const tag = h('span', { class: 'ptag', text: tagName });
      tag.style.setProperty('--gc', look === 'half' ? dim(tagColor) : tagColor); // CSSOM: no inline styles under the CSP
      box.append(tag);
    }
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
    const dpr = this.s < 1 || this.wall ? 1 : this.deps.screen.dpr(); // the wall draws at 1x, to save power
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
        if (p.unknown) paintUnknown(c, p, { s: this.s, light: this.light, dimmed: half(p.b), font: getComputedStyle(this.cv).getPropertyValue('--f-mono') }); else strokeRoute(c, p, this.s, this.light, half(p.a) && half(p.b));
        continue;
      }
      if (!shownLine(p)) continue;
      lines.push(p);
    }
    strokeLines(c, lines, half, this.light);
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


  // ---- comets: one per traffic event, along its line, then gone ------------------------------

  /** comet starts one for a traffic event (GET /v1/events "traffic"). @param {MapTraffic} ev */
  comet(ev) {
    if (!ev || this.deps.screen.still() || document.hidden) return;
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
    const ms = cometMs(pipePath(p).len, MOTION.comet); // the drawn length, corners included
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
      const head = ((now - m.t0) / 1000) * M.speed; // linear: the head's distance from the sender
      // Colour says direction only: orange along the line (from the higher agent, or the way its first
      // message went), pale against it. Half chroma when both agents are idle, as the line is.
      let look = m.rev ? (this.light ? M.backLight : M.back) : M.out;
      if (this.looks.get(m.pipe.a) === 'half' && this.looks.get(m.pipe.b) === 'half') look = dimLook(look);
      paintComet(c, m, look, M, head, this.s, dpr);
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
    this.setLight(on && this.deps.prefs.wallLight());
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
    this.deps.prefs.setWallLight(on);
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
    const go = h('button', { type: 'button', role: 'menuitem', class: 'mapmi', text: 'Move every tile', onclick: () => { this.closeMenus(); this.arrange(true); } });
    const no = h('button', { type: 'button', role: 'menuitem', class: 'mapmi', text: 'Cancel', onclick: () => { this.closeMenus(); this.cv.focus({ preventScroll: true }); } });
    this.menu.replaceChildren(h('div', { class: 'mapmh', text: 'Re-arrange all' }), h('p', { class: 'mapmt', text: 'Moves every tile, including ones you placed.' }), go, no);
    const b = this.arrangeAllBtn.getBoundingClientRect(), c = this.cv.getBoundingClientRect();
    this.place(this.menu, { x: b.left - c.left, y: b.bottom - c.top + 6 });
    no.focus({ preventScroll: true });
  }

  /** arrange puts every tile nobody moved by hand back in the automatic layout, and fits the map
   * to it. Tiles you moved stay where you put them, unless all is set (Re-arrange all).
   * @param {boolean} [all] */
  async arrange(all = false) {
    try {
      await this.deps.commands.positions(all ? { arrange: true, all: true } : { arrange: true });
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
      this.deps.commands.positions({ zoom: this.s, center: c }).catch(() => {});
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
          const g = h('div', { class: 'mapghost', 'aria-hidden': 'true' });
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
    this.tip = MapTip({ map: this }); // the hover tooltip: its own listeners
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
    const item = h('button', { type: 'button', role: 'menuitem', class: 'mapmi', text: 'Link with…',
      title: 'Choose the agents it is linked with', onclick: () => this.openPicker(id, p) });
    this.menu.replaceChildren(h('div', { class: 'mapmh', text: this.titleOf(id) }), item);
    this.place(this.menu, p);
    item.focus({ preventScroll: true });
  }

  /** openPicker: the other agents, with a filter box: choosing one links id with it, or unlinks the
   * two when they are linked already (marked). @param {string} id @param {MapPoint} p */
  openPicker(id, p) {
    this.closeMenus();
    const linked = this.linkedWith(id);
    const filter = h('input', { type: 'text', class: 'mappf', placeholder: 'Find an agent', 'aria-label': 'Find an agent', spellcheck: 'false', autocomplete: 'off' });
    const list = h('div', { class: 'mappl', role: 'listbox' });
    const choose = (to) => { this.closeMenus(); this.cv.focus({ preventScroll: true }); this.saveLinks([{ a: id, b: to, on: !linked.has(to) }]); };
    const others = this.data.nodes.filter((n) => n.id !== id && this.agentOn(n.id)).map((n) => ({ id: n.id, title: this.titleOf(n.id) }))
      .sort((a, b) => a.title.localeCompare(b.title));
    const fill = () => {
      const q = filter.value.trim().toLowerCase();
      const rows = [];
      for (const o of others) {
        if (q && !o.title.toLowerCase().includes(q) && !o.id.includes(q)) continue;
        const on = linked.has(o.id);
        rows.push(h('button', { type: 'button', role: 'option', class: `mappo${on ? ' cur' : ''}`, 'aria-selected': String(on),
          title: on ? 'Linked: choose to unlink' : 'Choose to link', onclick: () => choose(o.id) },
        h('span', { text: o.title }), h('small', { text: o.id })));
      }
      if (!rows.length) rows.push(h('div', { class: 'mappe', text: 'No agent matches' }));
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
    this.picker.replaceChildren(h('div', { class: 'mapmh', text: `${this.titleOf(id)} linked with` }), filter, list);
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
        await (ch.on ? this.deps.commands.link(ch.a, ch.b) : this.deps.commands.unlink(ch.a, ch.b));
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
    const res = await Promise.allSettled(notes.map((n) => this.deps.commands.prompt(n.to, { text: n.text, mode: 'queue' })));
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

  /** linkAt: the link's line within LINK_HIT screen pixels of a map point, the nearest.
   * @param {MapPoint} q @returns {LinkRef|null} */
  linkAt(q) {
    let best = null, bd = LINK_HIT / this.s;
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
      strokeLink(c, hov, s, LINK_LOOK.halo, LINK_LOOK.haloW, undefined, 'round');
      strokeLink(c, hov, s, LINK_LOOK.hover, LINK_LOOK.w);
    }
    const ghost = this.linkPipe(d?.old);
    if (ghost) strokeLink(c, ghost, s, LINK_LOOK.ghost, LINK_LOOK.ghostW, LINK_LOOK.ghostDash);
    const sel = !ghost && this.linkPipe(this.lkSel);
    if (sel) strokeLink(c, sel, s, LINK_LOOK.sel, LINK_LOOK.w);
    let line = null;
    if (d) {
      if (d.over) line = this.snapPipe(d.src, d.over, at);
      if (!line) line = freeRoute(d.from, d.side, d.at);
    }
    if (line) strokeLink(c, line, s, LINK_LOOK.sel, LINK_LOOK.w, LINK_LOOK.dash);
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
      await this.deps.commands.positions({ nodes });
    } catch (e) {
      this.held = null;
      this.deps.toast(`The move wasn't saved: ${e.message}`, true);
    }
  }
}

/** @param {HTMLElement} root @param {MapDeps} deps */
export function AgentMap(root, deps) {
  return new MapView(root, deps);
}
