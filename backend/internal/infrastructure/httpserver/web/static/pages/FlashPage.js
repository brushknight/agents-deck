// FlashPage: a firmware install or update as it runs (#flash/<job>): over
// USB (the stages, the bytes written, time left) or over Wi-Fi (the stages
// the board reports), then done or what went wrong.
//
// It draws into the new-board section's body (el, in settings.html);
// heading is the section's title and steps its SetupSteps (shown when the
// flash started from setting up a board). The page (pages/app.js) passes
// what it read and the commands:
//   jobId       the job (the address's argument)
//   jobs        every job the page knows, by id
//   devices     GET /admin/v1/devices
//   nb          the new-board flow, or null (the board's name, its chip)
//   cancelJob(id, button)   stops the job, or stops following it
//   retry(job, button)      installs the same again (a failed USB install)
//   force       redraw even while you type in it
// update(props) draws it with new ones.

import { h, swap } from '../atoms/dom.js';
import { Button } from '../atoms/Button.js';
import { Note } from '../atoms/Note.js';
import { ErrorBox } from '../molecules/ErrorBox.js';
import { BootHelp } from '../molecules/BootHelp.js';
import { mb } from '../rules/formats.js';

const btn = (text, onClick, cls = '', attrs = {}) => Button({ text, onClick, cls, attrs }).el;
const link = (text, href, cls = '', attrs = {}) => Button({ text, href, cls, attrs }).el;
const note = (text, cls = '') => Note({ text, cls }).el;
const errorBox = (message, onRetry) => ErrorBox({ message, onRetry }).el;

const STAGE_ORDER = ['download', 'connect', 'erase', 'write', 'verify', 'reset'];

// otaSteps: the stages a board reports while it updates over Wi-Fi.
const OTA_STEPS = ['offered', 'downloading', 'verifying', 'restarting', 'done'];
function otaSteps(j) {
  const at = OTA_STEPS.indexOf(j.stage);
  const text = {
    offered: 'Offered to the board', downloading: 'The board downloads it', verifying: 'The board checks it',
    restarting: 'The board restarts into it', done: `Back online with ${j.version}`,
  };
  const list = h('ol', { class: 'list', 'aria-label': 'Steps' });
  OTA_STEPS.forEach((k, i) => {
    let st = 'todo';
    if (j.state === 'done' || i < at) st = 'done';
    else if (i === at && j.state === 'running') st = 'cur';
    else if (i === at) st = 'bad';
    list.append(h('li', { class: st === 'done' ? '' : st }, h('i', { 'aria-hidden': 'true' }), text[k],
      k === 'downloading' && (st === 'cur' || st === 'bad') && j.stage === 'downloading' ? h('span', {}, `${Math.max(0, Math.round((j.percent - 5) * 100 / 80))}%`) : null,
      st === 'cur' ? h('span', { class: 'sr' }, '(now)') : null));
  });
  return list;
}

function progressBlock(j, what, foot) {
  const bar = h('div', {});
  bar.style.width = `${j.percent}%`;
  return h('div', { class: 'blk pad progress' },
    h('div', { class: 'big' }, h('div', { class: 'pct' }, `${j.percent}%`), h('div', { class: 'what' }, what)),
    h('div', { class: 'bar', role: 'progressbar', 'aria-label': j.message || 'Installing firmware', 'aria-valuenow': j.percent, 'aria-valuemin': '0', 'aria-valuemax': '100' }, bar),
    foot);
}

// doneBlock: the card that says it worked (its line is always there, even
// when the job sent no message: Card leaves an empty line out).
function doneBlock(text, acts) {
  return h('div', { class: 'rcard flat', role: 'status' }, h('div', { class: 'bd' }, h('span', { class: 'eyebrow acc2' }, 'Done'), h('span', { class: 'meta' }, text), h('div', { class: 'act' }, acts)));
}

