// CpuGuard: Settings, Agents: what the deck does when the computer is
// busy, the schedule for the limit, and who uses the CPU.
//
// props: what the page read and its commands:
//   guard       settings.cpuGuard (absent on an older service: nothing drawn)
//   cpu         system.cpu: how busy the whole computer is (absent while the guard is off)
//   self        GET /admin/v1/cpu: the deck's own CPU and the computer's
//   machine     'Mac' or 'computer'
//   platform    the service's platform (darwin/arm64...)
//   agents      the deck's agents
//   readTop()   who uses the CPU the most, as read last (the page reads it
//               again every 30 s while this shows)
//   getDraft(), setDraft(draft)  the schedule being edited (the page keeps it)
//   drawFace(el, agent, pose)    an agent's face (its pet or its critter)
//   onPatch(body, button)        PATCH /admin/v1/settings
//   onBack(button)     back to the schedule from a limit set by hand
//   onSave(button)     saves the schedule being edited
//   onAgent(path, id, button, done)  slows an agent or gives it full speed
//   redraw()           draws the page again
// update(props) is not needed: the page draws it again.

import { h } from '../atoms/dom.js';
import { icon } from '../atoms/icon.js';
import { critter } from '../atoms/sprite.js';
import { Button } from '../atoms/Button.js';
import { Chip } from '../atoms/Chip.js';
import { Switch } from '../atoms/Switch.js';
import { Select } from '../atoms/Select.js';
import { ChoiceGroup } from '../molecules/ChoiceGroup.js';
import { SettingRow } from '../molecules/SettingRow.js';
import { Block } from '../molecules/Block.js';
import { TOOL_NAMES } from '../rules/agent.js';
import { poseOf } from '../rules/look.js';
import { plural } from '../rules/words.js';
import { pct } from '../rules/formats.js';
import { hhmm, whenAt } from '../rules/time.js';

const btn = (text, onclick, cls = '', attrs = {}) => Button({ text, onClick: onclick, cls, attrs }).el;
const chip = (text, cls = '', ic = null, attrs = {}) => Chip({ text, cls, icon: ic, attrs }).el;
const toggle = (label, on, onChange, opts = {}) => Switch({ label, on, onChange, ...opts }).el;
const seg = (label, options, current, onChange, opts = {}) => ChoiceGroup({ label, options, current, onChange, ...opts }).el;
const blk = (...rows) => Block({ rows }).el;
const row = (title, meta, right, opts = {}) => SettingRow({ title, meta, right, ...opts }).el;

// What Using the most measures over: it comes from ps, whose %cpu is a
// decaying average of about the last minute on macOS, and each process's
// average since it started on Linux.
const topWindow = (p) => ((p.platform || '').startsWith('darwin') ? 'about the last minute' : 'since each program started');

// cpuFace: who uses the CPU, in a 40 px box: an agent's critter with its
// hat (as its tile draws it), the deck's own critter, or a program's first
// letter.
function cpuFace(p, u, a) {
  if (u.kind === 'deck') return h('span', { class: 'face' }, critter({ hat: { shape: 'propeller', color: 'blue' }, cut: '#141412', centre: true }));
  if (u.kind !== 'agent') return h('span', { class: 'face lt', 'aria-hidden': 'true' }, [...(u.name || '?').trim()][0]?.toUpperCase() || '?');
  const face = h('span', { class: 'face dk' });
  face.style.setProperty('--body', '#FF4D00');
  face.style.setProperty('--cut', '#141412');
  const spr = h('span', { class: 'spr c' });
  p.drawFace(spr, a, a ? poseOf(a) : 'idle');
  face.append(spr);
  return face;
}

