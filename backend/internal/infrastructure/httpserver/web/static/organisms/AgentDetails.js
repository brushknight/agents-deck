// AgentDetails: one agent, everything you see of it and can do with it.
// Narrow in the sidebar beside Home and over the map; wide on its own page
// (#agent/<id>): the same blocks in two columns, with a More group for what
// only the page has (Restart, Continue on another account, Telegram here,
// Stop).
//
// The head: its critter or pet, tool · account · branch, the pet's level;
// the name in serif with its state; what it is on. Then the question and
// its answers, or what it does now and the last prompt (its last answer once
// it has finished); the queue and the prompt box; the numbers; Focus,
// Interrupt; and the keys.
//
// props (each update gets them all again):
//   agent       the agent from /v1/state
//   wide        the page (true) or the sidebar (false); fixed per instance
//   accounts    the Claude accounts ([{ name }]), for Continue on
//   queue       { items, error }: its queued prompts, read by the page
//   held, machine   the CPU guard holds the queue; "Mac" or "computer"
//   limits, outUntil   its account's usage, and when it can run again
//   panel       Panel view is open: a square Back first in the actions
//   hatching, born   an egg bursting, a pet popping in
//   sent        the answer on its way to the question shown ({ key,
//               status: 'sending' or 'sent' }, or none): the page keeps
//               them, so a redraw, or the other view of the agent, keeps it
//   onSending(promptId, sent)   tells the page an answer is on its way
//               (sent), or that it failed (null)
//   telegram    the Telegram here block (wide), drawn by the page
//   restart     the restart asked on the page ({ state: 'restarting' or
//               'done', text, bad }, or none): the page keeps it, since the
//               details draw anew as the agent ends and starts again
//   fullHref    the agent's page (narrow)
//   away        the service's word for a machine out of reach: another
//               machine's agent (agent.machineTag) says where it runs on its
//               top line, and its tag says so while its machine can't be
//               reached; its terminal is there
//   cmd         what it can do: focus, resume, interrupt, answer(promptId,
//               key), prompt(body), cancelQueued(item), releaseQueue(),
//               handoff(account), dismiss(), restart(force), hat(body),
//               openPet(), close();
//               releaseQueue resolves once asked
// Returns { el, update(props), answer(key), focus(), focusPet() }: answer
// presses an answer by its key (1 to 9 on the keyboard) and says whether the
// agent asks (so the key is taken); focus moves the focus to the agent's
// name, focusPet to its pet's button.

import { h, put, svgNode } from '../atoms/dom.js';
import { icon } from '../atoms/icon.js';
import { setSprite, setPet } from '../atoms/sprite.js';
import { acctSwatch } from '../atoms/swatch.js';
import { TwoStepButton } from '../atoms/TwoStepButton.js';
import { PromptBox } from '../molecules/PromptBox.js';
import { QueueList } from '../molecules/QueueList.js';
import { AgentNumbers } from '../molecules/AgentNumbers.js';
import { HatPicker } from './HatPicker.js';
import { TOOL_NAMES, agentName, askOf, askLabel, lastShown, codexThread, watched, inApp, openLabel, restartOf } from '../rules/agent.js';
import { plural, cap, verb, subsOnly } from '../rules/words.js';
import { rel, ageMin } from '../rules/clock.js';
import { fmtN } from '../rules/formats.js';
import { poseOf } from '../rules/look.js';
import { STAGE_NAMES, MAX_HEARTS } from '../rules/levels.js';
import { heartSVG } from '../art/hearts.js';
import { MachineLetter } from '../atoms/MachineLetter.js';
import { remoteOf, awayOf } from '../rules/machines.js';

// note: one line under the actions that says what happened.
function say(note, text, bad) { note.textContent = text; note.classList.toggle('err', !!bad); }

// What makes it draw its blocks again rather than refill them.
const keyOf = (p) => `${p.agent.id}|${p.agent.status}|${p.agent.waiting?.id || ''}|${p.agent.resumable ? 'r' : ''}|${p.agent.account?.name || ''}|${(p.accounts || []).map((x) => x.name).join(',')}`;