export function FlashPage({ el, heading, steps }) {
  let p = {};
  const rates = {}; // job id -> { t, done }, for time left
  const stepsAt = (at, show) => steps.update({ at, show });

  const FLASH_STEPS = [
    { at: ['download'], todo: (j) => `Download firmware ${j.version || ''} from GitHub`, done: (j) => `Downloaded firmware ${j.version || ''}`, side: (j) => (j.steps?.[0]?.match(/\(([^)]+)\)/) || [])[1] || '' },
    { at: ['download'], todo: () => 'Check its signature and checksum', done: () => 'Checked its signature and checksum', side: () => 'ok' },
    { at: ['connect'], todo: () => 'Board answers in install mode', done: () => 'Board answered in install mode', side: (j) => j.chip || p.nb?.identity?.chip || '' },
    { at: ['erase', 'write'], todo: () => 'Write', done: () => 'Written', side: () => '' },
    { at: ['verify'], todo: () => 'Verify what was written', done: () => 'Verified what was written', side: () => '' },
    { at: ['reset'], todo: () => 'Restart and pair', done: () => 'Restarted', side: () => '' },
  ];

  function timeLeft(j) {
    if (j.stage !== 'write' || !j.total || !j.done) { delete rates[j.id]; return ''; }
    const now = Date.now();
    const r = rates[j.id];
    if (!r) { rates[j.id] = { t: now, done: j.done }; return ''; }
    const rate = (j.done - r.done) / ((now - r.t) / 1000);
    if (!(rate > 0)) return '';
    const s = Math.round((j.total - j.done) / rate);
    return s < 60 ? ` · about ${Math.max(5, Math.round(s / 5) * 5)} seconds left` : ` · about ${Math.round(s / 60)} minutes left`;
  }

  function build() {
    const j = p.jobs[p.jobId];
    if (!j) {
      stepsAt(0, false);
      return [h('p', { class: 'note' }, 'Loading…')];
    }
    const dev = (p.devices?.devices || []).find((d) => d.id === j.device);
    const fromSetup = p.nb && p.nb.job === j.id;
    const known = [...(p.nb?.identity?.candidates || []), ...(p.nb?.identity?.local || [])];
    const boardName = known.find((b) => b.board === j.board)?.name || dev?.model || j.board || 'the board';
    heading.textContent = j.file ? `${j.state === 'done' ? 'Installed' : 'Installing'} ${j.file} on ${dev?.name || j.device || boardName}`
      : j.kind === 'board-update' ? `${j.state === 'done' ? 'Updated' : 'Updating'} ${dev?.name || j.device}` : `${j.state === 'done' ? 'Installed on' : 'Installing on'} ${boardName}`;
    const ended = j.state !== 'running';
    stepsAt(ended && j.state === 'done' ? 4 : 3, fromSetup);
    const out = [];
    const backBtn = (cls = '') => link(dev ? `Back to ${dev.name}` : 'Back to Boards', dev ? `#board/${encodeURIComponent(dev.id)}` : '#boards', cls);
    if (!j.port && j.kind === 'board-update') { // over the air: the board downloads it itself
      if (!ended) {
        out.push(progressBlock(j, `over Wi-Fi · ${j.file ? `${j.file} as ` : ''}${j.version}`, [
          h('div', { class: 'txt', role: 'status' }, j.message),
          note('The board keeps showing your agents while it downloads. If the new firmware doesn\'t reach the deck, it goes back to the old one by itself.')]));
        out.push(otaSteps(j));
        out.push(h('div', { class: 'actions' }, btn('Stop following', (e) => p.cancelJob(j.id, e.currentTarget))));
      } else if (j.state === 'done') {
        out.push(otaSteps(j));
        out.push(doneBlock(j.message, [backBtn('p')]));
      } else {
        out.push(otaSteps(j));
        out.push(errorBox(j.state === 'cancelled' ? 'Stopped following the board. It may still finish the update by itself.' : j.error));
        out.push(backBtn());
      }
      return out;
    }
    const words = { download: 'downloading', connect: 'waiting for the board', erase: 'erasing', write: 'writing', verify: 'checking', reset: 'restarting' }[j.stage] || j.stage || '';
    // "writing 0.4 of 1.8 MB": the stage, then how far into it (the big
    // number is the whole job, download and checks included).
    const size = j.total && j.done && (j.stage === 'write' || j.stage === 'verify') ? ` ${mb(j.done)} of ${mb(j.total)} MB` : '';
    if (!ended) out.push(progressBlock(j, `${words}${size}${timeLeft(j)}`, h('div', { class: 'txt' }, 'Keep the cable plugged in. The board\'s screen stays dark until it restarts.')));
    const cur = STAGE_ORDER.indexOf(j.stage);
    const list = h('ol', { class: 'list', 'aria-label': 'Steps' });
    // A file picked on this computer, or a build made on it: no download and
    // no signature to check.
    const pre = j.file || j.source === 'local' ? 1 : 2;
    const stepList = j.file ? [{ at: ['download'], todo: () => `Use ${j.file}`, done: () => `Used ${j.file}`, side: () => 'not checked against a release' }, ...FLASH_STEPS.slice(2)]
      : j.source === 'local' ? [{ at: ['download'], todo: () => `Use ${j.version}, built on this computer`, done: () => `Used ${j.version}, built on this computer`, side: () => 'checked against its manifest' }, ...FLASH_STEPS.slice(2)]
        : FLASH_STEPS;
    stepList.forEach((s, i) => {
      const at = Math.min(...s.at.map((x) => STAGE_ORDER.indexOf(x)));
      const last = Math.max(...s.at.map((x) => STAGE_ORDER.indexOf(x)));
      let state = 'todo';
      if (j.state === 'done' || cur > last || (i < pre && cur > 0)) state = 'done';
      else if (cur >= at && cur <= last && !ended) state = 'cur';
      const text = state === 'done' ? s.done(j) : s.todo(j);
      list.append(h('li', { class: state === 'done' ? '' : state }, h('i', { 'aria-hidden': 'true' }), text,
        state === 'done' ? h('span', {}, s.side(j)) : null,
        state === 'cur' ? h('span', { class: 'sr' }, '(now)') : null));
    });
    out.push(list);
    if (j.state === 'done') {
      const b = known.find((x) => x.board === j.board);
      out.push(doneBlock(j.file ? `${dev?.name || j.device || (j.board ? boardName : 'The board')} restarts into ${j.file}, pairs and shows your agents in a few seconds.` : `${boardName} runs agents deck ${j.version || ''}. It restarts, pairs and shows your agents in a few seconds.`, [
        b && b.wifi ? link('Give it Wi-Fi', '#network') : null,
        link('Back to Boards', '#boards', 'p')]));
    } else if (ended) {
      out.push(errorBox(j.state === 'cancelled' ? j.message : `It didn't work: ${j.error}`));
      out.push(BootHelp({ actions: [
        link('Back to Boards', '#boards'),
        j.port && j.kind === 'flash' && !j.file ? btn('Try again', (e) => p.retry(j, e.currentTarget), 'p') : null,
      ] }).el);
    } else {
      out.push(BootHelp({ actions: [btn('Stop', (e) => p.cancelJob(j.id, e.currentTarget), '', { 'data-k': 'flash-stop' })] }).el);
    }
    return out;
  }

  function update(props) {
    p = props;
    swap(el, build, props.force);
  }
  return { el, update };
}