// cpuUserRow: one user of the CPU, a whole line: face, name (an agent's
// biggest programs under it), a bar and its share of every core. more: what goes at the end of the line.
function cpuUserRow(p, u, more = []) {
  const a = u.kind === 'agent' ? p.agents.find((x) => x.id === u.agent) : null;
  const name = u.kind === 'deck' ? 'agents deck' : u.name;
  const kind = u.kind === 'deck' ? 'agentctl and its helpers'
    : u.kind === 'agent' ? (a && TOOL_NAMES[a.tool]) || 'agent'
      : 'not an agent · the deck only shows it';
  const cmds = (u.commands || []).map((x) => `${x.name} ${x.percent < 1 ? x.percent.toFixed(1) : Math.round(x.percent)}%`).join(' · ');
  const fill = h('div');
  fill.style.width = `${Math.max(0, Math.min(100, u.percent))}%`;
  return h('div', { class: 'cpuu' }, cpuFace(p, u, a),
    h('span', { class: 'grow' }, h('span', { class: 'nm', title: name }, name), h('span', { class: 'sub' }, kind),
      cmds ? h('span', { class: 'sub cmds', title: 'What uses the most on its terminal' }, cmds) : null),
    h('span', { class: 'bar', 'aria-hidden': 'true' }, fill),
    h('b', { class: 'mono pc' }, u.percent < 1 ? `${u.percent.toFixed(1)}%` : pct(u.percent)),
    ...more);
}

// usingTheMost: under When the Mac is busy: who uses the CPU, each agent
// with its biggest programs; while busy, Slow it and Full speed.
function usingTheMost(p) {
  const c = p.cpu?.available ? p.cpu : null;
  if (!c) return null;
  const top = p.readTop();
  const rule = h('div', { class: 'rule' }, h('h2', {}, 'Using the most'), h('span', { class: 'm' }, `${topWindow(p)} · 100% = every core`));
  if (top && !top.available) return [rule, blk(h('div', { class: 'row thin' }, h('span', { class: 'sub' }, `Not listed here: ${top.why}.`)))];
  const users = (top?.users || []).filter((u) => u.percent >= 0.5 || u.kind === 'deck');
  const slowed = c.slowed || [];
  for (const id of slowed) { // a slowed agent stays listed, so Full speed is at hand
    const a = p.agents.find((x) => x.id === id);
    if (a && !users.some((u) => u.agent === id)) users.push({ kind: 'agent', agent: id, name: a.title || a.aiTitle || id, percent: a.cpu || 0 });
  }
  if (!users.length) return [rule, blk(h('div', { class: 'row thin' }, h('span', { class: 'sub' }, top ? 'Nothing uses the CPU right now.' : 'Looking…')))];
  const byYou = (id) => (c.slowedByYou ? c.slowedByYou.includes(id) : !!p.agents.find((x) => x.id === id)?.slowedByYou);
  const act = (path, id, text, done) => btn(text, (e) => p.onAgent(path, id, e.currentTarget, done), '', { 'data-k': `cpu-${path}:${id}` });
  // The last two slots of a line: Slowed (by the guard) or Slowed by you,
  // then Full speed; or, while busy, Slow it (macOS only). Programs and the
  // deck leave them empty.
  const slots = (u) => {
    let c1 = null, c2 = null;
    if (u.kind === 'agent' && slowed.includes(u.agent)) {
      c1 = byYou(u.agent)
        ? chip('Slowed by you', 'acc', null, { title: `You slowed this agent. It goes back to full speed when the ${p.machine} is calm, or with Full speed` })
        : chip('Slowed', 'acc', null, { title: 'Slowed by the CPU guard: it was using the most CPU' });
      c2 = act('full-speed', u.agent, 'Full speed', 'Back to full speed');
    } else if (c.busy && u.kind === 'agent' && p.machine === 'Mac') c2 = act('slow', u.agent, 'Slow it', 'Running it in the background until the Mac is calm');
    return [h('span', { class: 'act' }, h('span', { class: 'cs' }, c1), h('span', { class: 'bs' }, c2))];
  };
  return [rule, h('div', { class: 'blk cputop' }, users.map((u) => cpuUserRow(p, u, slots(u))))];
}

// ---- the schedule for the limit

