// PetView: an agent's pet across the widened sidebar: the pet big on a
// square stage, beside it its name, what it is and its level bar with the
// numbers; then its numbers in a row, the stages it grows through and what
// comes next.
//
// props: onBack() back to the chat; onClose() closes the sidebar.
// update({ agent, hatching, born, panel }) draws it for the agent (panel:
// Panel view is open, so a square Back comes first); it draws again only
// when something it shows changed. reset() makes the next update draw;
// focus() moves the focus to Back to the chat.

import { h, put } from '../atoms/dom.js';
import { icon } from '../atoms/icon.js';
import { petNode, setPet } from '../atoms/sprite.js';
import { Hearts } from '../atoms/Hearts.js';
import { agentName } from '../rules/agent.js';
import { poseOf } from '../rules/look.js';
import { petKind, levelAt, STAGES, STAGE_NAMES, STAGE_LEVEL, MOOD_NAMES, MAX_HEARTS } from '../rules/levels.js';

const barFill = (pct) => { const i = h('i', {}); i.style.width = `${pct}%`; return i; };

export function PetView({ onBack, onClose }) {
  const el = h('section', { class: 'abpane', 'aria-label': 'Its pet' });
  let sig = '';

  function update({ agent: a, hatching: hatch, born, panel }) {
    const p = a.pet;
    const now = JSON.stringify([p, a.hat, poseOf(a), a.id, hatch, born, !!panel]);
    if (sig === now) return;
    sig = now;
    const mystery = !p.hat && (p.level || 0) < 5;
    const big = h('span', { class: 'spr pet' });
    setPet(big, a, { hatching: hatch, born, mystery });
    const lv = p.level || 0;
    const egg = p.stage === 'egg';
    const from = egg ? 0 : (p.levelFrom ?? levelAt(lv, p)), to = p.nextAt || levelAt(lv + 1, p);
    const pct = Math.max(0, Math.min(100, Math.round(((p.ate - from) / Math.max(1, to - from)) * 100)));
    const left = Math.max(0, to - p.ate);
    const N = (n) => Math.round(n).toLocaleString();
    const hatched = p.hatchedAt ? new Date(p.hatchedAt).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' }) : '';
    const stat = (name, cls, value, sub, extra) => h('div', { class: `pvstat ${cls}` }, h('span', { class: 'pvk' }, name), h('b', { class: 'pvv' }, value), extra || null, h('span', { class: 'pvs' }, sub));
    const hearts = Hearts({ cls: 'pvhearts', hearts: p.hearts || 0 }).el;
    // The level bar: where this level started, the tokens now, the next level.
    const level = h('div', { class: 'pvlevel' },
      h('div', { class: 'pvlh' },
        h('span', { class: 'pvk' }, egg ? (p.ready ? 'Ready to hatch' : 'Until it hatches') : `Level ${lv} → ${lv + 1}`),
        h('b', { class: 'pvpct' }, `${pct}%`)),
      h('span', { class: 'petbar', role: 'progressbar', 'aria-valuemin': '0', 'aria-valuemax': '100', 'aria-valuenow': String(pct),
        'aria-label': egg ? 'Food until it hatches' : `Food to level ${lv + 1}` }, barFill(pct)),
      h('div', { class: 'pvnums' },
        h('span', {}, h('b', {}, N(p.ate)), ' tokens now'),
        h('span', { class: 'r' }, h('b', {}, N(to)), egg ? ' to hatch' : ` for level ${lv + 1}`)),
      h('span', { class: 'pvleft' }, egg && p.ready ? (hatch ? 'Hatching…' : 'It hatches now that you are here.') : `${N(left)} tokens to go${egg ? '' : `, from ${N(from)} where level ${lv} began`}`));
    const at = STAGES.indexOf(p.stage);
    // Each stage as this pet looks there: its own hat from a kid on, its aura
    // from strong on; the "?" of a hat not found yet only on the stage it is
    // at. Stages not reached are dark shapes.
    const small = (stage, sil, here) => {
      const s2 = h('span', { class: 'spr pet' });
      s2.append(petNode({ stage, mood: 'fed', ate: stage === 'egg' ? p.ate : 0, ready: stage === 'egg' && p.ready, hat: sil ? null : p.hat },
        { hat: a.hat, still: true, glow: !sil, sil, mystery: here && !p.hat && lv < 5 }).node);
      return s2;
    };
    const growth = h('ol', { class: 'pvgrow' }, STAGES.map((st, i) =>
      h('li', { class: i === at ? 'on' : i > at ? 'off' : '', 'aria-current': i === at ? 'step' : null },
        h('span', { class: 'pvst' }, small(st, i > at ? '#3B3A36' : '', i === at)),
        h('span', { class: 'pvsn' }, STAGE_NAMES[st]), h('span', { class: 'pvsl' }, i > at ? `level ${STAGE_LEVEL[st]}` : i === at ? 'now' : 'done'))));
    const next = STAGES[at + 1];
    const nextAt = next ? levelAt(STAGE_LEVEL[next], p) : 0;
    const nextEl = next
      ? h('div', { class: 'pvnext' }, h('span', { class: 'pvst' }, small(next, '#55524B')), h('div', {},
        h('span', { class: 'pvk' }, `Next · level ${STAGE_LEVEL[next]}`), h('b', {}, next === 'baby' ? 'It hatches' : `${STAGE_NAMES[next]}${next === 'kid' ? ': its hat shows' : STAGE_LEVEL[next] >= 20 ? ': a new glow' : ''}`),
        h('span', { class: 'pvs' }, `at ${N(nextAt)} tokens eaten, ${N(Math.max(0, nextAt - p.ate))} to go`)))
      : h('div', { class: 'pvnext' }, h('div', {}, h('span', { class: 'pvk' }, 'Next'), h('b', {}, 'Every stage reached'), h('span', { class: 'pvs' }, 'Levels go on: there is no top.')));
    const hatName = p.hat ? `${p.hat.color} ${p.hat.shape}` : '?';
    put(el,
      h('div', { class: 'pvhd' },
        h('button', { type: 'button', class: 'pvback', 'data-k': 'pet-back', onclick: () => onBack() }, icon('back', 14, 2.2), 'Back to the chat'),
        h('span', { class: 'pvt' }, `${agentName(a)} · its pet`),
        h('button', { type: 'button', class: 'abx', 'aria-label': 'Close (Esc closes the pet)', title: 'Close', onclick: () => onClose() }, icon('x', 16, 2.2))),
      h('div', { class: 'pvbd' },
        panel ? h('div', { class: 'pvacts' }, h('button', { type: 'button', class: 'btn sm sq', 'data-k': 'pet-back-sq', 'aria-label': 'Back to the agent', title: 'Back to the agent', onclick: () => onBack() }, icon('back', 14, 2.2))) : null,
        h('div', { class: 'pvtop' },
          h('div', { class: 'pvbox' }, big),
          h('div', { class: 'petid' },
            h('div', { class: 'pvinfo' },
              h('h2', { class: 'serif pvname' }, agentName(a)), // its agent's name: pets' own names aren't shown for now
              h('span', { class: 'pvkind' }, `${petKind(p)} · level ${lv}`),
              h('span', { class: 'pvline dim' }, hatched ? `Hatched ${hatched}` : p.ready ? 'Ready to hatch' : `Hatches at ${N(to)} tokens`)),
            level)),
        h('div', { class: 'pvstats' },
          stat('Strength', 'hp', `${p.hearts || 0} of ${MAX_HEARTS}`, MOOD_NAMES[p.mood] || p.mood || '', hearts),
          stat('Ate', 'ate', N(p.ate), 'tokens, input and output, all time'),
          stat('Hat', 'hat', hatName, p.hat ? 'found when it hatched' : 'a surprise: it shows at level 5'),
          stat('Hatched', 'age', hatched || 'not yet', hatched ? `on ${agentName(a)}` : p.ready ? 'open its agent to see it' : `at ${N(to)} tokens`)),
        h('div', { class: 'pvsec' }, h('span', { class: 'pvk' }, 'Growth'), growth),
        nextEl));
  }

  return {
    el, update,
    reset: () => { sig = ''; },
    focus: () => el.querySelector('[data-k="pet-back"]')?.focus({ preventScroll: true }),
  };
}
