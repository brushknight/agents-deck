// AgentPage: an agent's own page (#agent/<id>): AgentDetails wide, and
// beside it the deck in small and who else needs you ("Next waiting" while
// this one waits). Over it: back to the deck, and the agents before and
// after (among the waiting ones while this one waits). Below the details,
// in their More group: Telegram here (which bot sends to this agent).
//
// It also hands AgentDetails what it draws an agent from, on this page and
// in the sidebar beside Home and the map (templates/AgentSidebar.js): the
// queue, read here when it changes, the answers on their way, the restarts
// asked here and how they go, and the commands.
//
// AgentPage(ctx): the page reads what pages/app.js has read, and keeps the
// browser to it:
//   store            what the pages have read (S): state, system, accounts,
//                    telegram; page, arg, panel; tg (the Telegram flow)
//   agents()         the agents in the deck's state
//   order()          the agents by their spot on the deck
//   fx(a)            an agent's egg bursting, its pet popping in
//   see(a)           you see the agent on its page: a ready egg hatches
//   machine()        "Mac" or "computer"
//   limits(a)        its account's usage limits
//   load(what)       read again
//   reload()         read the state again and follow it
//   redraw()         draw the open page again
//   syncBar()        the agent sidebar follows the address
//   releaseQueue()   Send now: the held queue goes in although the computer
//                    is busy (resolves once asked)
//   openPet(a)       its pet, in the sidebar over Home
//   close()          closes the sidebar
//   busy(button, fn, done)   a button busy while it acts
//   go(hash)         opens another address (the page has the address)
// Returns { route, update, shown, leave, key, detailsProps }: route is what
// router.add takes; update follows the state; key(e) takes 1 to 9 while the
// agent asks; detailsProps(a, wide) is AgentDetails' props.

import { h, sv, put } from '../atoms/dom.js';
import { icon } from '../atoms/icon.js';
import { Button } from '../atoms/Button.js';
import { PageHead } from '../atoms/PageHead.js';
import { Note } from '../atoms/Note.js';
import { tgActs } from '../atoms/tgParts.js';
import { radioKeys } from '../molecules/ChoiceGroup.js';
import { SettingRow } from '../molecules/SettingRow.js';
import { MenuButton } from '../molecules/MenuButton.js';
import { AgentDetails } from '../organisms/AgentDetails.js';
import { MiniDeck } from '../organisms/MiniDeck.js';
import { NeedsYouList } from '../organisms/NeedsYouList.js';
import { agentName, asksYou, outUntil, restartSaid } from '../rules/agent.js';
import { plural } from '../rules/words.js';
import { pageOf } from '../rules/deckPages.js';
import { tgBridgesOf, tgNameIn, tgOpenIn, tgBot, tgUser } from '../rules/telegram.js';
import * as queries from '../data/queries.js';
import { awayWord } from '../rules/machines.js';
import * as commands from '../data/commands.js';

const btn = (text, onclick, cls = '', attrs = {}) => Button({ text, onClick: onclick, cls, attrs }).el;
const row = (title, meta, right, opts = {}) => SettingRow({ title, meta, right, ...opts }).el;

