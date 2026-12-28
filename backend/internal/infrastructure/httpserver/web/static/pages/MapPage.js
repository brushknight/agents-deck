// MapPage: the agent map (#map): every agent as its deck tile on one canvas, with the links
// between them and the messages they send (organisms/AgentMap.js). A tile opens the agent's
// sidebar over the map (#map/<id>). The map is one live element: once drawn it stays, and the
// state, the map and the traffic events keep it current.
//
// MapPage(ctx): the page reads the map through data/queries.js and writes through
// data/commands.js; pages/app.js hands it what it may not touch itself:
//   store            what the pages have read (S): page, arg
//   agents()         the agents in the deck's state
//   hasProjects()    the deck has projects (a tile's tag is its project, else its folder)
//   fx(a)            an agent's egg bursting, its pet popping in (its tile shows it)
//   toast            a note at the bottom
//   go(hash)         opens an address (an agent's sidebar over the map)
//   onWall(on)       the wall came on or went off (the sidebar closes)
//   screen           { dpr(), still() }: the window's pixel ratio; reduced motion is on
//   prefs            { wallLight(), setWallLight(on) }: what this browser remembers for the wall
// Returns { route, el, live, load, render, setData, comet, follow, focus, wall, menuOpen }:
// route is what router.add takes.

import { h } from '../atoms/dom.js';
import { chipColor } from '../atoms/swatch.js';
import { dimDrawing } from '../atoms/halfTint.js';
import { AgentTile } from '../organisms/AgentTile.js';
import { AgentMap } from '../organisms/AgentMap.js';
import { tileClass } from '../rules/look.js';
import { dim } from '../rules/halfChroma.js';
import { TERM } from '../art/colors.js';
import * as queries from '../data/queries.js';
import * as commands from '../data/commands.js';

export function MapPage(ctx) {
  const S = ctx.store;
  let view = null;
  const el = h('div', { class: 'mapwrap' });
  const tiles = new Map();

  // tile: an agent's deck tile for the map, in its look (rules/mapLook.js lookOf). Idle: every
  // colour at half chroma (dim), the drawing's own through dimDrawing; it is drawn again at full
  // colour when the agent wakes.
  function tile(a, look) {
    const props = { agent: a, selected: a.id === S.arg, current: a.id === S.arg && S.page === 'home', fx: ctx.fx(a) };
    let t = tiles.get(a.id);
    if (!t) { t = AgentTile(props); tiles.set(a.id, t); } else t.update(props);
    const half = look === 'half';
    if ((t.spr.dataset.half || '') !== (half ? t.spr.dataset.pose : '')) {
      if (!half) {
        delete t.spr.dataset.pose;
        t.update(props);
      } else {
        const svg = t.spr.querySelector('svg');
        if (svg) dimDrawing(svg);
      }
      t.spr.dataset.half = half ? t.spr.dataset.pose : '';
    }
    const chip = tileClass(a) === 'wait' ? TERM : chipColor(a);
    t.ch.style.background = half ? dim(chip) : chip;
    return t.el;
  }

  // load asks for the map (the deck gives an agent its spot when it joins; a read changes
  // nothing). A read asked for while another is on its way runs right after it.
  let loading = false;
  let next = false;
  async function load() {
    if (loading) { next = true; return; }
    loading = true;
    try {
      const m = await queries.deckMap();
      if (S.page === 'map') view?.setData(m);
    } catch (e) {
      if (e.status !== 401 && e.status !== queries.STALE_VIEW) ctx.toast(`The map didn't load: ${e.message}`, true);
    } finally {
      loading = false;
      if (next) { next = false; load(); }
    }
  }

  // loadSoon: once a second at most, however many agents arrive at once.
  let soon = 0;
  function loadSoon() {
    if (soon) return;
    soon = setTimeout(() => { soon = 0; load(); }, 1000);
  }

  function draw() {
    if (!view) {
      view = AgentMap(el, {
        tile, agents: ctx.agents, toast: ctx.toast, hasProjects: ctx.hasProjects, reload: loadSoon,
        commands: { positions: commands.mapPositions, link: commands.linkAdd, unlink: commands.linkRemove, prompt: commands.agentPrompt },
        // An agent's sidebar opens over the map, on the right; the wall only watches.
        open: (id) => { if (!view?.wall && S.page === 'map') ctx.go(`#map/${encodeURIComponent(id)}`); },
        wall: ctx.onWall,
        screen: ctx.screen,
        prefs: ctx.prefs,
      });
    }
    if (S.arg && !view.sel.has(S.arg)) view.select([S.arg], false); // #map/<id>: its tile selected, its sidebar open
    load();
    view.render();
    return el;
  }

  return {
    route: { body: 'map-body', draw, needs: ['state'], extras: ['projects'] },
    el,
    // live: the map is drawn and on the page.
    live: () => !!view && el.isConnected,
    load,
    render: () => view?.render(),
    setData: (m) => view?.setData(m),
    comet: (ev) => view?.comet(ev),
    // follow: the address names another agent: its tile alone is selected.
    follow: (arg) => { if (arg && !(view.sel.size === 1 && view.sel.has(arg))) view.select([arg], false); },
    focus: () => view?.cv.focus({ preventScroll: true }),
    wall: () => !!view?.wall,
    // menuOpen: a tile's menu or the link picker is open (it closes first on Esc).
    menuOpen: () => !!el.querySelector('.mapmenu:not([hidden]), .mappick:not([hidden])'),
  };
}
