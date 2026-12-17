// Telegram: a bridge is one bot, paired with one Telegram account; each of
// its chats goes to one agent (GET /admin/v1/telegram, docs/protocol.md).
// How the page names them and their states. Pure, no DOM.
//
// agents: the deck's agents; telegram: what GET /admin/v1/telegram says.

import { agentName } from './agent.js';
import { plural } from './words.js';
import { hhmm } from './time.js';

export const TG_PAIR_MIN = 10; // the pairing code's life (telegram.PairTTL)
export const tgBridgesOf = (telegram) => (telegram?.bridges || []).filter((b) => b.on || b.held);
export const tgAgentIn = (agents, id) => agents.find((a) => a.id === id);
// tgNameIn: an agent by its title on the deck; once it has ended or gone,
// by the title its bridge last knew; "the linked agent" if none was known.
export const tgNameIn = (agents, telegram, id) => {
  const a = tgAgentIn(agents, id);
  if (a) return agentName(a);
  return (telegram?.bridges || []).find((b) => b.agent === id && b.agentTitle)?.agentTitle || 'the linked agent';
};
// tgNameCapIn: the same at the start of a sentence (an agent's own title is kept as it is).
export const tgNameCapIn = (agents, telegram, id) => { const n = tgNameIn(agents, telegram, id); return n === 'the linked agent' ? 'The linked agent' : n; };
export const tgEndedIn = (agents, b) => !!b.agent && (!tgAgentIn(agents, b.agent) || tgAgentIn(agents, b.agent).status === 'exited');
// tgShowCode: the pairing code in two halves ("8DHV-9PBT"); /start takes it either way.
export const tgShowCode = (c) => (c && c.length === 8 ? `${c.slice(0, 4)}-${c.slice(4)}` : c);
// tgUser: who the bot is paired with, by name; never a number.
// tgBot: the bridge's bot by its @name, or by the bridge's name when the deck
// doesn't know the bot (its token was removed: the held messages stay).
export const tgBot = (b) => b.bot || b.id;
export const tgUser = (b) => (b.userName && b.userName !== 'someone' && !/^\d+$/.test(b.userName) ? b.userName : 'your Telegram account');
export const tgOpenIn = (agents, b) => !!b.agent && !!tgAgentIn(agents, b.agent) && tgAgentIn(agents, b.agent).status !== 'exited';

// ---- the bot and its chats
// One BOT block, then one row per chat: the direct chat with the paired
// account, and each group linked with /link. Each chat goes to its own agent.

export const tgChatName = (c) => c.title || (c.kind === 'dm' ? 'Direct chat' : String(c.chatId));
export const tgKind = (c) => (c.kind === 'dm' ? 'direct' : 'group');
export const tgCantSee = (c) => c.kind !== 'dm' && c.readState !== 'all';
export const tgChatEndedIn = (agents, c) => !!c.agent && (c.agentEnded || !tgAgentIn(agents, c.agent) || tgAgentIn(agents, c.agent).status === 'exited');
export const tgChatHeld = (c) => c.heldMessages || c.held || 0;
export const tgBotName = (b) => b.botName || 'The bot';
export const tgChatKey = (b, c) => `${b.id}:${c.chatId}`;
// tgChatAgentIn: a chat's agent by its title on the deck, else the title the chat last knew.
export const tgChatAgentIn = (agents, c) => { const a = tgAgentIn(agents, c.agent); return a ? agentName(a) : c.agentTitle || 'the linked agent'; };

// When the alert says until when a sender is ignored: "03:19 tomorrow".
export function tgUntil(iso) {
  const d = new Date(iso), now = new Date();
  const days = Math.round((new Date(d.toDateString()) - new Date(now.toDateString())) / 86400000);
  return `${hhmm(d)}${days === 0 ? '' : days === 1 ? ' tomorrow' : ` ${d.toLocaleDateString([], { day: 'numeric', month: 'short' })}`}`;
}
export const tgTries = (n) => (n >= 500 ? '500+ tries' : plural(n, 'try', 'tries'));
export const tgWho = (x) => { const [kind, id] = x.key.split(':'); return { kind: kind === 'chat' ? 'group' : 'user', id, name: x.name || '' }; };

// tgChats: the bot's chats; a direct chat from an earlier pairing (a new
// code unpaired it) no longer gets anything, so it isn't shown.
// Chats waiting for approval come first.
export const tgChats = (b) => (b.chats || []).filter((c) => c.kind !== 'dm' || c.approval !== 'approved' || c.chatId === b.userId)
  .sort((x, y) => (x.approval === 'approved') - (y.approval === 'approved'));

// tgOffline: since when Telegram can't be reached, and when the next try is.
export function tgOffline(b) {
  const since = Date.parse(b.errorSince || '');
  const at = Date.parse(b.retryAt || '');
  const mins = Math.round((at - Date.now()) / 60000);
  const next = !at ? '' : mins < 1 ? ' Trying again in under a minute.' : ` Trying again in ${mins} min.`;
  return `No connection to Telegram${since ? ` since ${hhmm(new Date(since))}` : ''}.${next} Telegram keeps what you send for a day.`;
}

// tgNeedsOf: what needs you in Telegram, for Home's Needs you: each chat
// waiting for approval ({b, c, at}) and each open alert ({b, x, at}), oldest
// first, with names (this computer only).
export function tgNeedsOf(telegram) {
  const out = [];
  for (const b of telegram?.bridges || []) {
    for (const c of b.chats || []) if (c.approval !== 'approved') out.push({ b, c, at: c.requestedAt });
    for (const x of b.alerts || []) out.push({ b, x, at: x.alertAt });
  }
  return out.sort((p, q) => Date.parse(p.at || 0) - Date.parse(q.at || 0));
}
// tgNeedCountOf: the same as a count, from the deck's state (its notices),
// which every page has.
export const tgNeedCountOf = (state) => (state?.notices || []).reduce((n, x) => n + (x.count || 0), 0);
