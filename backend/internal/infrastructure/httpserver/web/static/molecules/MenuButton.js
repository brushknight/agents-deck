// MenuButton: the Linked button (the linked green, an outline) and its
// menu. An item is {text, run | href, bad}, {head} (a label over options)
// or {opt, on, text, sub} (one of a few choices, numbered; the picked one
// filled). One menu is open at a time on the page: which one is the page's
// to keep (getOpen, setOpen), since a click elsewhere or Esc closes it.
//
// props: key (data-k, and the open menu's name), label, items, getOpen(),
// setOpen(key or ''). update(props) is not needed: the page redraws it.

import { h } from '../atoms/dom.js';
import { icon } from '../atoms/icon.js';

export function MenuButton({ key, label, items, getOpen, setOpen }) {
  const open = getOpen() === key;
  let n = 0;
  const menu = h('div', { class: 'tgmenu-list', role: 'menu', hidden: !open },
    items.map((it) => {
      if (it.head) return h('div', { class: 'tgmenu-h', role: 'presentation' }, it.head);
      const run = () => { setOpen(''); it.run?.(); };
      if (it.opt) {
        n += 1;
        return h('div', { class: 'tgmenu-o', role: 'presentation' }, h('button', {
          type: 'button', role: 'menuitemradio', 'aria-checked': it.on ? 'true' : 'false', class: `opt${it.on ? ' p' : ''}`, 'data-k': `${key}:${it.text}`, onclick: run,
        }, h('span', { class: 'k' }, String(n)), h('span', { class: 'tgopt' }, h('span', {}, it.text), h('span', { class: 'sub' }, it.sub))));
      }
      return h(it.href ? 'a' : 'button', {
        role: 'menuitem', class: `nm${it.bad ? ' bad' : ''}`, href: it.href, type: it.href ? null : 'button', 'data-k': `${key}:${it.text}`, onclick: run,
      }, it.text);
    }));
  const b = h('button', {
    type: 'button', class: 'btn sm linked', 'aria-haspopup': 'menu', 'aria-expanded': open ? 'true' : 'false', 'data-k': key,
    onclick: (e) => {
      e.stopPropagation();
      const now = getOpen() !== key;
      document.querySelectorAll('.tgmenu .tgmenu-list').forEach((m) => { m.hidden = true; });
      document.querySelectorAll('.tgmenu > .linked').forEach((x) => x.setAttribute('aria-expanded', 'false'));
      setOpen(now ? key : '');
      menu.hidden = !now;
      b.setAttribute('aria-expanded', now ? 'true' : 'false');
      if (now) menu.querySelector('[role^="menuitem"]')?.focus();
    },
  }, label, icon('down', 12, 2));
  const el = h('span', { class: 'tgmenu' }, b, menu);
  return { el, update: () => {} };
}
