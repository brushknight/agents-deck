// MachinesPage: the workspace's machines (#machines): every machine with
// its letter and colour (the service's), its version, how many agents and
// which accounts they run in, and whether it can be reached; Invite a
// machine (#machines/invite: a one-time code, made only when you ask, since
// a new code cancels any made before, and the line to run on the new
// machine; the page keeps its code while it is good); Join a workspace (#machines/join: the address and the code
// are checked as you type, and Join turns on only once the other machine's
// fingerprint matches the code; this machine's row offers it only while
// the machine is on its own, and Leave once it is in a workspace); and what Home does when a machine is out
// of reach. Without a network listener it says why.
//
// It draws into its section's body (el, in settings.html). The page
// (pages/app.js) passes what it read:
//   arg         '', 'invite' or 'join' (the address after #machines/)
//   machines    GET /admin/v1/machines
//   settings    GET /admin/v1/settings (onAway)
//   system      GET /admin/v1/system (this machine's version and platform)
//   agents      the deck's agents (counts and accounts per machine)
//   busy, toast, copy(text), patch(body, button)   pages/app.js's
//   views       GET /admin/v1/machines/views: who views this machine
//   viewing     another machine's deck is on screen: nothing can be pressed
//   viewsChanged()  reads the machines and the views again
//   reload()    reads the machines again; redraw(force) draws the page again
//   go(address) opens another address (Join it, for a deck on this network)
//   force       redraw even while you type in it
// update(props) draws it with new ones. leave() forgets the page's forms.

import { h, swap } from '../atoms/dom.js';
import { Button } from '../atoms/Button.js';
import { Chip } from '../atoms/Chip.js';
import { TwoStepButton } from '../atoms/TwoStepButton.js';
import { CopyButton } from '../atoms/CopyButton.js';
import { PageHead } from '../atoms/PageHead.js';
import { MachineLetter } from '../atoms/MachineLetter.js';
import { Section } from '../molecules/Section.js';
import { Block } from '../molecules/Block.js';
import { SettingRow } from '../molecules/SettingRow.js';
import { ChoiceGroup } from '../molecules/ChoiceGroup.js';
import { Terminal, prompt } from '../molecules/Terminal.js';
import { ViewPasswordCard } from '../organisms/ViewPasswordCard.js';
import { plural } from '../rules/words.js';
import { viewersOf, passwordFormProblem, hereWord } from '../rules/view.js';
import { whenAt } from '../rules/time.js';
import { machineList, awayWord, colorOf, accountsOn, agentsOn, fpShort, inWorkspace, linkedNone, leftToast, removedNote, rttText, memberNotes, removeWhat, removeDone, removeError } from '../rules/machines.js';
import * as commands from '../data/commands.js';

const btn = (text, onClick, cls = '', attrs = {}) => Button({ text, onClick, cls, attrs }).el;
const link = (text, href, cls = '', attrs = {}) => Button({ text, href, cls, attrs }).el;
const sec = (title, meta, more, ...content) => Section({ title, meta, more, content }).el;
const row = (title, meta, right, opts = {}) => SettingRow({ title, meta, right, ...opts }).el;
const blk = (rows, cls = '') => Block({ rows, cls }).el;

// How long Join a workspace waits after the last key before it checks.
const CHECK_AFTER = 600;
// How long Remove waits for its second press: long enough to read what it does.
const ARMED_FOR = 10000;