export function AgentDetails(props) {
  const wide = !!props.wide;
  const el = h('div', { class: wide ? 'abbody wide' : 'abbody' });
  const self = {
    el, answer: () => false, update,
    focus: () => el.querySelector('.abname')?.focus({ preventScroll: true }),
    focusPet: () => el.querySelector('[data-k="bar-pet"]')?.focus({ preventScroll: true }),
  };
  let key = '', fill = null;
  function update(p) {
    const k = keyOf(p);
    if (k !== key) {
      const hadFocus = el.contains(document.activeElement) && document.activeElement.tagName !== 'INPUT';
      key = k;
      fill = build(p, el, self);
      if (hadFocus) self.focus();
    }
    fill(p);
  }
  update(props);
  return self;
}

function build(p, body, self) {
  const a = p.agent;
  const wide = !!p.wide;
  const cmd = p.cmd;
  // The answer on its way (p.sent): kept by the page, mirrored here.
  let sent = p.sent || null;
  const label = (text, more) => h('span', { class: 'ablbl' }, text, more ? h('span', { class: 'dimx' }, ` · ${more}`) : null);
  const note = h('p', { class: 'abnote', role: 'status', 'aria-live': 'polite' });
  let restartBtn = null, restartSaid = ''; // Restart (wide), and what its note said last
  const external = codexThread(a);
  const typable = !external && (!a.external || inApp(a));
  // a button that runs a command and says how it went
  const act = (text, run, cls = '') => h('button', { type: 'button', class: `btn sm ${cls}`.trim(), onclick: async (e) => {
    const b = e.currentTarget;
    b.disabled = true;
    say(note, `${text}: sending…`);
    try { await run(); say(note, `${text}: sent`); } catch (ex) { say(note, `${text} didn't work: ${ex.message}`, true); }
    if (b.isConnected) b.disabled = false;
  } }, text);

  // head
  const spr = h('span', { class: 'spr c dk' });
  // On the page the critter is a button: it opens the hat picker.
  const hatHolder = h('div', { hidden: true });
  const hatBtn = wide ? h('button', { type: 'button', class: 'abpet abcrit', 'aria-label': `Change the hat of ${agentName(a)}`, title: 'Change its hat', 'aria-expanded': 'false', disabled: !a.cwd, 'data-k': 'hat' }, spr) : null;
  const closeHats = () => { hatBtn?.setAttribute('aria-expanded', 'false'); hatHolder.replaceChildren(); hatHolder.hidden = true; };
  hatBtn?.addEventListener('click', () => {
    if (hatBtn.getAttribute('aria-expanded') === 'true') { closeHats(); return; }
    hatBtn.setAttribute('aria-expanded', 'true');
    hatHolder.hidden = false;
    hatHolder.replaceChildren(HatPicker({ agent: self.agent || a, onPick: cmd.hat, onDone: closeHats }).el);
  });
  // With pets on, its pet takes the corner, on a black square: a click opens
  // the pet's view. Beside it two lines (tool · branch; the pet's name, stage
  // and level), and under them a slim bar to its next level.
  const petSpr = h('span', { class: 'spr pet' });
  const petBtn = h('button', { type: 'button', class: 'abpet', hidden: true, 'aria-label': 'Its pet', title: 'Its pet', 'data-k': 'bar-pet', onclick: () => cmd.openPet() }, petSpr);
  const meta = h('span', { class: 'abmeta' });
  const petLine = h('span', { class: 'abpetln', hidden: true });
  const petHearts = h('span', { class: 'abhearts', hidden: true }); // its hearts, as on the menu bar app's agent page
  const progFill = h('i', {});
  const progTxt = h('span', { class: 'abptx' });
  const prog = h('div', { class: 'abprog', hidden: true }, h('span', { class: 'abpbar', 'aria-hidden': 'true' }, progFill), progTxt);
  const tag = h('span', { class: 'abtag' });
  const sum = h('span', { class: 'absum' });
  const head = [
    h('div', { class: 'abtop' }, h('span', { class: 'abpic' }, hatBtn || spr, petBtn), h('div', { class: 'abhd' }, meta, h('div', { class: 'abpetrow' }, petLine, petHearts), prog),
      wide ? null : h('button', { type: 'button', class: 'abx', 'aria-label': 'Close (Esc)', title: 'Close · Esc', 'data-k': 'bar-close', onclick: () => cmd.close() }, icon('x', 16, 2.2))),
    wide ? hatHolder : null,
    h('div', { class: 'abnmrow' }, h(wide ? 'h1' : 'h2', { class: 'serif abname', tabindex: '-1', title: agentName(a) }, agentName(a)), tag),
    sum,
  ];

  // the queue, one line each
  const queue = QueueList({ onCancel: cmd.cancelQueued, onRelease: cmd.releaseQueue, onNote: (text, bad) => say(note, text, bad) });
  let queueErr = '';

  // middle: the question, or what it does
  let mid = [];
  let low = null; // the prompt box: at the bottom, over the numbers
  let liveUpd = () => {};
  self.answer = () => false;
  if (a.status === 'waiting' && a.waiting) {
    const w = a.waiting;
    const mark = (s) => { sent = s; p.onSending(w.id, s); };
    const isQ = w.kind === 'question';
    const opts = [];
    const lock = (on) => opts.forEach((o) => { o.disabled = on; });
    const answer = async (k) => {
      if (sent) return;
      mark({ key: k, status: 'sending' });
      lock(true);
      say(note, `Sending ${k}…`);
      try { await cmd.answer(w.id, k); mark({ key: k, status: 'sent' }); say(note, `Sent ${k}. Waiting for the agent…`); } catch (ex) {
        mark(null); lock(false);
        say(note, ex.status === 409 ? 'The question changed: showing the latest.' : `Not sent: ${ex.message}`, true);
      }
    };
    const list = h('div', { class: 'abopts', role: 'group', 'aria-label': 'Answers' });
    for (const o of w.options || []) {
      const i = o.label.indexOf(' — ');
      const [t, sub] = i > 0 ? [o.label.slice(0, i), o.label.slice(i + 3)] : [o.label, ''];
      const b = h('button', { type: 'button', class: `abopt${o.primary ? ' p' : ''}`, 'aria-keyshortcuts': o.key, 'data-k': `bar-opt-${o.key}`, onclick: () => answer(o.key) },
        h('span', { class: 'k' }, o.key), h('span', {}, t, sub ? h('span', { class: 'h2' }, ` · ${sub}`) : null), o.selected ? h('span', { class: 'h' }, 'ticked') : null);
      opts.push(b); list.append(b);
    }
    if (sent) { lock(true); say(note, sent.status === 'sent' ? `Sent ${sent.key}. Waiting for the agent…` : `Sending ${sent.key}…`); }
    self.answer = (k) => { if ((w.options || []).some((o) => o.key === k)) answer(k); return true; };
    const free = w.kind === 'input' || !(w.options || []).length;
    // Your own answer: the deck presses Esc on the question, then types the
    // text in as the next prompt (POST /prompt with interrupt). Agents in
    // another app's terminal can't be typed into, so they don't get the field.
    const own = typable ? PromptBox({ placeholder: free ? 'What should it do?' : w.kind === 'permission' ? 'Tell it what to do instead' : 'Type your own answer', go: 'Send', id: `bar-in-${a.id}`, onSend: async (text, input) => {
      if (sent) return;
      mark({ key: 'your answer', status: 'sending' }); lock(true);
      say(note, 'Sending your answer…');
      try { await cmd.prompt({ text, interrupt: true }); mark({ key: 'your answer', status: 'sent' }); input.value = ''; say(note, 'Sent your answer. Waiting for the agent…'); } catch (ex) {
        mark(null); lock(false); say(note, `Not sent: ${ex.message}`, true);
      }
    } }).el : null;
    const ctxLine = [w.title && !isQ ? cap(w.title) : '', w.context && !isQ ? w.context : ''].filter(Boolean).join(' · ');
    mid = [label(askLabel(w)), h('b', { class: 'abqn' }, isQ ? w.title : askOf(a).q),
      !isQ && w.detail ? h('pre', { class: 'abcmd' }, h('span', { class: 'pr' }, '$ '), w.detail) : null,
      ctxLine ? h('span', { class: 'abctxl' }, ctxLine) : null,
      isQ && w.detail ? h('p', { class: 'ablast' }, w.detail) : null,
      free ? null : list, own,
      free && !own ? h('p', { class: 'abctxl' }, 'It wants free text: answer it in its terminal.') : null];
  } else {
    const doingLbl = h('span', { class: 'ablbl' });
    const doing = h('pre', { class: 'abcmd' });
    const plain = h('p', { class: 'abplain' });
    const lastLbl = h('span', { class: 'ablbl' });
    const last = h('p', { class: 'ablast' });
    // A long prompt or answer shows 20 lines; "Show all" opens the rest.
    const more = h('button', { type: 'button', class: 'abu abmore', hidden: true, onclick: () => {
      const open = last.classList.toggle('open');
      more.textContent = open ? 'Show less' : 'Show all';
    } }, 'Show all');
    if (!external && a.status !== 'exited' && a.status !== 'error') {
      // Busy: queue it for when this turn ends (Enter); on the page, Stop
      // and send stops the turn and sends it now. Idle: it goes in at once,
      // after anything queued before it.
      const busyNow = a.status === 'running' || a.status === 'starting';
      const send = (mode) => async (text, input) => {
        say(note, 'Sending…');
        try {
          const r = await cmd.prompt({ text, mode });
          input.value = '';
          say(note, r?.status === 'queued' ? `Queued${r.position > 1 ? `, number ${r.position}` : ''}: it goes in when ${r.position > 1 ? 'the turns before it end' : 'this turn ends'}.` : 'Sent.');
        } catch (ex) { say(note, `Not sent: ${ex.message}`, true); }
      };
      const stopAndSend = wide && a.status === 'running' && (!a.external || inApp(a));
      low = PromptBox({ placeholder: busyNow ? 'Tell it what to do next (goes in when this turn ends)' : 'Tell it what to do next', go: busyNow ? 'Queue' : 'Send', dark: true, id: `bar-in-${a.id}`,
        onSend: send('queue'), now: stopAndSend ? { text: 'Stop and send', title: 'Stops this turn (Esc), then sends it', onSend: send('interrupt') } : null }).el;
    }
    mid = [doingLbl, doing, plain, lastLbl, last, more];
    liveUpd = (x) => {
      const subs = x.subagents || [];
      if (x.status === 'running') {
        doingLbl.replaceChildren(`Doing now · ${subsOnly(x) || verb(x.activity?.tool)}`, subs.length ? h('span', { class: 'dimx' }, ` · ${plural(subs.length, 'subagent')}`) : '');
        put(doing, h('div', {}, h('span', { class: 'pr' }, '$ '), x.activity?.detail || 'thinking…'),
          subs.slice(0, 4).map((sa) => h('div', { class: 'sub2' }, h('span', { class: 'pr' }, '↳ '), sa.title, sa.tool ? ` · ${verb(sa.tool)}` : '')));
        doing.hidden = false; plain.hidden = true;
      } else {
        doingLbl.textContent = x.status === 'error' ? 'Error' : 'Status';
        plain.textContent = x.status === 'error' ? (x.error?.message || 'unknown error')
          : x.status === 'idle' ? `Finished ${rel(x.statusSince)} ago${x.unseen ? ' · nobody has looked yet' : ''}`
            : x.status === 'starting' ? 'Starting…' : `Ended ${rel(x.statusSince)} ago${x.resumable ? ' · it can resume' : ''}`;
        doing.hidden = true; plain.hidden = false;
      }
      // Finished or ended: what it answered; else what it was asked.
      const ls = lastShown(x);
      const when = ls.at ? rel(ls.at) : '';
      lastLbl.replaceChildren(ls.label, when ? h('span', { class: 'dimx' }, ` · ${ageMin(ls.at) < 1 ? 'just now' : `${when} ago`}`) : '');
      if (last.textContent !== ls.text) {
        last.textContent = ls.text;
        requestAnimationFrame(() => { more.hidden = !last.classList.contains('open') && last.scrollHeight <= last.clientHeight + 2; });
      }
    };
  }

  // bottom: numbers, actions, keys
  const nums = AgentNumbers({ wide });
  const acts = h('div', { class: 'abacts' });
  // Panel view: a square Back first, as on the menu bar app's agent page
  const back = wide ? null : h('button', { type: 'button', class: 'btn sm sq', 'data-k': 'bar-back', 'aria-label': 'Back to the grid', title: 'Back to the grid · Esc', hidden: !p.panel, onclick: () => cmd.close() }, icon('back', 14, 2.2));
  if (back) acts.append(back);
  // Another machine's agent: its terminal is on that machine, not here.
  if (a.status !== 'exited' && remoteOf(a)) acts.append(h('button', { type: 'button', class: 'btn sm', disabled: true, title: `Its terminal is on ${a.machine}`, 'aria-label': `${openLabel(a)}: its terminal is on ${a.machine}` }, openLabel(a)));
  else if (a.status !== 'exited') acts.append(act(openLabel(a), cmd.focus));
  else if (a.resumable) acts.append(act('Resume', cmd.resume));
  if (a.status === 'running' && (!a.external || inApp(a))) acts.append(act('Interrupt', cmd.interrupt));
  if (!wide) acts.append(h('span', { class: 'sp' }), h('a', { class: 'abfull', href: p.fullHref, 'data-k': 'bar-full', title: 'The agent\'s whole page: Restart, handoff, Stop and more' }, 'Full page ↗'));
  const n = (a.waiting?.options || []).length;
  const answers = a.status === 'waiting' && n ? `1–${n} answers` : '';
  const hint = h('span', { class: 'abhint' }, (wide ? [answers, 'Esc goes back to the deck'] : [answers, 'Esc closes', '← → next agent']).filter(Boolean).join(' · '));

  if (wide) {
    // More: what only the page has. Restart (a Claude agent the deck
    // started), Continue on another account (a Claude agent with an account,
    // when there is another), Telegram here, and Stop / Remove / Hide.
    const row = (b, text) => h('div', { class: 'mrow' }, b, text ? h('span', { class: 'mt' }, text) : null);
    const moreRows = [];
    // Restart: one click while it is idle; while it works or asks, a second
    // click, and it restarts anyway (agentctl restart --force).
    const rs = restartOf(a);
    if (rs || p.restart?.state === 'restarting') {
      const busy = rs === 'busy';
      restartBtn = TwoStepButton({ label: 'Restart', confirm: busy ? 'Again: restart anyway' : '', run: () => cmd.restart(busy) });
      restartBtn.el.dataset.k = 'restart';
      moreRows.push(row(restartBtn.el, busy ? `${a.status === 'waiting' ? 'it asks you something' : 'it is working'}: click twice to restart it anyway, on the same conversation`
        : 'starts it again on the same conversation, so its connectors and tools load again'));
    }
    if (a.tool === 'claude' && a.account) {
      for (const acc of p.accounts || []) {
        if (acc.name === a.account.name) continue;
        moreRows.push(row(TwoStepButton({ label: `Continue on ${acc.name}`, confirm: a.external ? `Again: a copy starts in ${acc.name}` : `Again: stops it, resumes in ${acc.name}`, run: async () => {
          say(note, `Continue on ${acc.name}: sending…`);
          try { await cmd.handoff(acc.name); say(note, a.external ? `Started in ${acc.name} as a new agent. This terminal keeps running.` : `Continuing in ${acc.name}.`); } catch (ex) { say(note, `Didn't work: ${ex.message}`, true); }
        } }).el, a.external ? `a copy starts in ${acc.name}; this terminal keeps running` : `stops it, resumes in ${acc.name}`));
      }
    }
    if (p.telegram) moreRows.push(p.telegram);
    const quick = a.status === 'exited' || a.external;
    const rmLabel = external || inApp(a) ? 'Hide' : watched(a) ? 'Remove from deck' : a.status === 'exited' ? 'Remove' : 'Stop';
    moreRows.push(row(TwoStepButton({ label: rmLabel, confirm: quick ? '' : 'Click again to stop', cls: 'd', run: async () => {
      say(note, `${rmLabel}: sending…`);
      try { await cmd.dismiss(); say(note, `${rmLabel}: done`); } catch (ex) { say(note, `${rmLabel} didn't work: ${ex.message}`, true); }
    } }).el, quick ? (rmLabel === 'Hide' ? 'off the deck; it keeps running where it is' : 'off the deck') : 'click again to stop'));
    put(body, h('div', { class: 'wcol' }, head, mid, h('div', { class: 'abbottom' }, queue.el, low, acts, note, hint)),
      h('div', { class: 'wside' }, nums.el, h('section', { class: 'abmore2', 'aria-label': 'More' }, h('span', { class: 'ablbl' }, 'More'), moreRows)));
  } else {
    put(body, head, mid, h('div', { class: 'abbottom' }, queue.el, low, nums.el, acts, note, hint));
  }

  return (q) => {
    const x = q.agent;
    self.agent = x;
    sent = q.sent || null;
    spr.hidden = !!x.pet;
    if (hatBtn) { hatBtn.hidden = !!x.pet; if (x.pet) closeHats(); }
    petBtn.hidden = petLine.hidden = prog.hidden = !x.pet;
    if (!x.pet) petHearts.hidden = true;
    if (back) back.hidden = !q.panel;
    if (x.pet) {
      const pt = x.pet;
      setPet(petSpr, x, { bubble: false, hatching: q.hatching, born: q.born });
      petLine.textContent = pt.stage === 'egg' ? `Egg · ${pt.ready ? 'ready to hatch' : 'level 0'}` : `${STAGE_NAMES[pt.stage] || pt.stage} · Lv ${pt.level}`;
      const hs = `${pt.hearts || 0}`;
      petHearts.hidden = pt.stage === 'egg';
      if (petHearts.dataset.n !== hs) {
        petHearts.dataset.n = hs;
        petHearts.replaceChildren(...Array.from({ length: MAX_HEARTS }, (_, i) => svgNode(heartSVG(i < (pt.hearts || 0), true))));
        petHearts.title = `${pt.hearts || 0} of ${MAX_HEARTS} hearts`;
        petHearts.setAttribute('aria-label', petHearts.title);
      }
      const from = pt.stage === 'egg' ? 0 : (pt.levelFrom || 0);
      const pct = Math.max(0, Math.min(100, ((pt.ate - from) / Math.max(1, pt.nextAt - from)) * 100));
      progFill.style.width = `${pct.toFixed(1)}%`;
      const left = fmtN(Math.max(0, pt.nextAt - pt.ate));
      progTxt.textContent = pt.stage !== 'egg' ? `${left} to Lv ${pt.level + 1}` : pt.ready ? 'hatching' : `${left} tokens to hatch`;
      petBtn.title = pt.stage !== 'egg' ? `${agentName(x)}'s pet: open` : `${agentName(x)}'s egg: open`;
      petBtn.setAttribute('aria-label', petBtn.title);
    } else setSprite(spr, poseOf(x), x.tool, x.hat, { bubble: false });
    const remote = remoteOf(x);
    const gone = remote && awayOf(x); // grey from the agent alone; the word is text only
    put(meta, remote ? [MachineLetter({ name: x.machine, color: x.machineColor || 0, off: gone, size: 'sm' }).el, ` ${x.machine} · `] : null,
      TOOL_NAMES[x.tool] || x.tool || '', x.account ? [' · ', acctSwatch(x.account), x.account.name] : null,
      x.branch ? h('span', { class: 'dimx' }, ` · ${x.branch}`) : null);
    const since = rel(x.statusSince);
    const st = { running: 'working', waiting: 'needs you', error: 'error', idle: x.unseen ? 'hungry' : 'idle', starting: 'starting', exited: 'ended' }[x.status] || x.status;
    // Its machine out of reach: the away word stands for the status (what it
    // asks is still below); the machine's name is on the line above.
    tag.textContent = `${gone && q.away ? q.away : st}${since ? ` · ${since}` : ''}`;
    tag.className = `abtag${!gone && (['running', 'waiting', 'error'].includes(x.status) || x.unseen) ? '' : ' off'}`;
    const s2 = x.aiTitle && x.aiTitle !== agentName(x) ? x.aiTitle : '';
    sum.textContent = s2;
    sum.hidden = !s2;
    liveUpd(x);
    queue.update({ items: q.queue?.items || [], held: q.held, machine: q.machine });
    if (restartBtn) restartBtn.el.disabled = q.restart?.state === 'restarting' || restartOf(x) === 'wait' || !restartOf(x);
    if (q.restart && q.restart.text !== restartSaid) { restartSaid = q.restart.text; say(note, q.restart.text, q.restart.bad); }
    if ((q.queue?.error || '') !== queueErr) { queueErr = q.queue?.error || ''; if (queueErr) say(note, queueErr, true); }
    nums.update({ agent: x, limits: q.limits, outUntil: q.outUntil, canMove: x.tool === 'claude' && (q.accounts || []).length > 1 });
  };
}
