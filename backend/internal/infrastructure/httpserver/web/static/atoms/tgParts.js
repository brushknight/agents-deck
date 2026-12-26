// Telegram's small pieces, on its page, an agent's page and Home.

import { h } from './dom.js';

// Names from Telegram are anyone's text: shown in a box, so they can't pass
// for the page's own words.
export const tgDat = (text) => h('span', { class: 'dat' }, text);
// tgActs: the buttons under a Telegram card or flow.
export const tgActs = (...b) => h('div', { class: 'actions tgacts' }, ...b);