const DAYS = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'];
const DAY_NAMES = ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday', 'Sunday'];
const LIMITS = [60, 65, 70, 75, 80, 85, 90, 95];
const HALF_HOURS = Array.from({ length: 49 }, (_, i) => `${String(Math.floor(i / 2)).padStart(2, '0')}:${i % 2 ? '30' : '00'}`); // 00:00 to 24:00
const minsOf = (t) => { const m = /^(\d\d):(\d\d)$/.exec(t || ''); return m ? Number(m[1]) * 60 + Number(m[2]) : null; };

// schedDraft: the blocks being edited, from the saved ones until you change one.
function schedDraft(p, g) {
  if (!p.getDraft()?.dirty) p.setDraft({ blocks: (g.schedule?.blocks || []).map((b) => ({ ...b, days: [...b.days] })), dirty: false, err: '' });
  return p.getDraft();
}
const editSched = (p, fn) => { const s = p.getDraft(); fn(s.blocks); s.dirty = true; s.err = ''; p.redraw(); };

// smallSel: a block's pickers (styled selects).
const smallSel = (label, options, current, onChange, key) => Select({ label, options, current, onChange, key, size: 'sm' }).el;

// blockRow: one block, edited in place: days, from, to, limit, remove.
function blockRow(p, b, i) {
  const n = `Block ${i + 1}`;
  const edit = (fn) => editSched(p, fn);
  const days = h('div', { class: 'days', role: 'group', 'aria-label': `${n}: days` }, DAYS.map((d, j) => h('button', {
    type: 'button', class: 'day', 'aria-pressed': b.days.includes(d) ? 'true' : 'false', 'aria-label': DAY_NAMES[j], title: DAY_NAMES[j], 'data-k': `sched-day:${i}:${d}`,
    onclick: () => edit((bl) => { const on = new Set(bl[i].days); if (on.has(d)) on.delete(d); else on.add(d); bl[i].days = DAYS.filter((x) => on.has(x)); }),
  }, 'MTWTFSS'[j])));
  const f = minsOf(b.from), t = minsOf(b.to);
  const field = (label, el) => h('div', { class: 'field' }, h('span', { class: 'kl' }, label), el);
  return h('div', { class: 'sblk', 'data-row': `block-${i}` },
    field('Days', days),
    field('From', smallSel(`${n}: from`, HALF_HOURS.slice(0, 48).map((v) => ({ value: v, text: v })), b.from, (v) => edit((bl) => { bl[i].from = v; }), `sched-from:${i}`)),
    field('To', smallSel(`${n}: to`, HALF_HOURS.slice(1).map((v) => ({ value: v, text: v })), b.to, (v) => edit((bl) => { bl[i].to = v; }), `sched-to:${i}`)),
    field('Limit', smallSel(`${n}: limit`, LIMITS.map((v) => ({ value: String(v), text: `${v}%` })), String(b.limit), (v) => edit((bl) => { bl[i].limit = Number(v); }), `sched-limit:${i}`)),
    h('button', { type: 'button', class: 'btn sm rm', 'aria-label': `Remove ${n.toLowerCase()}`, title: 'Remove', 'data-k': `sched-rm:${i}`, onclick: () => edit((bl) => { bl.splice(i, 1); }) }, icon('x', 14)),
    h('span', { class: 'sub nx' }, f !== null && t !== null && t < f ? 'ends the next day' : ''));
}

