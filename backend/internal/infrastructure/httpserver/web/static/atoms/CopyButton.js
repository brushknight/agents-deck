// CopyButton: Copy, with the copy icon: it hands what to copy to onCopy
// (the page has the clipboard).
//
// It is sized like every other button, by the same classes, so it matches
// the buttons beside it: size 'xs' (the default: inside a terminal line),
// 'sm' (beside a Button, which is always btn sm) or 'md' (beside a plain
// btn, 44 px). The icon never adds height or padding: the size class sets
// both, and the icon only takes its own width and the gap.
//
// props: onCopy, label (aria-label, when the text alone doesn't say what
// it copies), text ('Copy'), size ('xs', 'sm', 'md'), cls (more classes:
// p for the main action; never a size), attrs (data-k...).
// update(props) changes the text.

import { h } from './dom.js';
import { icon } from './icon.js';

export const COPY_SIZES = ['xs', 'sm', 'md'];

// copyClass: the classes a CopyButton of this size carries; md is .btn alone.
export function copyClass(size = 'xs', cls = '') {
  if (!COPY_SIZES.includes(size)) throw new Error(`CopyButton size ${size}: one of ${COPY_SIZES.join(', ')}`);
  return ['btn', size === 'md' ? '' : size, cls].filter(Boolean).join(' ');
}

export function CopyButton(props) {
  const { onCopy, label, text = 'Copy', size = 'xs', cls = '', attrs = {} } = props;
  const el = h('button', { type: 'button', class: copyClass(size, cls), 'aria-label': label, ...attrs, onclick: () => onCopy() },
    size === 'md' ? icon('copy', 14, 1.8) : icon('copy', 13), text);
  function update(next) {
    if ('text' in next) el.lastChild.textContent = next.text;
  }
  return { el, update };
}
