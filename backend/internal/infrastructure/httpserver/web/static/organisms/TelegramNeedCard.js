// TelegramNeedCard: one thing Telegram needs you for, as a card in Home's
// Needs you: a chat waiting for approval, or someone trying to get into
// your bot. Review opens its row on the Telegram page.
//
// props:
//   need       {b, c, at} (a chat c of bridge b) or {b, x, at} (an alert x),
//              from rules/telegram.js tgNeedsOf
//   onReview() opens it on the Telegram page
// update(props) is not needed: Home draws it again.

import { h } from '../atoms/dom.js';
import { icon } from '../atoms/icon.js';
import { tgDat } from '../atoms/tgParts.js';
import { tgChatName, tgKind, tgChatKey, tgTries, tgWho } from '../rules/telegram.js';

export function TelegramNeedCard({ need: n, onReview }) {
  const title = n.c ? 'A new chat wants in' : n.x.key === 'bot' ? 'Many senders are trying to get into your bot' : 'Someone is trying to get into your bot';
  const sub = n.c ? [tgDat(tgChatName(n.c)), ` · ${tgKind(n.c)}`] : n.x.key === 'bot' ? [tgTries(n.x.fails), ' in the last hour'] : [tgDat(n.x.name || tgWho(n.x).id), ` · ${tgTries(n.x.fails)}`];
  const el = h('div', { class: 'ask tgneed' }, h('span', { class: 'af' }, icon(n.c ? 'send' : 'shield', 30, 1.8), h('i', { 'aria-hidden': 'true' })),
    h('div', { class: 'tgneed-t' }, h('b', { class: n.c ? 'one' : null }, title), h('span', {}, ...sub)),
    h('button', { type: 'button', class: 'btn sm tgreview', 'data-k': `tg-review:${n.c ? tgChatKey(n.b, n.c) : n.x.key}`, onclick: () => onReview() }, 'Review'));
  return { el };
}
