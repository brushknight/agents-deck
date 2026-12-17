// FileButton: Choose file…, for a firmware file of your own: the hidden file
// input and the button that opens it. why says why it can't be used now
// (its tooltip, and the line it points to); kind is the button's class (p
// when it is the main action).
//
// props: target (rules/firmware.js: key), canFile, why, kind, busy (a file
// for this target is on its way), onFile(file). nodes are the input and the
// button, in that order. update(props) is not needed: the page redraws it.

import { h } from '../atoms/dom.js';
import { Button } from '../atoms/Button.js';

export function FileButton({ target: t, canFile, why, kind = '', busy, onFile }) {
  const input = h('input', {
    type: 'file', accept: '.bin,application/octet-stream', class: 'sr', id: `file-${t.key}`, tabindex: '-1', 'aria-hidden': 'true',
    onchange: (e) => { const f = e.currentTarget.files[0]; if (f) onFile(f); },
  });
  const el = Button({ text: 'Choose file…', onClick: () => input.click(), cls: kind, attrs: {
    disabled: !canFile || !!busy, 'data-k': `pick-${t.key}`, title: canFile ? 'Install a .bin you built or downloaded' : why,
    'aria-label': 'Install a firmware file', 'aria-describedby': canFile ? null : `fwn-${t.key}`,
  } }).el;
  return { el, input, nodes: [input, el], update: () => {} };
}
