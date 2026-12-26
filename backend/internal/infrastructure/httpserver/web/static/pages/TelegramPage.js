// TelegramPage: a bot of yours, linked to agents: the steps to add one
// (bot token, pair, pick an agent), then each bridge: its bot, alerts, its
// chats (each linked to one agent), what needs a word, and who is ignored.
// GET and POST /admin/v1/telegram (docs/protocol.md). The token goes to the
// service once, in setup's body: the page never keeps or shows it.
//
// It draws into its section's body (el, in settings.html). The page
// (pages/app.js) passes what it read and the commands:
//   telegram, error   GET /admin/v1/telegram, or why it couldn't be read
//   agents      the deck's agents; ordered: the same in the deck's order
//   flow        the Telegram flow, menu and confirms (pages/app.js keeps it:
//               an agent's page and Home open this page at a step or a row)
//   machine     'Mac' or 'computer'
//   drawFace(el, agent, pose)   an agent's face (its pet or its critter)
//   busy(button, fn, done), reload(...names), redraw(force)
//   copy(text, what)  copies (the page has the clipboard)
//   retry()     reads the page again
//   force       redraw even while you type in it
// update(props) draws it with new ones.

import { h, swap } from '../atoms/dom.js';
import { icon } from '../atoms/icon.js';
import { Button } from '../atoms/Button.js';
import { Chip } from '../atoms/Chip.js';
import { PageHead } from '../atoms/PageHead.js';
import { Note } from '../atoms/Note.js';
import { CopyButton } from '../atoms/CopyButton.js';
import { tgDat, tgActs } from '../atoms/tgParts.js';
import { radioKeys } from '../molecules/ChoiceGroup.js';
import { SettingRow } from '../molecules/SettingRow.js';
import { MenuButton } from '../molecules/MenuButton.js';
import { ErrorBox } from '../molecules/ErrorBox.js';
import { agentName, codexThread } from '../rules/agent.js';
import { poseOf } from '../rules/look.js';
import { plural, cap, ctxPct, verb } from '../rules/words.js';
import { ago, hhmm } from '../rules/time.js';
import {
  TG_PAIR_MIN, tgBridgesOf, tgAgentIn, tgNameIn, tgShowCode, tgBot, tgUser, tgChatName, tgKind, tgCantSee, tgChatEndedIn,
  tgChatHeld, tgBotName, tgChatKey, tgChatAgentIn, tgUntil, tgTries, tgWho, tgChats, tgOffline,
} from '../rules/telegram.js';
import * as commands from '../data/commands.js';

const btn = (text, onclick, cls = '', attrs = {}) => Button({ text, onClick: onclick, cls, attrs }).el;
const chip = (text, cls = '', ic = null, attrs = {}) => Chip({ text, cls, icon: ic, attrs }).el;
const head = (eyebrow, title, em) => PageHead({ eyebrow, title, em }).el;
const row = (title, meta, right, opts = {}) => SettingRow({ title, meta, right, ...opts }).el;
const note = (text, cls = '') => Note({ text, cls }).el;

