// The router: what each address (the part after #) opens, the pages there
// are, and the frame's part of opening one: the section shown, the page lit
// in the menu, the window's title.
//
// Each page registers itself with add(name, page):
//   body     the id of the element its draw fills
//   draw     () => what goes in it
//   view     or a page component ({ el, update }) that draws into body
//            itself: the page calls view.update({ ...props(), force })
//   props    () => the view's props (what it reads, the commands)
//   needs    what it reads before it draws (queries.read names)
//   extras   what it shows when it can, and does without (an older service
//            has no Bluetooth or MCP calls)
//   section  the section it shows in, when not its own (flash: newboard)
//   nav      the menu's page it lights, when not its own; or a function of
//            the address's argument
//   top      false: no bar on top (Home and what opens from it, the kit)
//   still    true: the page's timer doesn't redraw it (its data rarely changes)
//   back     where Esc goes, when not typing
//
// Navigator (below) opens the page an address names, draws the open page and
// reads its data again now and then. Neither reads the address itself:
// main.js, the one script that talks to the browser, hands it in.

// The menu's pages, and what a bare #name opens.
export const PAGES = ['home', 'agents', 'map', 'telegram', 'boards', 'machines', 'network', 'general', 'updates', 'troubleshoot', 'about'];

// parseHash: an address (location.hash) as [page, argument].
export function parseHash(hash) {
  const raw = decodeURIComponent((hash || '').slice(1));
  const [page, ...rest] = raw.split('/');
  const arg = rest.join('/');
  if (page === 'new-board') return ['newboard', arg];
  if (page === 'flash') return ['flash', arg];
  if (page === 'board' && arg) return ['board', arg];
  if (page === 'agent' && arg) return ['agent', arg];
  if (page === 'home' && arg) return ['home', arg];
  if (page === 'map' && arg) return ['map', arg];
  if (page === 'start') return ['start', arg];
  if (page === 'agents') return ['agents', arg];
  if (page === 'help') return ['troubleshoot', ''];
  if (page === 'kit') return ['kit', '']; // every atom and molecule (pages/KitPage.js); not in the sidebar
  if (page === 'boards') return ['boards', arg];
  if (page === 'machines') return ['machines', ['invite', 'join'].includes(arg) ? arg : ''];
  return [PAGES.includes(page) ? page : 'home', ''];
}

// Router: the pages, and showing one in the frame (templates/PageFrame.js)
// and the menu (templates/Sidebar.js).
export function Router({ frame, sidebar }) {
  const pages = {};

  function add(name, { body, draw, view = null, props = () => ({}), needs = [], extras = [], section = name, nav = name, top = true, still = false, back = '' }) {
    pages[name] = { name, body, draw, view, props, needs, extras, section, nav, top, still, back };
  }

  const page = (name) => pages[name];

  // show: the page's section, its menu entry lit, the window's title. It
  // returns the section shown.
  function show(name, arg) {
    const p = pages[name];
    const nav = typeof p.nav === 'function' ? p.nav(arg) : p.nav;
    frame.update({ section: p.section });
    sidebar.update({ current: nav });
    document.title = `agents deck · ${nav}`;
    return p.section;
  }

  return {
    add, page, show, parse: parseHash,
    needs: (name) => pages[name]?.needs || [],
    extras: (name) => pages[name]?.extras || [],
  };
}