export function AgentPage(ctx) {
  const S = ctx.store;
  const agentsList = ctx.agents;

  let agentView = null; // { id, details, side, crumbs, back, tg }
  // The answers on their way, kept here so a redraw and the other view of the
  // agent (the sidebar, its page) show them: prompt id -> { key, status }.
  const sending = new Map();
  // The restarts asked here, kept so the note says how one goes while the
  // agent ends and starts again (its details draw anew at each step):
  // id -> { state, text, bad }, state being restarting or done.
  const restarts = new Map();

  // queueOf: an agent's queued prompts. They are read again when the count,
  // its status or the CPU guard changes; the details redraw when they come.
  const queues = new Map(); // id -> { sig, items, error }
  function queueOf(a) {
    const sig = `${a.queued || 0}|${a.status}|${a.statusSince || ''}|${S.system?.cpu?.hold ? 'held' : ''}`;
    let q = queues.get(a.id);
    if (q && q.sig === sig) return q;
    q = { sig, items: a.queued ? q?.items || [] : [], error: '' };
    queues.set(a.id, q);
    if (a.queued) {
      queries.agentQueue(a.id).then((r) => { if (queues.get(a.id) === q) { q.items = r?.queue || []; redrawAgent(); } },
        (ex) => { if (ex.status !== 401 && ex.status !== queries.STALE_VIEW && queues.get(a.id) === q) { q.error = `Queued prompts: ${ex.message}`; redrawAgent(); } });
    }
    return q;
  }
  const redrawAgent = () => { ctx.syncBar(); if (S.page === 'agent') updateAgent(); };

  // restart: the agent starts again on its own conversation, as agentctl
  // restart does (force: also while it works or asks). It reads how the
  // restart goes every half second, for up to 90 seconds.
  async function restart(a, force) {
    const set = (r, state = 'done') => { restarts.set(a.id, { state, ...restartSaid(r) }); redrawAgent(); };
    set({ result: 'restarting' }, 'restarting');
    let r;
    try {
      r = await commands.agentRestart(a.id, { force });
    } catch (ex) {
      if (ex.status === 401) { restarts.delete(a.id); return; }
      set(ex.data?.result ? ex.data : { result: 'failed', reason: ex.message });
      return;
    }
    for (let tries = 180; r?.result === 'restarting' && tries > 0; tries--) {
      await new Promise((ok) => { setTimeout(ok, 500); });
      try { r = await queries.agentRestart(a.id); } catch (ex) { if (ex.status === 401) { restarts.delete(a.id); return; } }
    }
    set(r?.result === 'restarting' ? { result: 'failed', reason: 'no answer within 90 seconds (the deck shows where it is)' } : r);
  }

  // agentCmd: what the details may do with an agent.
  function agentCmd(a) {
    const reload = () => ctx.reload();
    return {
      focus: () => commands.agentFocus(a.id),
      resume: () => commands.agentResume(a.id),
      interrupt: () => commands.agentInterrupt(a.id),
      answer: (promptId, key) => commands.agentAnswer(a.id, promptId, key),
      prompt: async (body) => { const r = await commands.agentPrompt(a.id, body); if (r?.status === 'queued') await reload(); return r; },
      cancelQueued: async (it) => {
        let gone = false;
        try {
          await commands.queueCancel(a.id, it.id);
        } catch (ex) {
          if (ex.status !== 404) throw ex;
          gone = true;
        }
        queues.delete(a.id);
        await reload();
        return gone;
      },
      releaseQueue: () => ctx.releaseQueue(),
      handoff: (account) => commands.agentHandoff(a.id, account),
      dismiss: () => commands.agentDismiss(a.id),
      restart: (force) => restart(a, force),
      hat: async (body) => { await commands.agentHat(a.id, body); await reload(); },
      // From the page, its pet opens in the sidebar over Home.
      openPet: () => ctx.openPet(a),
      close: () => ctx.close(),
    };
  }

  // detailsProps: what AgentDetails draws an agent from.
  const detailsProps = (a, wide) => ({
    agent: a, wide, accounts: S.accounts || [], queue: queueOf(a), held: !!S.system?.cpu?.hold, machine: ctx.machine(),
    limits: ctx.limits(a), outUntil: outUntil(a), panel: !!S.panel, ...ctx.fx(a),
    sent: a.waiting ? sending.get(a.waiting.id) : null, onSending: (id, s) => { if (s) sending.set(id, s); else sending.delete(id); }, cmd: agentCmd(a),
    telegram: wide ? agentView?.tg : null, restart: restarts.get(a.id) || null, fullHref: `#agent/${encodeURIComponent(a.id)}`,
    away: awayWord(S.machines),
  });

  function drawAgent() {
    const a = agentsList().find((x) => x.id === S.arg);
    agentView = null;
    const back = h('a', { class: 'btn link', href: '#home', 'data-k': 'deck-back' }, icon('back', 14), 'Deck');
    if (!a) return [h('div', { class: 'crumbs' }, back), PageHead({ eyebrow: 'Deck', title: 'This agent isn\'t on the deck', em: 'any more.' }).el, Note({ text: 'It ended or was removed.', cls: '' }).el];
    const side = h('div', { class: 'agentside' });
    const crumbs = h('div', { class: 'crumbs' });
    const tg = h('div', { class: 'blk tgherewrap', hidden: true });
    agentView = { id: a.id, details: null, side, crumbs, back, tg };
    fillAgent();
    return [crumbs, h('div', { class: 'deckrow agentrow' }, agentView.details.el, side)];
  }

  function updateAgent() {
    if (!agentView || !agentView.details.el.isConnected) return;
    if (!agentsList().some((x) => x.id === agentView.id)) { ctx.redraw(); return; }
    fillAgent();
  }

  function fillAgent() {
    const a = agentsList().find((x) => x.id === agentView.id);
    const list = a.status === 'waiting' ? agentsList().filter((x) => x.status === 'waiting') : ctx.order();
    const i = list.findIndex((x) => x.id === a.id);
    const step = (d) => list[(i + d + list.length) % list.length];
    const nav = (d, label, path) => h('a', { class: 'ico', href: `#agent/${encodeURIComponent(step(d).id)}`, 'aria-label': label }, sv('svg', { width: 16, height: 16, viewBox: '0 0 24 24', fill: 'none', stroke: 'currentColor', 'stroke-width': 2, 'stroke-linecap': 'round', 'aria-hidden': 'true' }, sv('path', { d: path })));
    put(agentView.crumbs, agentView.back, h('span', { class: 'kl' }, `/ ${agentName(a)}`), h('span', { class: 'sp' }),
      list.length > 1 ? nav(-1, 'Previous agent', 'M14.5 5.5L8 12l6.5 6.5') : null,
      h('span', { class: 'sub' }, `${i + 1} of ${list.length}${a.status === 'waiting' ? ' waiting' : ''}`),
      list.length > 1 ? nav(1, 'Next agent', 'M9.5 5.5L16 12l-6.5 6.5') : null);
    const page = pageOf(a);
    const others = agentsList().filter((x) => asksYou(x) && x.id !== a.id);
    put(agentView.side, h('span', { class: 'kl' }, 'The deck'), MiniDeck({ agents: agentsList(), page, current: a.id, fx: ctx.fx }).el,
      others.length ? NeedsYouList({ title: a.status === 'waiting' ? 'Next waiting' : 'Needs you', agents: others, max: 4, href: (x) => `#${S.page === 'home' ? 'home' : 'agent'}/${encodeURIComponent(x.id)}`, fx: ctx.fx }).el : null);
    ctx.see(a); // you see its page: a ready egg hatches
    const props = detailsProps(a, true);
    if (agentView.details) agentView.details.update(props); else agentView.details = AgentDetails(props);
    tgHere(agentView.tg, a);
  }

  // ---- Telegram here ----

  const tgName = (id) => tgNameIn(agentsList(), S.telegram, id);
  const tgOpen = (b) => tgOpenIn(agentsList(), b);
  // tgMenuBtn: the Linked button and its menu (molecules/MenuButton.js);
  // S.tg.menu is the one open.
  const tgMenuBtn = (key, label, items) => MenuButton({ key, label, items, getOpen: () => S.tg.menu, setOpen: (k) => { S.tg.menu = k; } }).el;

  // tgHere: the agent page's Telegram row, in TG-02's four states: linked
  // here; no bot sends here; picking the bridge; and the confirm that names
  // both agents when the bot moves.
  const tgPaired = () => tgBridgesOf(S.telegram).filter((b) => b.on && b.userId);
  function tgHere(holder, a) {
    const list = tgPaired();
    const st = S.tg.here?.id === a.id ? S.tg.here : null;
    const key = JSON.stringify([a.id, a.status, list.map((b) => [b.id, b.agent, b.bot, b.userName]), st, S.tg.menu.startsWith('tg-here:') ? S.tg.menu : '']);
    if (holder.dataset.key === key) return;
    holder.dataset.key = key;
    const set = (v) => { S.tg.here = v ? { id: a.id, ...v } : null; tgHere(holder, agentsList().find((x) => x.id === a.id) || a); };
    if (!list.length || a.status === 'exited') { holder.replaceChildren(); holder.hidden = true; return; }
    holder.hidden = false;
    const here = list.find((b) => b.agent === a.id);
    const link = async (b, el) => {
      const r = await ctx.busy(el, () => commands.telegram('link', { bridge: b.id, agent: a.id }), (x) => `${tgBot(b)} → ${agentName(a)}${x.delivered ? `: ${plural(x.delivered, 'held batch', 'held batches')} delivered` : ''}`);
      if (r) { await ctx.load('telegram'); set(null); }
    };
    const pickBridge = (b, el) => (b.agent && tgOpen(b) ? set({ mode: 'confirm', bridge: b.id }) : link(b, el));
    let kids;
    if (st?.mode === 'confirm') {
      const b = list.find((x) => x.id === st.bridge);
      if (!b) { set(null); return; }
      kids = h('div', { class: 'tgherebox' }, h('span', { class: 'eyebrow acc2' }, `Link ${tgBot(b)} here?`),
        h('p', { class: 'txt' }, `${tgBot(b)} sends to `, h('b', { class: 'mono w' }, tgName(b.agent)), ` now. After this, what ${tgUser(b)} sends goes to ${agentName(a)} instead. Nothing already sent moves.`),
        tgActs(btn(`Keep ${tgName(b.agent)}`, () => set(null), '', { 'data-k': 'tg-keep' }), btn('Link here', (e) => link(b, e.currentTarget), 'p', { 'data-k': 'tg-here-yes' })));
    } else if (st?.mode === 'unlink' && here) {
      kids = h('div', { class: 'tgherebox' }, h('span', { class: 'eyebrow acc2' }, 'Unlink'),
        h('p', { class: 'txt' }, `Unlink ${tgBot(here)} from ${agentName(a)}? The bot stays paired. Until you link it again, what ${tgUser(here)} sends is held and the bot says so.`),
        tgActs(btn('Keep it', () => set(null), '', { 'data-k': 'tg-keep' }), btn('Unlink', async (e) => {
          if (await ctx.busy(e.currentTarget, () => commands.telegram('unlink', { bridge: here.id }), `${tgBot(here)} unlinked`)) { await ctx.load('telegram'); set(null); }
        }, 'd', { 'data-k': 'tg-unlink-yes' })));
    } else if (st?.mode === 'pick') {
      const group = h('div', { class: 'opts', role: 'radiogroup', 'aria-label': 'Bridge' });
      list.forEach((b, i) => group.append(h('button', {
        type: 'button', class: 'opt p', role: 'radio', 'aria-checked': i ? 'false' : 'true', tabindex: i ? '-1' : '0', 'data-k': `tg-bridge:${b.id}`,
        onclick: (e) => pickBridge(b, e.currentTarget), onkeydown: (e) => radioKeys(e, group, null),
      }, h('span', { class: 'k' }, String(i + 1)), h('span', {}, tgBot(b)), h('span', { class: 'h' }, b.agent ? `now → ${tgName(b.agent)}` : 'not linked'))));
      kids = h('div', { class: 'tgherebox tight' },
        h('div', { class: 'tgline' }, h('span', { class: 'eyebrow mut' }, 'Link Telegram here · pick a bridge'),
          h('button', { type: 'button', class: 'btn link mut small sp', 'data-k': 'tg-here-cancel', onclick: () => set(null) }, 'Cancel')),
        group,
        h('div', { class: 'tgslot sm', 'aria-disabled': 'true' }, h('span', {}, '+ another bot'), h('span', { class: 'sub' }, 'later')));
    } else if (here) {
      kids = row(`${tgBot(here)} sends here`, `What ${tgUser(here)} sends arrives as one prompt per burst.`,
        tgMenuBtn(`tg-here:${here.id}`, `Linked · ${tgBot(here)}`, [
          { text: 'Link to another agent…', run: () => { Object.assign(S.tg, { relink: here.id, all: false, step: 0 }); ctx.go('#telegram'); } },
          { text: `Open ${tgBot(here)}`, href: '#telegram' },
          { text: 'Unlink', bad: true, run: () => set({ mode: 'unlink' }) },
        ]), { name: true, cls: 'tghere', pic: h('span', { class: 'ico acc' }, icon('send', 16, 1.8)) });
    } else {
      const b = list[0];
      kids = row('No bot sends here', list.length > 1 ? `${plural(list.length, 'bot')} send to other agents.` : b.agent ? `${tgBot(b)} sends to ${tgName(b.agent)} now.` : `${tgBot(b)} isn't linked to an agent.`,
        h('button', { type: 'button', class: 'btn sm', 'data-k': 'tg-here', onclick: () => set({ mode: 'pick' }) }, icon('link', 16, 1.8), 'Link Telegram here'),
        { name: true, cls: 'tghere', pic: h('span', { class: 'ico' }, icon('send', 16, 1.8)) });
    }
    holder.replaceChildren(kids);
    const focus = holder.querySelector('[data-k="tg-here-yes"], [data-k^="tg-bridge:"], [data-k="tg-unlink-yes"]');
    if (st && focus) focus.focus({ preventScroll: true });
  }

  // key: a digit answers the agent while it asks (answer says so, and the
  // key is taken).
  function key(e) {
    if (agentView?.details && /^[1-9]$/.test(e.key) && agentView.details.answer(e.key)) e.preventDefault();
  }

  return {
    route: { body: 'agent-body', draw: drawAgent, needs: ['state'], extras: ['accounts', 'telegram'], nav: 'home', top: false, back: '#home' },
    update: updateAgent,
    shown: () => !!agentView,
    leave: () => { agentView = null; for (const [id, r] of restarts) if (r.state === 'done') restarts.delete(id); },
    key,
    detailsProps,
  };
}