export function TelegramPage({ el }) {
  let p = {};
  let flow = {};
  const tgBridges = () => tgBridgesOf(p.telegram);
  const tgAgent = (id) => tgAgentIn(p.agents, id);
  const tgName = (id) => tgNameIn(p.agents, p.telegram, id);
  const tgChatEnded = (c) => tgChatEndedIn(p.agents, c);
  const tgChatAgent = (c) => tgChatAgentIn(p.agents, c);
  const menuBtn = (key, label, items) => MenuButton({ key, label, items, getOpen: () => flow.menu, setOpen: (k) => { flow.menu = k; } }).el;

  // tgPost runs one op; the answer's bridge replaces the one on the page.
  async function tgPost(op, body = {}, btnEl = null, okMsg = null) {
    const r = await p.busy(btnEl, () => commands.telegram(op, body), okMsg);
    if (r !== undefined) { await p.reload('telegram'); p.redraw(true); }
    return r;
  }

  // tgFace: the linked agent's critter, or the paper plane.
  function tgFace(a, cls = '') {
    if (!a) return h('span', { class: 'ico' }, icon('send', 16, 1.8));
    const face = h('span', { class: `face dk tgface ${cls}`.trim() });
    face.style.setProperty('--body', '#FF4D00');
    face.style.setProperty('--cut', '#0A0A0A');
    const spr = h('span', { class: a.pet ? 'spr pet' : 'spr c' });
    p.drawFace(spr, a, poseOf(a)); // its pet, as on its tile; the critter without one
    face.append(spr);
    return face;
  }

  const tgSteps = (n) => h('ol', { class: 'tgsteps', 'aria-label': 'Steps' }, ['Bot token', 'Pair', 'Pick an agent'].map((s, i) =>
    h('li', { class: i + 1 < n ? 'done' : i + 1 === n ? 'on' : '', 'aria-current': i + 1 === n ? 'step' : null },
      h('b', { 'aria-hidden': 'true' }, i + 1 < n ? '✓' : String(i + 1)), s)));

  // tgCard: a state where it happens (TG-03): an eyebrow in its colour, then the rest.
  const tgCard = (eyebrow, cls, ...kids) => h('div', { class: 'tgcard', role: cls === 'bad' ? 'alert' : null }, h('span', { class: `eyebrow ${cls}` }, eyebrow), ...kids);
  const tgLine = (name, ch) => h('div', { class: 'tgline' }, h('span', { class: 'nm' }, name), ch);

  // The token field stays one element, so what you typed survives a redraw.
  function tgInput() {
    if (!flow.input) {
      flow.input = h('input', { type: 'password', id: 'tg-token', autocomplete: 'off', spellcheck: 'false', 'data-k': 'tg-token', 'aria-describedby': 'tg-token-h' });
      flow.input.addEventListener('keydown', (e) => { if (e.key === 'Enter') tgCheck(); });
    }
    return flow.input;
  }

  async function tgCheck(btnEl) {
    const t = flow, input = tgInput();
    const token = input.value.trim();
    if (!token || t.checking) { input.focus(); return; }
    t.checking = true; t.err = '';
    p.redraw(true);
    try {
      const r = await commands.telegram('setup', { token });
      input.value = '•'.repeat(Math.min(token.length, 46)); // dots only: the token is gone from the page
      t.bot = r; t.code = r.pairCode || ''; t.until = Date.parse(r.pairUntil) || Date.now() + TG_PAIR_MIN * 60000;
      await p.reload('telegram');
    } catch (e) {
      if (e.status === 401) return;
      t.err = e.status === 400 && /token was refused/.test(e.message) ? 'Telegram doesn\'t know this token. Copy it again from BotFather; it looks like 123456789:AA…'
        : e.status === 400 && e.message !== 'no token' ? `Telegram can't be reached from this ${p.machine}. Check its network, then check again.` : cap(e.message);
    } finally {
      t.checking = false;
      p.redraw(true);
      if (t.err) tgInput().focus();
    }
  }

  function tgNewToken(clear = true) {
    Object.assign(flow, { step: 1, bot: null, code: '', err: '', relink: '', confirm: null });
    if (clear) tgInput().value = '';
  }

  function tgNewSec() {
    const t = flow, input = tgInput();
    input.disabled = !!t.bot || t.checking;
    input.classList.toggle('bad', !!t.err);
    if (t.err) input.setAttribute('aria-invalid', 'true'); else input.removeAttribute('aria-invalid');
    const field = h('div', { class: 'field' }, h('label', { for: 'tg-token' }, 'Bot token'), input);
    let rest;
    if (t.bot) {
      rest = [
        h('div', { class: 'blk tgbot' }, row(t.bot.bot, `${t.bot.botName || 'Your bot'} · a bot you made`, chip('token works', 'ok', 'dot'), { name: true, pic: h('span', { class: 'ico acc' }, icon('send', 16, 1.8)) })),
        tgActs(btn('Next: pair', () => { t.step = 2; p.redraw(true); }, 'p', { 'data-k': 'tg-next' }), btn('Use another token', () => { tgNewToken(); p.redraw(true); setTimeout(() => tgInput().focus()); }, '', { 'data-k': 'tg-another' })),
      ];
    } else {
      rest = [
        t.checking ? h('div', { class: 'tgwait', role: 'status' }, h('span', { class: 'sq' }), h('span', { class: 'nm' }, 'Checking the token with Telegram…'), h('span', { class: 'sub' }, 'a second or two'))
          : t.err ? h('span', { class: 'sub err', id: 'tg-token-h' }, t.err)
            : h('span', { class: 'sub', id: 'tg-token-h' }, 'Make a bot with BotFather in Telegram (/newbot) and paste the token it gives you. It stays on this computer and is not shown again.'),
        tgActs(btn(t.err ? 'Check again' : 'Check token', (e) => tgCheck(e.currentTarget), 'p', { 'data-k': 'tg-check', disabled: t.checking }),
          btn('Cancel', () => { tgNewToken(); if (tgBridges().length) t.step = 0; p.redraw(true); }, '', { 'data-k': 'tg-cancel', disabled: t.checking })),
      ];
    }
    return h('section', { class: 'sec' }, h('div', { class: 'rule' }, h('h2', {}, 'New bridge')), tgSteps(1),
      h('div', { class: 'blk tgflow' }, field, rest));
  }

  // Step 2: send /start and the code from the account that will use the bot.
  function tgPairView(b) {
    const t = flow;
    const out = Date.now() > t.until;
    const code = h('div', { class: `term tgcode${out ? ' old' : ''}` }, h('span', { class: 'bigcode' }, h('span', { class: 'p' }, '/start'), ` ${tgShowCode(t.code)}`));
    const fresh = async (e) => {
      const r = await p.busy(e.currentTarget, () => commands.telegram('pair', { bridge: b.id }));
      if (r) { t.code = r.pairCode || ''; t.until = Date.parse(r.pairUntil) || Date.now() + TG_PAIR_MIN * 60000; await p.reload('telegram'); p.redraw(true); }
    };
    const body = out ? [
      h('span', { class: 'eyebrow mut' }, 'Pairing code ran out'), code,
      h('p', { class: 'txt' }, `This code is older than ${TG_PAIR_MIN} minutes. Get a new one and send that instead.`),
      tgActs(btn('New code', fresh, 'p', { 'data-k': 'tg-newcode' })),
    ] : [
      h('p', { class: 'txt' }, 'In Telegram, open ', h('span', { class: 'mono w' }, tgBot(b)), ' and send it this. Only the account that sends it can use the bot.'),
      h('div', { class: 'tgcoderow' }, code,
        CopyButton({ cls: '', attrs: { 'data-k': 'tg-copy' }, size: 14, stroke: 1.8, onCopy: () => p.copy(`/start ${tgShowCode(t.code)}`, 'Copied: paste it to the bot') }).el,
        h('a', { class: 'btn p', href: `https://t.me/${encodeURIComponent(b.bot.replace(/^@/, ''))}?start=${encodeURIComponent(t.code)}`, target: '_blank', rel: 'noreferrer' }, 'Open in Telegram')),
      h('div', { class: 'tgwait', role: 'status' }, h('span', { class: 'sq' }), h('span', { class: 'nm' }, 'Waiting for your message…'),
        h('span', { class: 'sub' }, `the code works for ${TG_PAIR_MIN} minutes · `, h('button', { type: 'button', class: 'btn link', 'data-k': 'tg-newcode', onclick: fresh }, 'new code'))),
    ];
    return [head('Telegram', 'Pair', 'your account.'),
      h('section', { class: 'sec' }, h('div', { class: 'rule' }, h('h2', {}, tgBot(b)), h('span', { class: 'm' }, b.botName || '')), tgSteps(2),
        h('div', { class: 'blk tgflow' }, body))];
  }

  // Step 3, or linking again (the bot's direct chat, or one chat of it with
  // t.relinkChat): one agent, picked like an option.
  function tgPickView(b) {
    const t = flow;
    const c = t.relink && t.relinkChat != null ? (b.chats || []).find((x) => x.chatId === t.relinkChat) : null;
    const now = c ? c.agent : b.agent;
    const what = c ? tgChatName(c) : tgBot(b);
    const live = p.ordered.filter((a) => a.status !== 'exited' && !codexThread(a)); // prompts can't go to the Codex app
    // The first pick is an agent the deck started: one in another app's window is only ever picked by hand.
    if (!live.some((a) => a.id === t.pick)) t.pick = (live.find((a) => a.id !== now && !a.external) || live.find((a) => !a.external))?.id || '';
    const lately = [...live].sort((x, y) => (x.external ? 1 : 0) - (y.external ? 1 : 0) || Date.parse(y.statusSince || 0) - Date.parse(x.statusSince || 0));
    let shown = t.all ? live : lately.slice(0, 2);
    if (!t.all && t.pick && !shown.some((a) => a.id === t.pick)) shown = [live.find((a) => a.id === t.pick), ...shown.slice(0, 1)];
    const group = h('div', { class: 'opts tgopts', role: 'radiogroup', 'aria-label': 'Agent' });
    shown.forEach((a) => {
      const on = a.id === t.pick;
      group.append(h('button', {
        type: 'button', class: `opt${on ? ' p' : ''}`, role: 'radio', 'aria-checked': on ? 'true' : 'false', tabindex: on ? '0' : '-1', 'data-k': `tg-pick:${a.id}`,
        onclick: () => { t.pick = a.id; p.redraw(true); },
        onkeydown: (e) => radioKeys(e, group, null),
      }, tgFace(a, 'sm'), h('span', { class: 'tgopt' }, h('span', {}, agentName(a)),
        h('span', { class: 'sub' }, `${a.status === 'running' ? verb(a.activity?.tool) : a.status} · ${ctxPct(a)}% ctx`)),
      h('span', { class: 'h' }, on ? 'picked' : a.id === now ? 'linked now' : '')));
    });
    const pick = live.find((a) => a.id === t.pick);
    const done = () => { Object.assign(t, { step: 0, relink: '', relinkChat: null, move: false, all: false, bot: null, code: '' }); tgInput().value = ''; p.redraw(true); };
    const link = async (e) => {
      // Moving a chat from a running agent to another asks first, naming both.
      if (c && c.agent && !tgChatEnded(c) && t.pick !== c.agent && !t.move) { t.move = true; p.redraw(true); return; }
      const r = c
        ? await tgPost('link', { bridge: b.id, chat: String(c.chatId), agent: t.pick }, e.currentTarget, (x) => `${what} → ${agentName(pick)}${x.deliveredMessages ? `: ${plural(x.deliveredMessages, 'held message')} delivered` : ''}`)
        : await tgPost('link', { bridge: b.id, agent: t.pick }, e.currentTarget, (x) => `${tgBot(b)} → ${agentName(pick)}${x.delivered ? `: ${plural(x.delivered, 'held batch', 'held batches')} delivered` : ''}`);
      if (r) done();
    };
    const move = t.move && c && pick ? tgCard('Move a chat', 'acc2', h('p', { class: 'txt' }, `Move ${what} from ${tgChatAgent(c)} to ${agentName(pick)}? What it sends from now on goes to ${agentName(pick)}; nothing already delivered moves.`),
      tgActs(btn('Keep it', () => { t.move = false; p.redraw(true); }, '', { 'data-k': 'tg-keep' }), btn('Move', link, 'p', { 'data-k': 'tg-move-yes' }))) : null;
    return [head('Telegram', 'Pick', 'one agent.'),
      h('section', { class: 'sec' }, h('div', { class: 'rule' }, h('h2', {}, what), h('span', { class: 'chip ok sp' }, h('i', { 'aria-hidden': 'true' }), `paired with ${tgUser(b)}`)),
        t.relink ? null : tgSteps(3),
        h('div', { class: 'blk tgflow tight' },
          h('p', { class: 'txt' }, c && c.kind !== 'dm' ? `What ${tgUser(b)} sends in ${what} goes to this agent. To send it to another agent later, link it again here.`
            : `Everything ${tgUser(b)} sends or forwards to ${tgBot(b)} goes to this agent. To send to another agent later, link it again here or from that agent's page.`),
          live.length ? group : h('p', { class: 'sub' }, 'No agent is running. Start one, then link the bot to it.'),
          !t.all && live.length > shown.length ? h('button', { type: 'button', class: 'btn link tgall', 'data-k': 'tg-all', onclick: () => { t.all = true; p.redraw(true); } }, `all ${live.length} agents`) : null,
          move || tgActs(pick ? h('button', { type: 'button', class: 'btn p', 'data-k': 'tg-link', onclick: link }, icon('link', 16, 1.8), `Link ${what} → ${agentName(pick)}`) : null,
            t.relink ? btn('Cancel', () => { Object.assign(t, { relink: '', relinkChat: null, move: false, all: false }); p.redraw(true); }, '', { 'data-k': 'tg-cancel' }) : null)))];
  }

  // tgChatMeta: the line under a chat's name.
  function tgChatMeta(b, c) {
    const kind = tgKind(c), people = c.kind !== 'dm' && c.members ? plural(c.members, 'person', 'people') : '';
    if (tgCantSee(c)) return [kind, people, c.linkedAt ? `added ${ago(c.linkedAt)}` : '', `${tgBotName(b)} isn't an admin yet`].filter(Boolean).join(' · ');
    if (c.left) return [kind, people, `${tgBotName(b)} was removed from it`].filter(Boolean).join(' · ');
    if (tgChatEnded(c)) {
      const a = tgAgent(c.agent);
      return [kind, people, `${tgChatAgent(c)} ended${a?.statusSince ? ` at ${hhmm(new Date(a.statusSince))}` : ''}`, 'nothing delivered since'].filter(Boolean).join(' · ');
    }
    if (!c.agent) return [kind, people, tgChatHeld(c) ? 'not linked, held' : 'no agent yet'].filter(Boolean).join(' · ');
    const answers = c.answers === 'mirror' ? 'mirrors everything' : 'Telegram replies only';
    const last = c.last ? `last delivery ${hhmm(new Date(c.last.at))} · ${c.last.summary}` : 'nothing delivered yet';
    return [kind, answers, last].join(' · ');
  }

  // tgChatRow: a chat, its state and what to do: Linked (with its menu),
  // held after its agent ended, or a group the bot can't fully read yet.
  function tgChatRow(b, c) {
    const t = flow, key = tgChatKey(b, c), name = tgChatName(c);
    const relink = () => { Object.assign(t, { relink: b.id, relinkChat: c.chatId, all: false, confirm: null }); p.redraw(true); };
    const unlink = () => { t.confirm = { kind: 'unlink', id: b.id, chat: c.chatId }; p.redraw(true); };
    const right = [];
    let cls = 'tgchat';
    if (c.approval !== 'approved') {
      // Waiting for approval: Approve and Deny each ask first (tgAsk).
      const ask = (kind) => () => { t.ask = { kind, id: b.id, chat: c.chatId }; p.redraw(true); };
      // A status, not a button: text and a dot, at the buttons' height.
      right.push(h('span', { class: 'tgstatus', role: 'status' }, h('i', { 'aria-hidden': 'true' }), 'Waiting for approval'),
        btn('Approve', ask('approve'), 'p', { 'data-k': `tg-approve:${key}` }),
        btn('Deny', ask('deny'), '', { 'data-k': `tg-deny:${key}` }));
      const pic = h('span', { class: `ico tgkind${c.kind === 'dm' ? ' acc' : ''}` }, icon(c.kind === 'dm' ? 'user' : 'users', 18, 1.8));
      // A waiting direct chat's name comes from the account that sent the code:
      // boxed. A waiting group was linked by the paired account itself.
      return row(c.kind === 'dm' ? tgDat(name) : name, tgAskedMeta(c), right, { name: true, cls: 'tgchat waiting', pic, id: key });
    }
    if (!c.agent && c.approvedAt && Date.now() - Date.parse(c.approvedAt) < 10 * 60000 && !tgCantSee(c)) {
      // Just approved, no agent yet: Link picks one.
      right.push(h('span', { class: 'btn sm tgpill ok', role: 'status' }, 'Approved'), btn('Link', relink, 'p', { 'data-k': `tg-link:${key}` }));
      const pic = h('span', { class: `ico tgkind${c.kind === 'dm' ? ' acc' : ''}` }, icon(c.kind === 'dm' ? 'user' : 'users', 18, 1.8));
      return row(tgDat(name), [tgKind(c), ' · ', tgId(c), ` · approved ${hhmm(new Date(c.approvedAt))}`], right, { name: true, cls, pic, id: key });
    }
    if (tgCantSee(c)) {
      right.push(chip('Can\'t see all messages', 'bad', 'dot'),
        btn('Link', () => { t.warn = t.warn === key ? '' : key; p.redraw(true); }, '', { 'data-k': `tg-link:${key}`, 'aria-expanded': t.warn === key ? 'true' : 'false' }));
    } else if (c.left) {
      right.push(chip('bot removed', 'off', 'dot'));
    } else if (tgChatEnded(c) || (!c.agent && tgChatHeld(c))) {
      cls += ' held';
      if (tgChatHeld(c)) right.push(chip(`${tgChatHeld(c)} held`, 'wait', 'dot'));
      right.push(btn(c.agent ? 'Link elsewhere' : 'Link', relink, 'p', { 'data-k': `tg-else:${key}` }));
      if (c.agent) right.push(h('button', { type: 'button', class: 'btn link mut', 'data-k': `tg-unlink:${key}`, onclick: unlink }, 'Unlink'));
    } else if (c.agent) {
      const a = tgAgent(c.agent);
      const answers = (mode) => () => tgPost('answers', { bridge: b.id, chat: String(c.chatId), answers: mode }, null,
        mode === 'mirror' ? `${name}: mirror everything` : `${name}: Telegram replies only`);
      right.push(menuBtn(`tg-linked:${key}`, `Linked · ${tgChatAgent(c)}`, [
        { text: 'Link to another agent…', run: relink },
        a ? { text: `Open ${agentName(a)}`, href: `#agent/${encodeURIComponent(a.id)}` } : null,
        { head: 'Answers back' },
        { opt: true, on: c.answers !== 'mirror', text: 'Telegram replies only', sub: 'answers to what was sent from here', run: answers('telegram') },
        { opt: true, on: c.answers === 'mirror', text: 'Mirror everything', sub: 'deck turns too, as You: and Agent:', run: answers('mirror') },
        { text: `Unlink ${name}`, bad: true, run: unlink },
      ].filter(Boolean)),
      h('button', { type: 'button', class: 'btn link mut', 'data-k': `tg-else:${key}`, onclick: relink }, 'Link elsewhere'),
      h('button', { type: 'button', class: 'btn link mut', 'data-k': `tg-unlink:${key}`, onclick: unlink }, 'Unlink'));
    } else {
      right.push(btn('Link', relink, '', { 'data-k': `tg-link:${key}` }));
    }
    const pic = h('span', { class: `ico tgkind${c.kind === 'dm' ? ' acc' : ''}${tgCantSee(c) ? ' bad' : ''}` }, icon(c.kind === 'dm' ? 'user' : 'users', 18, 1.8));
    const r = row(name, tgChatMeta(b, c), right, { name: true, cls, pic, id: key });
    if (t.warn !== key || !tgCantSee(c)) return r;
    // The warning: a group can't be linked until the bot is one of its admins.
    const bot = tgBotName(b);
    return h('div', { class: 'tgwarn', role: 'alert' }, r,
      h('div', { class: 'tgwarn-b' },
        h('p', { class: 'txt' }, h('b', {}, `${bot} isn't an admin in ${name}, so it can't see every message.`), ' Telegram only shows a bot that isn\'t an admin messages that start with / or mention it, so most of the conversation would never reach the agent.'),
        h('p', { class: 'txt' }, `Make ${bot} an admin: the group's name › Edit › Administrators › Add administrator › ${bot}. It needs no special rights. Then check again, or send /link in the group.`),
        tgActs(btn('Check again', async (e) => {
          const res = await tgPost('check', { bridge: b.id, chat: String(c.chatId) }, e.currentTarget);
          if (res?.chat?.readState === 'all') { t.warn = ''; relink(); }
        }, 'p', { 'data-k': `tg-check:${key}` }))));
  }

  const tgId = (c) => h('span', { class: 'mono tgid' }, `id ${c.kind === 'dm' ? c.fromId || c.chatId : c.chatId}`);
  // tgAskedMeta: "direct · id 5550142 · asked 14:02", "group · /link from Robin Vale · asked 14:09".
  function tgAskedMeta(c) {
    const at = c.requestedAt ? ` · asked ${hhmm(new Date(c.requestedAt))}` : '';
    return c.kind === 'dm' ? ['direct · ', tgId(c), at] : [`group · /link from ${c.fromName || 'you'}`, at];
  }

  // tgAsk: Approve and Deny ask first. Approve warns what it lets in, with
  // Cancel focused (the default); then the agent picker opens for a chat with
  // no agent. Deny says the chat goes and can't ask again for 24 hours.
  function tgAsk() {
    const t = flow, b = t.ask && (p.telegram?.bridges || []).find((x) => x.id === t.ask.id);
    const c = b && (b.chats || []).find((x) => x.chatId === t.ask.chat && x.approval !== 'approved');
    if (!c) { t.ask = null; return null; }
    const name = tgChatName(c), close = () => { t.ask = null; p.redraw(true); };
    // Cancel is the default, and looks it by its own style; it's focused, so
    // Enter cancels. The focus ring shows only for the keyboard.
    const cancel = h('button', { type: 'button', class: `btn sm${t.ask.kind === 'approve' ? ' def' : ''}`, 'data-k': 'tg-ask-cancel', onclick: close }, t.ask.kind === 'approve' ? 'Cancel' : 'Keep it');
    let box;
    if (t.ask.kind === 'approve') {
      const yes = async (e) => {
        const r = await p.busy(e.currentTarget, () => commands.telegram('approve', { bridge: b.id, chat: String(c.chatId) }), `${name} approved`);
        if (r === undefined) return;
        t.ask = null;
        await p.reload('telegram');
        const now = (p.telegram?.bridges || []).find((x) => x.id === b.id)?.chats?.find((x) => x.chatId === c.chatId);
        if (now && !now.agent && !tgCantSee(now)) Object.assign(t, { relink: b.id, relinkChat: c.chatId, all: false });
        p.redraw(true);
      };
      box = h('div', { class: 'tgask', role: 'alertdialog', 'aria-modal': 'true', 'aria-labelledby': 'tg-ask-h', 'aria-describedby': 'tg-ask-d' },
        h('div', { class: 'tgask-h', id: 'tg-ask-h' }, icon('warn', 22, 1.9), h('b', {}, 'Approve ', c.kind === 'dm' ? tgDat(name) : name, '? Are you sure?')),
        h('p', { class: 'txt w', id: 'tg-ask-d' }, c.kind === 'dm'
          ? 'This person will get full access to Claude through the linked agent. What they send runs as if you typed it on this computer: it can read and change files and run commands.'
          : `Your messages in this group will get full access to Claude through the linked agent: what you write there runs as if you typed it on this computer, and it can read and change files and run commands. Everyone in ${name} sees the agent's answers there.`),
        h('p', { class: 'txt' }, ...tgAskedMeta(c)),
        h('div', { class: 'tgask-a' }, cancel, btn('Approve', yes, 'd', { 'data-k': 'tg-ask-approve' })));
    } else {
      const yes = async (e) => { if (await tgPost('deny', { bridge: b.id, chat: String(c.chatId) }, e.currentTarget, `${name} denied`) !== undefined) close(); };
      box = h('div', { class: 'tgask deny', role: 'alertdialog', 'aria-modal': 'true', 'aria-describedby': 'tg-ask-d' },
        h('p', { class: 'txt w', id: 'tg-ask-d' }, 'Deny ', tgDat(name), '? It is removed and ', tgDat(name), ' can\'t try again for 24 hours.'),
        h('div', { class: 'tgask-a' }, cancel, btn('Deny', yes, 'd', { 'data-k': 'tg-ask-deny' })));
    }
    const wrap = h('div', { class: 'tgask-bg', onclick: (e) => { if (e.target === wrap) close(); },
      onkeydown: (e) => { if (e.key === 'Escape') { e.stopPropagation(); close(); } } }, box);
    setTimeout(() => { if (!box.contains(document.activeElement)) cancel.focus(); });
    return wrap;
  }

  // tgAlerts: an open alert, on top of the page, until it's acknowledged.
  function tgAlerts(b) {
    const list = b.alerts || [];
    if (!list.length) return null;
    const ack = (x) => (e) => tgPost('ack', { bridge: b.id, sender: x.key }, e.currentTarget, 'Acknowledged');
    return h('section', { class: 'sec' }, ...list.map((x) => {
      const rows = [];
      if (x.key === 'bot') {
        rows.push(h('span', { class: 'nm tgalert-t' }, 'Many senders are trying to get into your bot'),
          h('span', { class: 'sub' }, h('b', {}, tgTries(x.fails)), ' in the last hour · the pairing code was cancelled, make a new one to pair'));
      } else {
        const w = tgWho(x), first = (x.tries || [])[0];
        rows.push(h('span', { class: 'nm tgalert-t' }, 'Someone is trying to get into your bot'),
          h('span', { class: 'sub' }, w.name ? tgDat(w.name) : null, w.name ? ' ' : null, h('span', { class: 'mono tgid' }, `id ${w.id}`), ' · ', h('b', {}, tgTries(x.fails))),
          h('span', { class: 'sub' }, `${first ? `${hhmm(new Date(first))} to ` : ''}${hhmm(new Date(x.last))}${x.ignoredUntil ? ` · ignored until ${tgUntil(x.ignoredUntil)}` : ''}`));
      }
      const acts = x.key === 'bot' ? [btn('New code', async (e) => {
        const r = await p.busy(e.currentTarget, () => commands.telegram('pair', { bridge: b.id }));
        if (r) { Object.assign(flow, { step: 2, bot: r, code: r.pairCode || '', until: Date.parse(r.pairUntil) || Date.now() + TG_PAIR_MIN * 60000 }); await p.reload('telegram'); p.redraw(true); }
      }, '', { 'data-k': `tg-alert-code:${b.id}` })] : [];
      acts.push(btn('Acknowledge', ack(x), 'p', { 'data-k': `tg-ack:${x.key}` }));
      return h('div', { class: 'blk tgalert', role: 'alert' }, h('div', { class: 'row' }, h('span', { class: 'tgalert-i' }, icon('shield', 30, 1.8)), h('div', { class: 'grow' }, rows), h('div', { class: 'r' }, acts)));
    }));
  }

  // tgIgnored: senders still ignored after their alert was acknowledged (or
  // after a deny), until their time runs out.
  function tgIgnored(b) {
    const list = b.blocked || [];
    if (!list.length) return null;
    return h('section', { class: 'sec' }, h('div', { class: 'rule' }, h('h2', {}, 'Ignored')),
      h('div', { class: 'blk' }, list.map((x) => {
        const w = tgWho(x);
        return row(h('span', { class: 'mut' }, tgDat(w.name || w.id)), [w.kind, ' · ', h('span', { class: 'mono tgid' }, `id ${w.id}`), ` · ${tgTries(x.total)} · ignored until ${tgUntil(x.ignoredUntil)}`],
          chip('ignored', 'off', 'dot'), { name: true, cls: 'tgchat dim', pic: h('span', { class: 'ico tgkind mut' }, icon('ban', 18, 1.8)) });
      })));
  }

  // agent ended (what it holds), a delivery that didn't go in, the bot
  // removed from a group; and dropping a chat's held messages asks first.
  function tgChatCards(b) {
    const t = flow, bot = tgBotName(b), out = [];
    const keep = (text) => btn(text, () => { t.confirm = null; p.redraw(true); }, '', { 'data-k': 'tg-keep' });
    const dropAsk = (c) => () => { t.confirm = { kind: 'drop', id: b.id, chat: c.chatId }; p.redraw(true); };
    for (const c of tgChats(b)) {
      if (c.approval !== 'approved') continue;
      const name = tgChatName(c), key = tgChatKey(b, c), n = tgChatHeld(c);
      const relink = () => { Object.assign(t, { relink: b.id, relinkChat: c.chatId, all: false, confirm: null }); p.redraw(true); };
      if (t.confirm?.id === b.id && t.confirm.chat === c.chatId && t.confirm.kind === 'drop') {
        const where = c.kind === 'dm' ? 'your Telegram chat' : 'the Telegram group';
        out.push(tgCard('Drop held messages', 'bad', h('p', { class: 'txt' }, `Drop ${plural(n, 'held message')} from ${name}? ${n === 1 ? 'It is' : 'They are'} deleted from this ${p.machine}; ${n === 1 ? 'it stays' : 'they stay'} in ${where}.`),
          tgActs(keep(n === 1 ? 'Keep it' : 'Keep them'), btn(`Drop ${plural(n, 'message')}`, async (e) => {
            if (await tgPost('drop', { bridge: b.id, chat: String(c.chatId) }, e.currentTarget, (r) => `Dropped ${plural(r.dropped || 0, 'message')}`) !== undefined) { t.confirm = null; p.redraw(true); }
          }, 'd', { 'data-k': `tg-drop-yes:${key}` }))));
        continue;
      }
      const forget = (e) => tgPost('forget', { bridge: b.id, chat: String(c.chatId) }, e.currentTarget, `${name} is off the list`).then((r) => { if (r !== undefined) { t.confirm = null; p.redraw(true); } });
      if (c.left && t.confirm?.id === b.id && t.confirm.chat === c.chatId && t.confirm.kind === 'forget') {
        // What it holds would go too: asks first, Keep it the default.
        const keepIt = btn('Keep it', () => { t.confirm = null; p.redraw(true); }, 'def', { 'data-k': 'tg-keep' });
        setTimeout(() => keepIt.isConnected && keepIt.focus());
        out.push(tgCard('Remove, with messages held', 'bad', h('p', { class: 'txt' }, `Remove ${name} from the list? Its ${plural(n, 'held message')} ${n === 1 ? 'is' : 'are'} deleted from this ${p.machine}; ${n === 1 ? 'it stays' : 'they stay'} in Telegram.`),
          tgActs(keepIt, btn('Remove', forget, 'd', { 'data-k': `tg-forget-yes:${key}` }))));
        continue;
      }
      if (c.left) {
        out.push(tgCard(`${bot} removed from a group`, 'mut', tgLine(name, chip('bot removed', 'off', 'dot')),
          h('p', { class: 'txt' }, `Someone removed ${bot} from ${name}. The chat stays in the list, unlinked, so you can see what went where. Add ${bot} back and send /link to use it again.`),
          tgActs(btn('Remove from the list', n ? () => { t.confirm = { kind: 'forget', id: b.id, chat: c.chatId }; p.redraw(true); } : forget, '', { 'data-k': `tg-forget:${key}` }))));
        continue;
      }
      if (tgChatEnded(c) && n) {
        const a = tgAgent(c.agent);
        const at = a?.statusSince ? ` at ${hhmm(new Date(a.statusSince))}` : '';
        out.push(tgCard('A chat\'s agent ended', 'wait', tgLine(`${name} → ${tgChatAgent(c)}`, chip(`held ${n}`, 'wait', 'dot')),
          h('p', { class: 'txt' }, `${tgChatAgent(c)} ended${at}. ${plural(n, 'message')} from ${name} ${n === 1 ? 'is' : 'are'} waiting; link the chat to an agent to deliver ${n === 1 ? 'it' : 'them'}. Other chats are not affected.`),
          tgActs(btn('Link elsewhere', relink, 'p', { 'data-k': `tg-ended-link:${key}` }), btn(n === 1 ? 'Drop it' : 'Drop them', dropAsk(c), '', { 'data-k': `tg-ended-drop:${key}` }))));
      }
      if (c.failed) {
        const since = c.failedSince ? `${hhmm(new Date(c.failedSince))}: ` : '';
        out.push(tgCard('Couldn\'t deliver', 'bad', tgLine(`${name} → ${tgChatAgent(c)}`, null), h('div', {}, chip(`${c.failed} failed`, 'bad', 'dot')),
          h('p', { class: 'txt' }, `${since}it didn't go in. It is kept and tried again every minute; the chat's line then becomes "Delivered to ${tgChatAgent(c)}".`),
          tgActs(btn('Try now', (e) => tgPost('retry', { bridge: b.id }, e.currentTarget), '', { 'data-k': `tg-retry:${key}` }), btn(c.failed === 1 ? 'Drop it' : 'Drop them', dropAsk(c), '', { 'data-k': `tg-failed-drop:${key}` }))));
      }
    }
    return out.length ? h('div', { class: 'tgstates' }, out) : null;
  }

  // tgChatConfirm: unlinking one chat asks first.
  function tgChatConfirm(b) {
    const t = flow, c = (b.chats || []).find((x) => t.confirm?.id === b.id && x.chatId === t.confirm.chat);
    if (!c || t.confirm.kind !== 'unlink') return null;
    const name = tgChatName(c);
    const rest = c.kind === 'dm' ? `${tgBotName(b)} stays paired. Until you link it again, your messages are held and the bot says so.`
      : `${tgBotName(b)} stays in the group. Until you link it again, your messages from the group are held and the bot says so there.`;
    return tgCard('Unlink a chat', 'acc2', h('p', { class: 'txt' }, `Unlink ${name} from ${tgChatAgent(c)}? ${rest}`),
      tgActs(btn('Keep it', () => { t.confirm = null; p.redraw(true); }, '', { 'data-k': 'tg-keep' }),
        btn('Unlink', async (e) => { if (await tgPost('unlink', { bridge: b.id, chat: String(c.chatId) }, e.currentTarget, `${name} unlinked`)) { t.confirm = null; p.redraw(true); } }, 'd', { 'data-k': 'tg-unlink-yes' })));
  }

  // tgAddGroup: the four steps to add a group: three in Telegram,
  // the last here. The pictures under each step are examples, not controls.
  function tgAddGroup(b) {
    const bot = tgBotName(b), who = b.userId ? tgUser(b) : 'You';
    const step = (n, title, text, pic) => h('li', { class: 'blk tgstep' }, h('span', { class: 'eyebrow acc' }, `Step ${n}`),
      h('span', { class: 'nm wrap' }, title), h('span', { class: 'sub' }, text), h('div', { class: 'tgstep-pic', 'aria-hidden': 'true' }, pic));
    return h('ol', { class: 'tgsteps4', 'aria-label': 'Add a group' },
      step(1, 'Add the bot to the group', `In Telegram: the group's name › Add members › ${tgBot(b)}.`,
        h('div', { class: 'bub note' }, h('b', {}, who), ' added ', h('b', {}, bot))),
      step(2, 'Make it an admin', `The group's name › Edit › Administrators › Add administrator › ${bot}. It needs no special rights; being an admin lets it see your messages there, not only commands.`,
        h('div', { class: 'row tgmini' }, h('span', { class: 'nm' }, bot), chip('admin', 'ok', 'dot'))),
      step(3, 'Send /link in the group', 'The bot answers that the group waits for approval; the deck shows it as waiting, with Approve and Deny.',
        h('div', { class: 'tgbubs' }, h('div', { class: 'bub me' }, '/link'), h('div', { class: 'bub bot' }, 'This group is waiting for approval in agents deck.'))),
      // Step 4's picture is one quiet example row with made-up names, like steps 1 to 3.
      step(4, 'Approve it in the deck', 'In Settings › Telegram: Approve, then pick the agent.',
        h('div', { class: 'row tgmini' }, h('span', { class: 'nm wrap' }, 'design-crit ', h('span', { class: 'tgmini-to' }, '› api-tests')), chip('linked', 'ok', 'dot'))));
  }

  // tgBotSec: the bot, its token, who it's paired with, and its states.
  function tgBotSec(b) {
    const letter = (b.botName || tgBot(b).replace(/^@/, '') || '?').slice(0, 1).toUpperCase();
    const refused = b.error && /token was refused/.test(b.error);
    const tok = !b.on ? chip('No token', 'off', 'dot') : refused ? chip('Token refused', 'bad', 'dot') : chip('Token works', 'ok', 'dot');
    return h('section', { class: 'sec' },
      h('div', { class: 'rule' }, h('h2', {}, 'Bot'), h('span', { class: 'm' }, b.userId ? `paired with ${tgUser(b)}` : 'not paired yet')),
      h('div', { class: 'blk' }, row(tgBot(b), `${b.botName || 'Your bot'} · ${!b.userId && (b.pairUntil || tgChats(b).some((c) => c.kind === 'dm')) ? 'a new code is out: the direct chat that sends it waits below' : 'one bot for every chat below'}`,
        [tok, h('button', { type: 'button', class: 'btn link mut', 'data-k': `tg-token:${b.id}`, onclick: () => { tgNewToken(); p.redraw(true); setTimeout(() => tgInput().focus()); } }, 'Change token')],
        { name: true, cls: 'tgbotrow', pic: h('span', { class: 'tgletter', 'aria-hidden': 'true' }, letter) })),
      tgStates(b));
  }

  // tgChatsSec: every chat of the bot, then how to add a group.
  // tgChats: the bot's chats; a direct chat from an earlier pairing (a new

  function tgChatsSec(b) {
    const chats = tgChats(b);
    const linked = chats.filter((c) => c.agent && !c.left).length; // an ended agent is still linked: its chat holds
    const approved = chats.filter((c) => c.approval === 'approved').length; // a waiting chat isn't one of the bot's chats yet
    const waiting = chats.length - approved;
    const who = tgUser(b);
    return h('section', { class: 'sec' },
      h('div', { class: 'rule' }, h('h2', {}, 'Chats'), b.userId ? h('span', { class: 'm' }, `${plural(approved, 'chat')} · ${linked} linked`, waiting ? [' · ', h('span', { class: 'acc' }, `${waiting} waiting`)] : null) : null),
      h('div', { class: 'blk' }, chats.length ? chats.map((c) => tgChatRow(b, c))
        : row('No chats yet', b.userId ? 'Add the bot to a group as an admin and send /link there.' : 'Pair the bot first: the direct chat with you comes first.', null, { name: true, pic: h('span', { class: 'ico' }, icon('send', 16, 1.8)) })),
      tgChatConfirm(b),
      tgChatCards(b),
      // Groups need the paired account: before pairing, only the direct chat shows.
      b.userId ? h('button', { type: 'button', class: 'tgslot', 'aria-expanded': flow.addGroup === b.id ? 'true' : 'false', 'data-k': `tg-addgroup:${b.id}`,
        onclick: () => { flow.addGroup = flow.addGroup === b.id ? '' : b.id; p.redraw(true); } },
      h('span', { class: 'pl', 'aria-hidden': 'true' }, flow.addGroup === b.id ? '–' : '+'), h('span', {}, 'Add a group'), h('span', { class: 'sub' }, '4 steps · the bot and you in the same group')) : null,
      b.userId && flow.addGroup === b.id ? tgAddGroup(b) : null,
      h('div', { class: 'actions' }, h('span', { class: 'sub grow' }, b.userId ? `Only ${who}'s messages reach agents, in the direct chat and in linked groups. Each chat goes to one agent; one agent can have several chats.` : null),
        h('button', { type: 'button', class: 'btn link mut small', 'data-k': `tg-remove:${b.id}`, onclick: () => { flow.confirm = { kind: 'remove', id: b.id }; p.redraw(true); } }, 'Remove the bridge')));
  }

  // tgStates: what needs a word under the bridge's row (TG-03).
  function tgStates(b) {
    const t = flow, out = [];
    const keep = (text) => btn(text, () => { t.confirm = null; p.redraw(true); }, '', { 'data-k': 'tg-keep' });
    const c = t.confirm?.id === b.id && t.confirm.chat == null ? t.confirm.kind : ''; // a chat's own confirm shows under the chats
    const n = b.heldMessages || b.held;
    if (c === 'drop') {
      out.push(tgCard('Drop held messages', 'bad', h('p', { class: 'txt' }, `Drop ${plural(n, 'held message')} from ${tgBot(b)}? ${n === 1 ? 'It is' : 'They are'} deleted from this ${p.machine}; ${n === 1 ? 'it stays' : 'they stay'} in your Telegram chat.`),
        tgActs(keep(n === 1 ? 'Keep it' : 'Keep them'), btn(`Drop ${plural(n, 'message')}`, async (e) => { if (await tgPost('drop', { bridge: b.id }, e.currentTarget, (r) => `Dropped ${plural(r.dropped || 0, 'message')}`)) { t.confirm = null; p.redraw(true); } }, 'd', { 'data-k': 'tg-drop-yes' }))));
    } else if (c === 'unlink') {
      out.push(tgCard('Unlink', 'acc2', h('p', { class: 'txt' }, `Unlink ${tgBot(b)} from ${tgName(b.agent)}? The bot stays paired. Until you link it again, what ${tgUser(b)} sends is held and the bot says so.`),
        tgActs(keep('Keep it'), btn('Unlink', async (e) => { if (await tgPost('unlink', { bridge: b.id }, e.currentTarget, `${tgBot(b)} unlinked`)) { t.confirm = null; p.redraw(true); } }, 'd', { 'data-k': 'tg-unlink-yes' }))));
    } else if (c === 'remove') {
      out.push(tgCard('Remove the bridge', 'bad', h('div', { class: 'tgline' }, h('span', { class: 'ico' }, icon('key', 16, 1.8)), h('span', { class: 'nm' }, `Remove ${tgBot(b)}?`)),
        h('p', { class: 'txt' }, 'Forgets the token and the pairing on this computer. The bot itself stays in Telegram; held messages are dropped.'),
        tgActs(keep('Keep it'), btn('Remove', async (e) => { if (await tgPost('remove', { bridge: b.id }, e.currentTarget, `${tgBot(b)} removed`)) { t.confirm = null; p.redraw(true); } }, 'd', { 'data-k': 'tg-remove-yes' }))));
    }
    if (b.on && b.error) {
      const e = b.error;
      if (/token was refused/.test(e)) {
        out.push(tgCard('Token refused', 'bad', h('p', { class: 'txt' }, `Telegram refused ${b.bot || 'the bot'}'s token: it was revoked, or the bot was deleted. Paste a new token from BotFather.`),
          tgActs(btn('Use another token', () => { tgNewToken(); p.redraw(true); }, 'p', { 'data-k': 'tg-retoken' }))));
      } else if (/already uses|another program/.test(e)) {
        out.push(tgCard(/already uses/.test(e) ? 'Bot used by another bridge' : 'Someone else reads this bot', 'bad', h('p', { class: 'txt' }, `${cap(e)}.`),
          tgActs(btn('Try now', (ev) => tgPost('retry', { bridge: b.id }, ev.currentTarget), '', { 'data-k': 'tg-retry' }))));
      } else {
        out.push(tgCard('Telegram can\'t be reached', 'wait', tgLine(tgBot(b), chip('offline', 'wait', 'dot')),
          h('p', { class: 'txt' }, tgOffline(b)),
          tgActs(btn('Try now', (ev) => tgPost('retry', { bridge: b.id }, ev.currentTarget), '', { 'data-k': 'tg-retry' }))));
      }
    }
    if (b.on && !b.userId && !b.error && !tgChats(b).some((x) => x.kind === 'dm')) {
      out.push(tgCard('Not paired yet', 'mut', tgLine(tgBot(b), chip('not paired', 'off', 'dot')),
        h('p', { class: 'txt' }, 'The token works, but no one has sent the pairing code. Until then the bot answers no one.'),
        tgActs(btn('Pair', async (e) => {
          const r = await p.busy(e.currentTarget, () => commands.telegram('pair', { bridge: b.id }));
          if (r) { Object.assign(t, { step: 2, bot: r, code: r.pairCode || '', until: Date.parse(r.pairUntil) || Date.now() + TG_PAIR_MIN * 60000 }); await p.reload('telegram'); p.redraw(true); }
        }, 'p', { 'data-k': 'tg-pair' }))));
    }
    return out.length ? h('div', { class: 'tgstates' }, out) : null;
  }

  function build() {
    const t = flow;
    const err = p.error;
    if (err && !p.telegram) {
      if (err.status === 404) return [head('Telegram', 'Prompts from', 'your chats.'), note('This service runs no Telegram bridges: it is a demo, or older than this page.')];
      return [head('Telegram', 'Prompts from', 'your chats.'), ErrorBox({ message: err.message, onRetry: () => p.retry() }).el];
    }
    if (!p.telegram) return [];
    const list = tgBridges();
    const cur = (id) => (p.telegram.bridges || []).find((x) => x.id === id);
    if (t.step === 2 && t.bot) {
      const b = cur(t.bot.id) || t.bot;
      if (b.userId) { t.step = 3; t.bot = b; } else return tgPairView(b);
    }
    if (t.step === 3 && t.bot) return tgPickView(cur(t.bot.id) || t.bot);
    if (t.relink && cur(t.relink)) return tgPickView(cur(t.relink));
    t.relink = '';
    if (!list.length || t.step === 1) {
      t.step = 1;
      if (t.bot) return [head('Telegram', 'Prompts from', 'your chats.'), tgNewSec()];
    }
    if (t.step === 1) return [head('Telegram', 'Prompts from', 'your chats.'), tgNewSec()];
    if (t.focus) setTimeout(() => { document.querySelector(`[data-row="${CSS.escape(t.focus)}"], [data-k="tg-ack:${CSS.escape(t.focus.replace(/^alert:/, ''))}"]`)?.scrollIntoView({ block: 'center' }); t.focus = ''; }, 50);
    return [head('Telegram', 'Prompts from', 'your chats.'), ...list.flatMap((b) => [tgAlerts(b), tgBotSec(b), tgChatsSec(b), tgIgnored(b)]), tgAsk()];
  }

  function update(props) {
    p = props;
    flow = props.flow;
    swap(el, build, props.force);
  }
  return { el, update };
}
