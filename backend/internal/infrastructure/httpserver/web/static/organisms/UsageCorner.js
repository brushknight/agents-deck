// UsageCorner: every account's usage, in Home's side column: how much of
// each window is gone, as Claude Code and Codex report it themselves (the
// week, a model's week once it is hit, Codex's buckets). Direct use only,
// and only as fresh as the last agent that ran in that account.
//
// props: limits (the accounts with a window to show: rules/limits.js
// visibleLimits), accounts (the Claude accounts, for their colours), agents
// (theirs, for an account the list doesn't have yet).
// update(props) draws it again. The page shows it only when there are limits.

import { h, put } from '../atoms/dom.js';
import { acctColor } from '../atoms/swatch.js';
import { LimitRow } from '../molecules/LimitRow.js';
import { say } from '../rules/formats.js';
import { ago } from '../rules/time.js';
import { staleLimits } from '../rules/limits.js';
import { TOOL_COLORS, INK } from '../art/colors.js';

function limitColor(l, accounts, agents) {
  if (l.tool !== 'claude' || !l.account) return TOOL_COLORS[l.tool] || INK;
  const acc = (accounts || []).find((x) => x.name === l.account) || agents.find((a) => a.account?.name === l.account)?.account;
  return acc ? acctColor(acc) : TOOL_COLORS.claude;
}

function limitHead(l, accounts, agents) {
  const sq = h('span', { class: 'sq', 'aria-hidden': 'true' });
  sq.style.background = limitColor(l, accounts, agents);
  const name = l.tool === 'codex' ? 'Codex' : `${l.account ? `${l.account} · ` : ''}Claude`;
  return h('div', { class: 'uh' }, sq, h('span', { class: 'nm' }, name), h('span', { class: 'm' }, staleLimits(l) ? `as of ${ago(l.asOf)}` : (l.plan || '')));
}

export function UsageCorner(props) {
  const el = h('section', { class: 'sec usage', id: 'usage' });
  function update({ limits: ls, accounts, agents }) {
    const hot = ls.filter((l) => l.level !== 'ok').length;
    put(el,
      h('div', { class: 'rule' }, h('h2', {}, 'Usage'), h('span', { class: `m${hot ? ' hot' : ''}` }, hot ? `${say(hot).toLowerCase()} running low` : 'plenty left')),
      ls.map((l) => h('div', { class: `uacct ${l.level}` }, limitHead(l, accounts, agents), (l.windows || []).filter((w) => !w.hidden).map((w) => LimitRow({ limits: l, window: w }).el))),
      h('p', { class: 'unote' }, 'As Claude Code and Codex report it, for direct use only. It moves while an agent in that account works.'));
  }
  update(props);
  return { el, update };
}
