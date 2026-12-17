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
// The router never reads the address itself: the page (settings.js) hands
// it location.hash, since only the page talks to the browser.

// The menu's pages, and what a bare #name opens.
export const PAGES = ['home', 'agents', 'map', 'telegram', 'boards', 'network', 'general', 'updates', 'troubleshoot', 'about'];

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