// Navigator: opening a page, drawing it, and reading its data again.
//
// Navigator(ctx):
//   store      the page's state (S in pages/app.js): the open page and its
//              argument, what was read and its errors
//   router     the pages (Router above); frame the page frame
//   hash()     the address (location.hash, from main.js)
//   load(what), loadAll(...names), showSystem(system), drawTop()  pages/shell.js
//   job(id)    reads a job (data/queries.js), for a flash opened by its address
//   render(id, build, force)  swaps a body that has no page component
//   errorBox(message, retry)  a page that couldn't load
//   views      { home, map, agent, agents, network, start, machines, agentBar }: the
//              pages and the agent sidebar, for what opening a page changes
//   updateDeck(), syncBar()   the deck and the agent sidebar follow the state
// It returns { draw(force), route(initial), refresh(force), firstError(page) }.
export function Navigator(ctx) {
  const { store: S, router, frame, views } = ctx;
  const { home, map: mapPage, agent: agentPage, agents: agentsPage, network: networkPage, start: startPage, machines: machinesPage, agentBar } = views;

  function firstError(page) {
    for (const n of router.needs(page)) if (S.errors[n]) return S.errors[n];
    return null;
  }

  // draw redraws the open page. The timer's redraw (force false) leaves a page
  // alone while you type in it; a redraw after your own action doesn't.
  function draw(force = true) {
    const page = S.page;
    // Panel view has no menu on the left: the pet's view takes the full width
    document.documentElement.classList.toggle('panelmode', !!S.panel && page === 'home');
    const { body: id, draw: fn, view, props } = router.page(page);
    const err = firstError(page);
    if (err) {
      if (err.status === 401) return;
      ctx.render(id, () => ctx.errorBox(err.status === 0 ? "The service isn't answering. It may be restarting: this page tries again by itself." : err.message, () => refresh(true)));
      return;
    }
    if (router.needs(page).some((n) => !S[n])) return;
    // The map is one live element: the page's timer must not take it out and put it back (that
    // drops its focus and a drag in progress). Its own events keep it current.
    if (page === 'map' && mapPage.live()) {
      if (force) mapPage.load(); // opened again, or after your own action
      mapPage.render();
      return;
    }
    if (view) view.update({ ...props(), force });
    else ctx.render(id, fn, force);
  }

  // route opens the page the address names: the page's own state first, then
  // the frame (router.show), then its data, then it draws.
  async function route(initial) {
    const [page, arg] = parseHash(ctx.hash());
    // On Home, a tile only opens or swaps the sidebar: the deck stays as it is.
    if (!initial && page === 'home' && S.page === 'home' && arg !== S.arg && home.shown()) {
      const opening = !S.arg && arg;
      S.arg = arg;
      if (S.panel) home.updatePanel(); else ctx.updateDeck();
      if (opening) agentBar.details()?.focus();
      else if (!arg) document.querySelector(`.tile[data-id="${CSS.escape(agentBar.id())}"]`)?.focus({ preventScroll: true });
      return;
    }
    // On the map the same: the sidebar opens, swaps or closes over it, and the map keeps its place.
    if (!initial && page === 'map' && S.page === 'map' && arg !== S.arg && mapPage.live()) {
      S.arg = arg;
      mapPage.follow(arg);
      ctx.syncBar();
      if (!arg) mapPage.focus();
      return;
    }
    const changed = page !== S.page || arg !== S.arg;
    S.page = page; S.arg = arg;
    if (page === 'newboard' && (!S.nb || S.nb.port !== arg)) S.nb = { port: arg, step: 1, choice: '' };
    if (changed) { S.open = { wifi: '', rename: '' }; agentsPage.leave(); networkPage.leave(); S.confirmLoginOff = false; agentPage.leave(); Object.assign(S.tg, { menu: '', confirm: null, here: null }); if (page !== 'telegram') S.tg.relink = ''; }
    if (page !== 'start') startPage.leave();
    if (page !== 'machines') machinesPage.leave();
    if (page !== 'home') S.panel = false; // Panel view is a way to see Home
    const section = router.show(page, arg);
    ctx.drawTop();
    if (changed) frame.toTop();
    if (page === 'flash' && arg && !S.jobs[arg]) {
      try { S.jobs[arg] = await ctx.job(arg); } catch (e) { S.errors.job = e; }
    }
    await ctx.loadAll(...router.needs(page), ...router.extras(page));
    if (page === 'agents') await agentsPage.loadToday();
    draw();
    ctx.syncBar();
    if (page === 'agents' && ['projects', 'cpu', 'cpu-top'].includes(arg)) document.getElementById(arg)?.scrollIntoView({ block: 'start' });
    if (changed && !initial) frame.focusHeading(section);
  }

  // refresh reloads the open page's data now and then (boards come and go,
  // agents start waiting).
  async function refresh(force) {
    if (document.hidden && !force) return;
    const page = S.page;
    if (!page) return;
    const [sys] = await Promise.all([ctx.load('system'), ctx.load('state')]);
    if (S.errors.system?.status === 404) {
      frame.update({ notice: 'This service is too old for Settings: update agents deck.' });
      return;
    }
    ctx.showSystem(sys);
    const busyUI = (page === 'telegram' && (S.tg.menu || S.tg.checking)) || S.open.wifi || S.open.rename || agentsPage.editing() || networkPage.editing() || machinesPage.editing() || S.confirmLoginOff;
    if (!force && (busyUI || router.page(page)?.still)) return;
    await ctx.loadAll(...router.needs(page), ...router.extras(page));
    if (page === 'agents') await agentsPage.loadToday();
    if (page !== S.page) return;
    if ((page === 'home' && home.deckShown()) || (page === 'agent' && agentPage.shown())) ctx.updateDeck();
    else draw(false);
  }

  return { draw, route, refresh, firstError };
}
