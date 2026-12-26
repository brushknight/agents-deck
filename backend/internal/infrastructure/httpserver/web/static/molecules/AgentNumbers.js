// AgentNumbers: an agent's numbers. Its account's usage first (the week,
// and a model's week once hit), then its context in 28 ticks. Narrow: the
// tokens in and out, cache read and write, cost and turns, small. Wide: the
// four big numbers (context, tokens, cost, turns) over the ticks.
//
// props: wide. update({ agent, limits, outUntil, canMove }): limits is its
// account's, outUntil when it can run again, canMove whether another
// account could take it.

import { h, put } from '../atoms/dom.js';
import { LimitRow } from './LimitRow.js';
import { ago, whenText } from '../rules/time.js';
import { fmtN, fmtCost } from '../rules/formats.js';
import { ctxPct } from '../rules/words.js';
import { codexThread } from '../rules/agent.js';

const TICKS = 28;

export function AgentNumbers({ wide = false }) {
  const ticks = h('div', { class: 'abticks', 'aria-hidden': 'true' });
  for (let i = 0; i < TICKS; i++) ticks.append(h('i', {}));
  const usage = h('div', { class: 'abusage', hidden: true });
  const cell = (k) => { const v = h('dd', {}); return [h('div', {}, h('dt', {}, k), v), v]; };
  const big = (k) => { const v = h('dd', {}); const s = h('small', {}); return [h('div', {}, h('dt', {}, k), v, s), v, s]; };
  let el, fill;
  if (wide) {
    const [cCtx, vCtx, sCtx] = big('Context'), [cTok, vTok, sTok] = big('Tokens'), [cCost, vCost, sCost] = big('Cost'), [cTurns, vTurns, sTurns] = big('Turns');
    sTurns.textContent = ' ';
    el = h('section', { class: 'abnums wide', 'aria-label': 'Numbers' }, usage, h('dl', { class: 'big4' }, cCtx, cTok, cCost, cTurns), ticks);
    fill = (x) => {
      const c = x.context || {};
      const t = x.tokens || {};
      vCtx.textContent = c.window ? `${ctxPct(x)}%` : '–';
      sCtx.textContent = c.window ? `${fmtN(c.used)} / ${fmtN(c.window)}` : ' ';
      vTok.textContent = fmtN((t.input || 0) + (t.output || 0) + (t.cacheRead || 0) + (t.cacheWrite || 0));
      vTok.title = `in ${fmtN(t.input)} · out ${fmtN(t.output)} · cache read ${fmtN(t.cacheRead)} · cache write ${fmtN(t.cacheWrite)}`;
      sTok.textContent = `in ${fmtN(t.input)} · out ${fmtN(t.output)}`;
      vCost.textContent = codexThread(x) ? '–' : fmtCost(x.costUsd);
      sCost.textContent = codexThread(x) ? ' ' : `est · cache ${fmtN(t.cacheRead)} / ${fmtN(t.cacheWrite)}`;
      vTurns.textContent = String(x.turns ?? 0);
    };
  } else {
    const used = h('small', {});
    const pctEl = h('b', {});
    const [cIn, vIn] = cell('Tokens in'), [cOut, vOut] = cell('Tokens out'), [cRd, vRd] = cell('Cache read'),
      [cWr, vWr] = cell('Cache write'), [cCost, vCost] = cell('Cost'), [cTurns, vTurns] = cell('Turns');
    el = h('section', { class: 'abnums', 'aria-label': 'Numbers' }, usage,
      h('div', { class: 'abctxh' }, h('span', {}, h('b', {}, 'Context'), used), pctEl), ticks,
      h('dl', {}, cIn, cOut, cRd, cWr, cCost, cTurns));
    fill = (x) => {
      const c = x.context || {};
      used.textContent = c.window ? `${fmtN(c.used)} / ${fmtN(c.window)}` : '';
      pctEl.textContent = c.window ? `${ctxPct(x)}%` : '–';
      const t = x.tokens || {};
      vIn.textContent = fmtN(t.input); vOut.textContent = fmtN(t.output);
      vRd.textContent = fmtN(t.cacheRead); vWr.textContent = fmtN(t.cacheWrite);
      if (codexThread(x)) vCost.textContent = '–';
      else put(vCost, fmtCost(x.costUsd), h('small', {}, ' est'));
      vTurns.textContent = String(x.turns ?? 0);
    };
  }
  const update = ({ agent: x, limits: l, outUntil: out, canMove }) => {
    usage.hidden = !l;
    if (l) {
      put(usage, h('div', { class: 'abctxh' }, h('span', {}, h('b', {}, 'Usage'), h('small', {}, l.tool === 'codex' ? 'codex' : (l.account || 'claude'))), h('small', {}, ago(l.asOf))),
        (l.windows || []).filter((w) => !w.hidden).map((w) => LimitRow({ limits: l, window: w, ticks: 16 }).el),
        out ? h('p', { class: 'uhint' }, `Out of usage until ${whenText(out)}. ${canMove ? 'Continue on another account, or let it wait.' : 'It waits until then.'}`) : null);
    }
    const lit = Math.round((ctxPct(x) / 100) * TICKS);
    [...ticks.children].forEach((t, i) => t.classList.toggle('on', i < lit));
    fill(x);
  };
  return { el, update };
}
