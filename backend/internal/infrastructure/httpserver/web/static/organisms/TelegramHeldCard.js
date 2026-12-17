// TelegramHeldCard: Home's Ready for you: a bot holding messages, since the
// agent it was linked to ended or it was unlinked. Home only offers to
// link it to an agent; dropping them is on the Telegram page.
//
// props:
//   bridge     the bridge holding them (GET /admin/v1/telegram)
//   agent      the agent it was linked to, if it is still on the deck
//   ended      that agent ended (rather than the bot being unlinked)
//   name       that agent's name at the start of a sentence
//   onLink()   opens the Telegram page to link the bot
// update(props) is the card's (molecules/Card.js).

import { icon } from '../atoms/icon.js';
import { Button } from '../atoms/Button.js';
import { Card } from '../molecules/Card.js';
import { plural } from '../rules/words.js';
import { hhmm } from '../rules/time.js';
import { tgBot } from '../rules/telegram.js';

export function TelegramHeldCard({ bridge: b, agent: a, ended, name, onLink }) {
  const n = b.heldMessages || b.held;
  const at = hhmm(new Date(a?.status === 'exited' && a.statusSince ? a.statusSince : b.heldSince || Date.now()));
  const why = ended ? `${name} ended at ${at}.` : `${tgBot(b)} was unlinked at ${at}.`;
  return Card({
    vis: icon('send', 16, 1.8), eyebrow: 'Held', title: `${tgBot(b)} holds ${plural(n, 'message')}`,
    meta: `${why} Link the bot to an agent to deliver ${n === 1 ? 'it' : 'them'}.`,
    actions: [Button({ text: 'Link to an agent', onClick: () => onLink(), cls: 'p', attrs: { 'data-k': `tg-held:${b.id}` } }).el],
    cls: 'held',
  });
}
