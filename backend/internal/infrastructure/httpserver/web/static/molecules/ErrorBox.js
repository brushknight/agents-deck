// ErrorBox: a page that couldn't load: what went wrong, and Try again.
//
// props: message, onRetry (no button without it). update(props) redraws it.

import { h, put } from '../atoms/dom.js';
import { Button } from '../atoms/Button.js';

export function ErrorBox(props) {
  const el = h('div', { class: 'blk pad err', role: 'alert' });
  function update({ message, onRetry }) {
    put(el, h('p', { class: 'txt' }, message),
      onRetry ? h('div', { class: 'actions' }, Button({ text: 'Try again', onClick: onRetry }).el) : null);
  }
  update(props);
  return { el, update };
}
