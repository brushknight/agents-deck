// CopyButton: Copy, with the copy icon: it hands what to copy to onCopy
// (the page has the clipboard). Small (btn xs) unless cls says otherwise.
//
// props: onCopy, label (aria-label, when the text alone doesn't say what
// it copies), text ('Copy'), cls ('xs'; '' for a normal button, 'xs p' for
// the main one), attrs (data-k...), size and stroke of the icon (13, 2).
// update(props) changes the text.

import { h } from './dom.js';
import { icon } from './icon.js';

export function CopyButton(props) {
  const { onCopy, label, text = 'Copy', cls = 'xs', attrs = {}, size = 13, stroke } = props;
  const el = h('button', { type: 'button', class: `btn ${cls}`.trim(), 'aria-label': label, ...attrs, onclick: () => onCopy() },
    stroke ? icon('copy', size, stroke) : icon('copy', size), text);
  function update(next) {
    if ('text' in next) el.lastChild.textContent = next.text;
  }
  return { el, update };
}