// weekPreview: the week as seven tracks, the blocks on them (an unsaved
// edit too), today marked and a line for now. Read only.
function weekPreview(blocks, base) {
  const now = new Date();
  const today = (now.getDay() + 6) % 7;
  const segs = DAYS.map(() => []);
  for (const b of blocks) {
    const f = minsOf(b.from), t = minsOf(b.to);
    if (f === null || t === null || f === t) continue;
    for (const d of b.days) {
      const j = DAYS.indexOf(d);
      if (j < 0) continue;
      if (t > f) segs[j].push([f, t, b]);
      else { segs[j].push([f, 1440, b]); if (t > 0) segs[(j + 1) % 7].push([0, t, b]); }
    }
  }
  const at = (el, from, to) => { el.style.left = `${(from / 1440) * 100}%`; el.style.width = `${((to - from) / 1440) * 100}%`; return el; };
  const tracks = DAYS.map((d, j) => {
    const trk = h('div', { class: 'trk' }, segs[j].map(([f, t, b]) => {
      const el = at(h('span', { class: 'wb', title: `${b.from}-${b.to} · ${b.limit}%` }, t - f >= 150 ? `${b.limit}%` : ''), f, t);
      el.style.setProperty('--a', String(Math.max(0.15, (100 - b.limit) / 40)));
      return el;
    }));
    if (j === today) {
      const line = h('i', { class: 'now' });
      line.style.left = `${((now.getHours() * 60 + now.getMinutes()) / 1440) * 100}%`;
      trk.append(line);
    }
    return h('div', { class: `wk${j === today ? ' today' : ''}` }, h('span', { class: 'wd' }, DAY_NAMES[j].slice(0, 3)), trk);
  });
  const scale = h('div', { class: 'wk scale' }, h('span', { class: 'wd' }),
    h('div', { class: 'trk' }, ['00', '06', '12', '18', '24'].map((x, k) => { const el = h('span', {}, x); el.style.left = `${k * 25}%`; return el; })));
  return h('div', { class: 'week', role: 'img', 'aria-label': `The week: ${blocks.length ? plural(blocks.length, 'block') : 'no blocks'}, ${base}% the rest of the time` },
    scale, ...tracks, h('span', { class: 'sub' }, `The rest of the week: ${base}%.`));
}

// limitNow: the limit in use, in one line, with Back to schedule while a
// limit picked by hand is on.
function limitNow(p, c) {
  if (!c) return null;
  if (c.limitFrom === 'override') {
    const back = btn('Back to schedule', (e) => p.onBack(e.currentTarget), '', { 'data-k': 'cpu-back' });
    return h('div', { class: 'row thin' }, h('span', { class: 'ttl' }, `Now ${c.limit}%, set by ${c.by || 'hand'}${c.setAt ? ` at ${whenAt(c.setAt)}` : ''}${c.until ? ` · until ${whenAt(c.until)}` : ''}`), h('div', { class: 'r' }, back));
  }
  return h('div', { class: 'row thin' }, h('span', { class: 'ttl' }, `Now ${c.limit}%${c.until ? `, until ${whenAt(c.until)} · then ${c.next}%` : ''}`));
}

// scheduleRows: the blocks, one row each, Add a block, Save, the week, and
// the limit now.
function scheduleRows(p, g) {
  const s = schedDraft(p, g);
  const out = [];
  const list = h('div', { class: 'sblks' }, s.blocks.length ? s.blocks.map((b, i) => blockRow(p, b, i))
    : h('span', { class: 'sub' }, `No blocks yet: the limit is ${g.limit}% all week.`));
  const add = btn([icon('plus', 13), 'Add a block'], () => editSched(p, (bl) => { bl.push({ days: DAYS.slice(0, 5), from: '09:00', to: '18:00', limit: 60 }); }), '', { 'data-k': 'sched-add', disabled: s.blocks.length >= 50 });
  const save = btn('Save', (e) => p.onSave(e.currentTarget), 'p', { 'data-k': 'sched-save', disabled: !s.dirty });
  const discard = s.dirty ? btn('Discard changes', () => { p.setDraft(null); p.redraw(); }, 'link small', { 'data-k': 'sched-discard' }) : null;
  out.push(h('div', { class: 'row top sched' }, h('div', { class: 'grow' },
    list,
    s.err ? h('p', { class: 'note err', role: 'alert' }, s.err) : null,
    h('div', { class: 'actions' }, add, h('div', { class: 'r' }, discard, save)),
    weekPreview(s.blocks, g.limit))));
  return out;
}

