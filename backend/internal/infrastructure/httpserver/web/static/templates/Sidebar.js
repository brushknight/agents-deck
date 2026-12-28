// Sidebar: the menu on the left. The logo, the button that folds the menu
// to an icon rail, the pages with their counts (who needs you, boards
// waiting, updates), and the service's line at its foot.
//
// Its markup is in settings.html, so the menu shows before the scripts run:
// Sidebar takes that element as `el` and keeps it current. `logo` goes in
// the brand's slot (the critter in its propeller hat); `onFold` runs when
// the fold button is pressed.
//
// update(props) changes only what it is given:
//   current  the page lit in the menu (a link's data-page)
//   counts   { home, boards, updates }, each { n, label }; 0 hides the count
//   foot     { text, bad }: the service's line
//   folded   true when the menu is an icon rail (the fold button's words)
//   switcher the "Viewing" switcher (organisms/ViewSwitcher.js) in its
//            slot under the logo, or null: a deck of one machine has none
//   shown    { page: true or false }: a page in the menu only some decks
//            have (Machines: only where this machine can be in a workspace)

export function Sidebar({ el, logo, onFold }) {
  const $ = (sel) => el.querySelector(sel);
  const fold = $('#fold');
  if (logo) $('#logo').replaceWith(Object.assign(logo, { id: 'logo' }));
  if (onFold) fold.addEventListener('click', () => onFold());

  function badge(id, { n, label }) {
    const b = $(id);
    b.hidden = !n;
    b.textContent = String(n);
    b.setAttribute('aria-label', label);
  }

  function update(props = {}) {
    if ('switcher' in props) {
      const slot = $('#vsw');
      slot.hidden = !props.switcher;
      slot.replaceChildren(...(props.switcher ? [props.switcher] : []));
    }
    if ('folded' in props) {
      fold.setAttribute('aria-expanded', props.folded ? 'false' : 'true');
      fold.setAttribute('aria-label', props.folded ? 'Expand the sidebar' : 'Collapse the sidebar');
    }
    if (props.shown) for (const [page, on] of Object.entries(props.shown)) { const a = el.querySelector(`.nav a[data-page="${page}"]`); if (a) a.hidden = !on; }
    if (props.counts) for (const [page, c] of Object.entries(props.counts)) badge(`#n-${page}`, c);
    if (props.foot) {
      const f = $('#foot');
      f.textContent = props.foot.text;
      f.classList.toggle('bad', !!props.foot.bad);
    }
    if ('current' in props) {
      el.querySelectorAll('.nav a').forEach((a) => {
        if (a.dataset.page === props.current) a.setAttribute('aria-current', 'page'); else a.removeAttribute('aria-current');
      });
    }
  }

  return { el, update };
}