export function MachinesPage({ el }) {
  let p = {};
  let invite = null; // the code made for Invite a machine: { code, expires, port, fingerprint }
  let inviting = false;
  // inviteError: why the last code couldn't be made. The page never makes a
  // code by itself: a new code cancels the one out there (made here, in
  // another tab or with agentctl machines invite), so only a press does.
  let inviteError = '';
  let tick = 0; // the code's countdown
  // Join a workspace: what is typed, and the check of it.
  let join = { address: '', code: '', check: null, error: '', joined: null };
  let checkTimer = 0;
  let checkRow = null, joinBtn = null; // this draw's, filled in place as the check answers
  // Leave: one button for the page's life, so a redraw (every few seconds)
  // keeps it waiting for its second press, and leaving (sent, no answer
  // yet) keeps it off: Leave goes once.
  let leaveBtn = null;
  let leaving = false;
  // Remove, on another machine's row: one button per machine for the page's
  // life, like Leave. The first press arms it and shows what removing does
  // under the row; a second press within ARMED_FOR removes. removing: sent,
  // no answer yet (it goes once); removeErr: why the last try didn't remove.
  const removeBtns = new Map();
  let armed = '', armedTimer = 0;
  const removing = new Set();
  const removeErr = new Map();

  // The view password's two fields: open or not, and why the service
  // refused what was typed. What is typed is never kept here.
  let vp = { form: '', problem: '' };

  const thisLabel = () => ((p.system?.platform || '').startsWith('darwin') ? 'this Mac' : 'this machine');

  function status(m) {
    if (m.reachable) return Chip({ text: 'Online', cls: 'ok mnst', icon: 'dot' }).el;
    const w = awayWord(p.machines);
    return Chip({ text: m.awaySince ? `${w} since ${whenAt(m.awaySince)}` : w, cls: 'mnst off', icon: 'dot' }).el;
  }

  function metaOf(m) {
    const bits = [m.self ? p.system?.version : m.version, plural(agentsOn(p.machines, p.agents, m.name), 'agent')];
    const accounts = accountsOn(p.machines, p.agents, m.name);
    if (accounts.length) bits.push(accounts.join(', '));
    if (!m.self && m.reachable) bits.push(rttText(m));
    let s = bits.filter(Boolean).join(' · ');
    if (!m.self && !m.reachable && m.oneWay) s += ' · it reaches this machine, but this one can\'t reach it (its port 7341 may be closed)';
    if (!m.self && m.waiting) s += ` · ${plural(m.waiting, 'call')} waiting for it`;
    return s;
  }

  // selfAction: on this machine's row, Join a workspace while it is on its
  // own, and Leave once it knows another machine (joining another workspace
// means leaving first).
  function selfAction() {
    if (!inWorkspace(p.machines) && !leaving) return link('Join a workspace', '#machines/join', '', { 'data-k': 'mn-join-link' });
    // Linked with no machine yet, only introductions under way: Leave
    // cancels them and empties nothing shared, and its confirm says so.
    const confirm = linkedNone(p.machines) ? 'Again: cancel the introductions' : 'Again: leave the workspace';
    if (!leaveBtn) {
      leaveBtn = TwoStepButton({ label: 'Leave', confirm, run: doLeave });
      leaveBtn.el.setAttribute('data-k', 'mn-leave');
    }
    leaveBtn.update({ label: leaving ? 'Leaving…' : 'Leave', confirm, run: doLeave });
    leaveBtn.el.disabled = leaving;
    return leaveBtn.el;
  }

  async function doLeave() {
    if (leaving) return;
    leaving = true;
    p.redraw(true);
    try {
      const res = await commands.machinesLeave();
      p.toast(leftToast(res));
      await p.reload();
    } catch (e) {
      if (e.status !== 401) p.toast(`Not left: ${e.message}`, true);
    }
    leaving = false;
    leaveBtn = null; // a fresh one next time
    p.redraw(true);
  }

  function removeAction(m) {
    let b = removeBtns.get(m.name);
    if (!b) {
      b = Button({ text: 'Remove', onClick: () => pressRemove(m.name), attrs: { 'data-k': `mn-remove-${m.name}` } });
      removeBtns.set(m.name, b);
    }
    const busy = removing.has(m.name);
    b.update({ text: busy ? 'Removing…' : armed === m.name ? `Again: remove ${m.name}` : 'Remove', cls: armed === m.name && !busy ? 'armed' : '', disabled: busy });
    return b.el;
  }

  function pressRemove(name) {
    if (removing.has(name)) return;
    clearTimeout(armedTimer);
    if (armed !== name) {
      armed = name;
      removeErr.delete(name);
      armedTimer = setTimeout(() => { armed = ''; p.redraw(true); }, ARMED_FOR);
      p.redraw(true);
      return;
    }
    armed = '';
    doRemove(name);
  }

  async function doRemove(name) {
    removing.add(name);
    p.redraw(true);
    try {
      const r = await commands.machinesRemove(name);
      p.toast(removeDone(name, !!r?.told));
      await p.reload();
    } catch (e) {
      if (e.status !== 401) removeErr.set(name, removeError(name, e));
      if (e.status === 404) await p.reload();
    }
    removing.delete(name);
    removeBtns.delete(name); // a fresh one next time
    p.redraw(true);
  }

  // removeNote: under a machine's row, what removing it does (armed), that
  // it is under way, or why it wasn't removed.
  function removeNote(m) {
    const note = (cls, title, body) => h('div', { class: `mnnote${cls}`, 'data-k': `mn-remove-note-${m.name}`, role: cls ? 'alert' : 'status' },
      h('span', { class: 'mnttl' }, title), body);
    if (removing.has(m.name)) return note('', `Removing ${m.name}`, h('span', { class: 'txt dim' }, 'Telling it and the other machines. This takes a few seconds.'));
    if (armed === m.name) {
      const others = machineList(p.machines).filter((x) => !x.self && x.name !== m.name).map((x) => x.name);
      const what = removeWhat(m, agentsOn(p.machines, p.agents, m.name), others, awayWord(p.machines) || undefined);
      return note(' bad', `Press again to remove ${m.name}`, h('ul', { class: 'mnwhat' }, what.map((t) => h('li', {}, t))));
    }
    if (removeErr.has(m.name)) return note(' bad', 'Not removed', h('span', { class: 'txt dim' }, removeErr.get(m.name)));
    return null;
  }

  // notes: what this machine saw about a machine's CA, each with the
  // command that settles it.
  function notes(m) {
    const ns = memberNotes(m, whenAt);
    if (!ns.length) return null;
    return ns.map((n) => h('span', { class: 'mnnote', 'data-k': `mn-note-${m.name}` },
      h('span', { class: 'txt' }, n.text), n.cmd ? h('span', { class: 'term inl mono' }, n.cmd) : null));
  }

  // removed: on this machine's row, who removed it and when.
  function removed() {
    const n = removedNote(p.machines, whenAt);
    if (!n) return null;
    return h('span', { class: 'mnnote gone', 'data-k': 'mn-removed' },
      h('span', { class: 'mnremovedttl' }, n.title), h('span', { class: 'txt' }, n.text));
  }

  function rows(compact) {
    return blk(machineList(p.machines).map((m) => row(
      h('span', {}, m.name, m.self ? [' ', Chip({ text: thisLabel() }).el] : null),
      metaOf(m),
      [status(m), compact ? null : m.self ? selfAction() : removeAction(m)],
      { pic: h('span', { class: 'ico mnico' }, MachineLetter({ name: m.name, color: m.color, off: !m.reachable, size: 'lg' }).el), id: `mn-${m.name}`,
        below: compact ? null : m.self ? removed() : [notes(m), removeNote(m)].flat().filter(Boolean) },
    )));
  }

  // Others the workspace knows that this machine isn't linked with yet
  // (members), and decks heard on this network that aren't in it (seen):
  // shown when the service sends them.
  function others() {
    const out = [];
    const members = p.machines?.members || [];
    if (members.length) {
      const says = (x) => (x.state === 'joining' ? `joining it${x.by ? `, introduced by ${x.by}` : ''}`
        : x.state === 'expected' ? `it joins this machine when it can${x.by ? `, introduced by ${x.by}` : ''}` : 'in the workspace, not linked with this machine yet');
      out.push(sec('Joining', plural(members.length, 'machine'), null, blk(members.map((x) => row(x.name, says(x), null, { name: true, below: notes(x) })))));
    }
    const seen = p.machines?.seen || [];
    if (seen.length) {
      out.push(sec('On this network', 'not in this workspace', null, blk(seen.map((x) => row(x.name, (x.addresses || []).join(' · ') || null,
        (x.addresses || []).length ? btn('Join it', () => { join = { ...join, address: x.addresses[0], check: null }; p.go('#machines/join'); }, '', { 'data-k': `mn-seen-${x.name}` }) : null,
        { name: true })))));
    }
    return out;
  }

  // ---- Let other machines view this one ----

  // sendPassword: set, change, reset or clear the view password. It is done
  // only when the service said so. Whatever went wrong (too short, a wrong
  // current one, a password file it can't read or write, no answer) is said
  // under the fields, which stay open. A session that ended (401) has its
  // own screen: the fields stay as they are.
  async function sendPassword(button, send, done) {
    const form = vp.form;
    let ok = false;
    let failed = '';
    await p.busy(button, async () => {
      try { await send(); ok = true; } catch (e) {
        if (e?.status === 401) throw e;
        failed = String(e?.message || 'It didn\'t work. Try again.');
      }
    });
    if (ok) { vp = { form: '', problem: '' }; p.toast(done); } else { vp = { form, problem: failed }; }
    await p.viewsChanged();
    p.redraw(true);
  }

  function viewCard() {
    const color = (name) => colorOf((p.machines?.machines || []).find((m) => m.name === name)?.color);
    const away = (name) => (p.machines?.machines || []).find((m) => m.name === name)?.reachable === false;
    return ViewPasswordCard({
      status: p.machines?.viewPassword || null, viewers: viewersOf(p.views, hereWord(p.system?.platform)), colorOf: color, awayOf: away,
      here: hereWord(p.system?.platform), readOnly: !!p.viewing, form: vp.form, problem: vp.problem, check: passwordFormProblem,
      onForm: (form) => { vp = { form, problem: '' }; p.redraw(true); },
      // A password is its call's argument and the request's body only.
      onSet: (password, button, current) => sendPassword(button, () => commands.viewPasswordSet(password, current), current ? 'The view password changed' : 'Viewing is on'),
      onReset: (password, button) => sendPassword(button, () => commands.viewPasswordReset(password), 'The view password was reset'),
      onOff: (current, button) => sendPassword(button, () => commands.viewPasswordClear(current), 'Viewing is off'),
      onEnd: async (name, button) => {
        await p.busy(button, async () => { await commands.viewsEnd(name); }, `${name}'s view ended`);
        await p.viewsChanged();
        p.redraw(true);
      },
    }).el;
  }

  // ---- the list ----

  function list() {
    const n = machineList(p.machines).length;
    const onAway = p.settings?.onAway || 'ask';
    const w = awayWord(p.machines);
    return [
      sec('In this workspace', n > 1 ? `${plural(n, 'machine')}, equal` : 'just this one', ['Invite a machine', '#machines/invite'], rows(false)),
      ...others(),
      viewCard(),
      sec(`When a machine is ${w}`, 'nothing restarts by itself', null, blk([row('On Home',
        onAway === 'ask' ? 'Ask me: one card over Home while it is away: wait, or Do nothing to hide it until the next time' : 'Do nothing: its tiles stay grey until it is back',
        ChoiceGroup({ label: `When a machine is ${w}`, key: 'mn-onaway', current: onAway,
          options: [{ value: 'ask', text: 'Ask me' }, { value: 'nothing', text: 'Do nothing' }],
          onChange: (v) => p.patch({ onAway: v }) }).el)])),
      sec('Trust', null, null, h('p', { class: 'txt dim' },
        'Every machine in this workspace sees every agent, its prompts and answers, and can act on it. Invite only machines you trust.')),
    ];
  }

  // ---- Invite a machine ----

  async function newCode(b) {
    if (inviting) return;
    inviting = true;
    if (b) b.disabled = true;
    try {
      invite = await commands.machinesInvite();
      inviteError = '';
    } catch (e) {
      invite = null;
      inviteError = e.message || 'The code couldn\'t be made.';
    }
    inviting = false;
    p.redraw(true);
    if (invite) countdown();
  }

  const left = () => (invite ? Math.round((Date.parse(invite.expires) - Date.now()) / 1000) : 0);
  const mmss = (s) => `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
  let tickOn = false;
  function stopTick() { clearInterval(tick); tickOn = false; }
  function countdown() {
    stopTick();
    tickOn = true;
    tick = setInterval(() => {
      const t = el.querySelector('[data-mn-left]');
      if (!t || !t.isConnected) { stopTick(); return; }
      if (left() <= 0) { stopTick(); p.redraw(true); return; }
      t.textContent = mmss(left());
    }, 1000);
  }

  function invitePart() {
    const make = (text, cls = 'p') => btn(text, (e) => newCode(e.currentTarget), cls, { 'data-k': 'mn-new' });
    const cancels = 'A code works once, for 5 minutes. Making one cancels any code made before it, here, in another window or with agentctl machines invite.';
    const parts = [];
    if (inviting) parts.push(blk([row('One-time code', 'Making one…', null)]));
    else if (!invite && inviteError) parts.push(blk([row('No code made', inviteError, make('Make a code'), { cls: 'err' })]));
    else if (!invite) parts.push(blk([row('One-time code', cancels, make('Make a code'))]));
    else if (left() <= 0) parts.push(blk([row('This code has run out', cancels, make('Make a code'))]));
    else {
      if (!tickOn) queueMicrotask(countdown); // back on the page: its code still counts down
      parts.push(blk([row('One-time code', null,
        [CopyButton({ onCopy: () => p.copy(invite.code), size: 'sm', attrs: { 'data-k': 'mn-copy' }, label: 'Copy the code' }).el,
          btn('New code', (e) => newCode(e.currentTarget), '', { 'data-k': 'mn-new', title: 'Makes another code: this one stops working' })],
        { below: [h('span', { class: 'mncode mono' }, invite.code),
          h('span', { class: 'txt dim' }, 'works once · carries this machine\'s fingerprint, so the new machine can check it joins this one · ',
            h('b', { class: 'mnwarn', 'data-mn-left': '' }, mmss(left())), ' left · New code makes this one stop working')] })]));
      const line = `agentctl machines join <this machine's address>:${invite.port || '7341'} ${invite.code}`;
      parts.push(Terminal({ bar: 'On the new machine', lines: [prompt(line)], foot: [CopyButton({ onCopy: () => p.copy(line), label: 'Copy the line' }).el] }).el);
      parts.push(h('p', { class: 'txt dim' }, 'Or open Machines there, choose Join a workspace, and type this machine\'s address and the code.'));
    }
    return [sec('Invite a machine', 'run it on the new machine, or type it in its Machines page', null, ...parts),
      sec('Machines', null, null, rows(true))];
  }

  // ---- Join a workspace: checked as you type ----

  function clearCheck() {
    clearTimeout(checkTimer);
    join.check = null;
    join.error = '';
    fillCheck();
  }

  function scheduleCheck() {
    clearCheck();
    if (!join.address || !join.code) return;
    const want = `${join.address}|${join.code}`;
    checkTimer = setTimeout(async () => {
      join.check = { state: 'checking' };
      fillCheck();
      try {
        const r = await commands.machinesCheck(join.address, join.code);
        if (`${join.address}|${join.code}` !== want) return; // typed on since
        join.check = { state: 'ok', name: r.name, fingerprint: r.fingerprint };
      } catch (e) {
        if (`${join.address}|${join.code}` !== want) return;
        join.check = { state: 'bad', error: e.message };
      }
      fillCheck();
    }, CHECK_AFTER);
  }

  // fillCheck: the check's row and Join, in place (the fields keep their focus).
  function fillCheck() {
    const c = join.check;
    if (joinBtn) joinBtn.disabled = c?.state !== 'ok' || !!join.joined;
    if (!checkRow) return;
    let next;
    if (join.joined) next = row(`Joined ${join.joined.name}`, `${fpShort(join.check?.fingerprint)} · this machine and ${join.joined.name} now see each other's agents`, Chip({ text: 'Joined', cls: 'ok mnst', icon: 'dot' }).el);
    else if (!c) next = row('Fingerprint', 'Type the address and the code: the other machine is checked against the code before you join.', null, { cls: 'mncheck' });
    else if (c.state === 'checking') next = row('Fingerprint', 'Checking…', Chip({ text: 'Checking', cls: 'mnst' }).el);
    else if (c.state === 'ok') next = row(`Fingerprint matches ${c.name}`, `${fpShort(c.fingerprint)} · checked against the code, so no one in the middle can pose as it`, Chip({ text: 'Checked', cls: 'ok mnst', icon: 'dot' }).el);
    else next = row('Not checked', c.error, Chip({ text: 'Not checked', cls: 'bad mnst' }).el, { cls: 'err' });
    next.setAttribute('data-k', 'mn-check');
    checkRow.replaceWith(next);
    checkRow = next;
  }

  async function doJoin(b) {
    join.error = '';
    b.disabled = true;
    try {
      join.joined = await commands.machinesJoin(join.address, join.code);
      p.toast(`Joined ${join.joined.name}`);
      await p.reload();
    } catch (e) {
      join.error = e.message;
      if (e.status !== 401) p.toast(`Not joined: ${e.message}`, true);
    }
    p.redraw(true);
  }

  function joinPart() {
    const termLine = h('span', {}, '');
    const line = () => `agentctl machines join ${join.address || '<address>'} ${join.code || '<code>'}`;
    termLine.textContent = line();
    const input = (id, label, key, ph) => h('div', { class: 'field' }, h('label', { for: id }, label),
      h('input', { id, type: 'text', autocomplete: 'off', spellcheck: 'false', value: join[key], placeholder: ph, 'data-k': id, readonly: join.joined ? true : null,
        oninput: (e) => { join[key] = e.currentTarget.value.trim(); termLine.textContent = line(); scheduleCheck(); } }));
    checkRow = h('div', {});
    joinBtn = btn('Join', (e) => doJoin(e.currentTarget), 'p', { 'data-k': 'mn-join' });
    const form = blk([
      h('div', { class: 'fields mnfields' }, input('mn-ja', 'Machine', 'address', 'home-1.local:7341'), input('mn-jc', 'Code from Invite a machine', 'code', 'ABCDE-FGHIJ-…')),
      checkRow,
      row('After joining', 'Both decks become one. Each machine sees every agent and can act on it, and each keeps running its own agents.', null),
      join.error ? h('p', { class: 'sub err', role: 'alert' }, join.error) : null,
      h('div', { class: 'actions mnacts' }, join.joined ? link('See the machines', '#machines', 'p') : [joinBtn, link('Cancel', '#machines', '', { 'data-k': 'mn-cancel' })]),
    ], 'mnform');
    queueMicrotask(fillCheck);
    return [sec('Join a workspace', `${thisLabel()} joins a machine you already use`, null, form),
      Terminal({ bar: 'The same from the terminal', lines: [h('div', {}, h('span', { class: 'p' }, '$ '), termLine)] }).el];
  }

  function build() {
    const out = [PageHead({ eyebrow: 'Machines', title: 'One deck,', em: 'every machine.' }).el];
    if (!p.machines?.enabled) {
      out.push(sec('In this workspace', null, null, blk([row('This machine can\'t be in a workspace',
        'Other machines reach this one over the network, and its network listener is off. Turn it on in Network, then come back.',
        link('Network', '#network', 'p'))])));
      return out;
    }
    if (p.arg === 'invite') return out.concat(invitePart());
    if (p.arg === 'join') return out.concat(joinPart());
    return out.concat(list());
  }

  function update(props) {
    p = props;
    if (p.arg !== 'invite') { inviteError = ''; stopTick(); } // the code stays while it is good
    swap(el, build, props.force);
  }

  // leave: the page closed: its forms go; its code stays while it is good
  // (making another would cancel it).
  function leave() {
    stopTick();
    clearTimeout(checkTimer);
    inviteError = '';
    join = { address: join.joined ? '' : join.address, code: '', check: null, error: '', joined: null };
    vp = { form: '', problem: '' };
    checkRow = null; joinBtn = null;
    clearTimeout(armedTimer); armed = ''; removeErr.clear(); // a removal under way still finishes
  }

  // editing: something is typed in Join a workspace (the page's timer leaves it alone).
  const editing = () => vp.form || (p.arg === 'join' && !!(join.address || join.code) && !join.joined);

  return { el, update, leave, editing };
}