function build(p) {
  const g = p.guard;
  if (!g) return null; // an older service
  const set = (patch, el) => p.onPatch({ cpuGuard: patch }, el);
  const m = p.machine;
  const sched = !!g.schedule?.on;
  const c = p.cpu;
  const rows = [row('Watch the CPU', `How busy the whole ${m} is, every 5 seconds.`, [toggle('Watch the CPU', g.on, (on, el) => set({ on }, el), { key: 'cpu-on' })])];
  if (g.on) {
    // With the schedule on, the Limit row is the limit for the rest of the
    // week ("schedule" in the same patch says so).
    rows.push(h('div', { class: 'row top' }, h('div', { class: 'grow' },
      h('div', { class: 'actions' },
        h('div', { class: 'field' }, h('span', { class: 'kl' }, 'Limit'), seg('Limit', LIMITS.map((v) => ({ value: v, text: `${v}%` })), g.limit, (v) => set(sched ? { limit: v, schedule: { on: true } } : { limit: v }), { key: 'cpu-limit', cls: 'even' })),
        h('div', { class: 'field' }, h('span', { class: 'kl' }, 'For'), seg('For', [{ value: '1m', text: '1 min' }, { value: '2m', text: '2 min' }, { value: '5m', text: '5 min' }], g.for, (v) => set({ for: v }), { key: 'cpu-for', cls: 'even' }))),
      h('span', { class: 'sub' }, `${sched ? 'Your limit for the rest of the week, outside the blocks below. ' : ''}Over it, then under ${g.limit - 10}% for a minute to clear. 100% is every core.`))));
    rows.push(row('Follow a schedule', `Other limits for parts of the week, on this ${m}'s clock. It repeats every week.`,
      [toggle('Follow a schedule', sched, (on, el) => { p.setDraft(null); return set({ schedule: { on } }, el); }, { key: 'cpu-sched' })]));
    if (sched) rows.push(...scheduleRows(p, g));
    if (sched && c?.available) rows.push(limitNow(p, c));
    rows.push(row('Show a warning', `In the log, the bar on top and Home, with who uses the CPU.`, [chip('Always')]));
    rows.push(row('Hold queued prompts', 'And agents started over MCP. What you type or press still goes at once.', [toggle('Hold queued prompts', g.hold, (on, el) => set({ hold: on }, el), { key: 'cpu-hold' })]));
    const mac = m === 'Mac';
    rows.push(row('Slow down the heaviest agent', mac ? 'Runs it in the background (efficiency cores, slower disk) until the Mac is calm. macOS only.' : 'macOS only.',
      [toggle('Slow down the heaviest agent', mac && g.slow, (on, el) => set({ slow: on }, el), { key: 'cpu-slow', disabled: !mac })]));
  }
  const mc = p.self?.machine;
  const parts = [];
  if (c && !c.available) parts.push(`The CPU can't be read here (${c.why}), so nothing is held.`);
  else if (c || mc?.available) parts.push(`Now ${pct(c ? c.percent : (mc.last1 ?? mc.now))}`);
  if (c?.peak) parts.push(`busiest today ${pct(c.peak.percent)} at ${hhmm(new Date(c.peak.at))}`);
  const self = p.self?.last1 || p.self?.sinceStart;
  if (self && mc?.cores) parts.push(`agents deck ${(self.percent / mc.cores).toFixed(1)}%`);
  if (parts.length) rows.push(h('div', { class: 'row thin' }, h('span', { class: 'sub' }, parts.join(' · '))));
  const top = g.on ? usingTheMost(p) : null;
  return h('section', { class: 'sec', id: 'cpu', 'data-sec': 'cpu' }, h('div', { class: 'rule' }, h('h2', {}, `When the ${m} is busy`)), blk(...rows),
    top ? h('div', { class: 'sec', id: 'cpu-top', 'data-sec': 'cpu-top' }, ...top) : null);
}

export function CpuGuard(props) {
  return { el: build(props), update: () => {} };
}
