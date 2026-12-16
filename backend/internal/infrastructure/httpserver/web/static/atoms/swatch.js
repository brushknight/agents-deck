import { h } from './dom.js';
import { acctColor } from '../rules/agent.js';

// acctSwatch: a small square in an account's colour. The colour goes through
// element.style, which the dashboard's CSP allows; a style attribute would be dropped.
export function acctSwatch(acc) {
  const sw = h('i', { class: 'sw' });
  sw.style.setProperty('background', acctColor(acc));
  return sw;
}
