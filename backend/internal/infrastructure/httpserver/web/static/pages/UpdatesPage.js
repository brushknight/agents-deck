// UpdatesPage: agents deck's own updates (out, installing, didn't install),
// how it checks, and the boards' firmware.
//
// It draws into its section's body (el, in settings.html). The page
// (pages/app.js) passes what it read and the commands:
//   update      GET /admin/v1/update
//   job         the app's update job, or null
//   later       the version you put off with Later
//   devices     GET /admin/v1/devices
//   jobs        every job the page knows, by id
//   onInstall(button)          installs the update and restarts
//   onLater()                  hides this version until the next
//   onMode(mode)               how it checks (notify, auto, off)
//   onCheck(button)            checks now
//   onUpdateDevice(d, button)  updates a board's firmware
//   force       redraw even while you type in it
// update(props) draws it with new ones.

import { h, swap } from '../atoms/dom.js';
import { ico } from '../atoms/icon.js';
import { Button } from '../atoms/Button.js';
import { Chip } from '../atoms/Chip.js';
import { PageHead } from '../atoms/PageHead.js';
import { BoardScreen, thumb } from '../atoms/BoardScreen.js';
import { ChoiceGroup } from '../molecules/ChoiceGroup.js';
import { SettingRow } from '../molecules/SettingRow.js';
import { Section } from '../molecules/Section.js';
import { Block } from '../molecules/Block.js';
import { Terminal, prompt } from '../molecules/Terminal.js';
import { JobProgress } from '../molecules/JobProgress.js';
import { UpdateCard } from '../organisms/UpdateCard.js';
import { appUpdate } from '../rules/updates.js';
import { devBoard } from '../rules/boards.js';
import { ago } from '../rules/time.js';
import { say } from '../rules/formats.js';

const head = (title, em) => PageHead({ eyebrow: 'Updates', title, em }).el;
const row = (title, meta, right, opts) => SettingRow({ title, meta, right, ...opts }).el;
const blk = (...rows) => Block({ rows }).el;
const btn = (text, onClick, cls = '', attrs = {}) => Button({ text, onClick, cls, attrs }).el;
const chip = (text, cls, icon) => Chip({ text, cls, icon }).el;
const devScreen = (d, size) => BoardScreen({ board: devBoard(d), size, off: !d.online, kind: d.kind }).el;

function appPart(p) {
  const { update: u, job } = p;
  const showUpd = appUpdate(u) && p.later !== u.version;
  let title;
  if (job && job.state === 'running') title = head(`Installing ${job.version || u.version}`, 'now.');
  else if (showUpd) title = head(`${u.version} is`, u.state === 'ready' ? 'ready.' : 'out.');
  else if (u.state === 'none') title = head('You have the', 'latest.');
  else title = head(`You have ${u.current}.`, null);
  const out = [title];
  if (job && job.state === 'running') {
    out.push(Block({ cls: 'pad', rows: [h('span', { class: 'eyebrow acc2' }, 'Installing'), h('span', { class: 'nm' }, `agents deck ${job.version || u.version}`),
      h('p', { class: 'txt', role: 'status' }, job.message || 'Replacing the app. It restarts by itself.'), chip('Installing', 'acc', 'dot')] }).el);
  } else if (showUpd) {
    out.push(UpdateCard({ update: u, onInstall: p.onInstall, onLater: p.onLater }).el);
  } else if (u.state === 'disabled') {
    out.push(blk(row('This copy doesn\'t update itself', u.message || 'Update it the way you installed it.', [u.page ? h('a', { class: 'btn sm', href: u.page, rel: 'noreferrer' }, 'Download page') : null], { name: true, pic: ico('board') })));
  } else if (u.state === 'none' && u.version) {
    out.push(blk(row(`${u.version} is the latest`, u.checked ? `Checked ${ago(u.checked)}.` : '', [chip('Up to date', 'ok st', 'dot')], { name: true, pic: ico('check') })));
  }
  if (job && job.state === 'failed') {
    out.push(Block({ cls: 'pad err', role: 'alert', rows: [h('span', { class: 'eyebrow acc2' }, 'Didn\'t install'), h('span', { class: 'nm' }, 'The update didn\'t install'),
      h('p', { class: 'txt' }, `${job.error}. Nothing changed.`), h('div', { class: 'actions' }, btn('Try again', (e) => p.onInstall(e.currentTarget), 'p'))] }).el);
  }
  if (u.error) {
    out.push(Terminal({ lines: [prompt('agentctl update'), h('div', { class: 'badc' }, `The last check didn't work: ${u.error}`)] }).el);
  }
  out.push(Section({
    title: 'How to update', meta: 'from GitHub, checked before use',
    content: [blk(row('The app and its service', u.checked ? `Last checked ${ago(u.checked)}.` : 'Not checked yet.', [
      ChoiceGroup({ label: 'Update mode', options: [{ value: 'notify', text: 'Tell me' }, { value: 'auto', text: 'Automatic' }, { value: 'off', text: 'Never check' }], current: u.mode, onChange: (v) => p.onMode(v) }).el,
      btn('Check now', (e) => p.onCheck(e.currentTarget), '', { 'data-k': 'check-now' }),
    ], { name: true, pic: ico('restart') }))],
  }).el);
  return out;
}

function firmwarePart(p) {
  const devs = p.devices?.devices || [];
  const withUpd = devs.filter((d) => d.update || d.job);
  const rows = withUpd.map((d) => {
    if (d.job) return row(h('a', { href: `#board/${encodeURIComponent(d.id)}` }, d.name), null, [], { name: true, pic: thumb(devScreen(d, 'xs')), below: JobProgress({ device: d, job: p.jobs[d.job] }).el });
    const how = { usb: 'over USB · about a minute', wifi: 'over Wi-Fi · about 2 minutes', unplugged: 'plug it in to update' }[d.update.how];
    const from = d.update.source === 'local' ? ' built on this computer' : '';
    const meta = `${d.firmware} → ${d.update.version}${from} · ${d.update.ready ? how : d.update.note || how}`;
    return row(h('a', { href: `#board/${encodeURIComponent(d.id)}` }, d.name), meta,
      d.update.ready ? [btn(from ? 'Install' : 'Update', (e) => p.onUpdateDevice(d, e.currentTarget), 'p')] : [!d.online ? chip('Offline', 'off st', 'offline') : null],
      { pic: thumb(devScreen(d, 'xs')), off: !d.online, name: true });
  });
  const latest = p.devices?.latest;
  const current = latest ? devs.filter((d) => d.kind === 'serial' && d.firmware === latest).length : 0;
  let foot = '';
  if (!devs.some((d) => d.kind === 'serial')) foot = 'No boards yet.';
  else if (!withUpd.length && latest) foot = `Every board is on ${latest}.`;
  else if (current) foot = `${current === 1 ? 'One board is' : `${say(current)} boards are`} already on ${latest}.`;
  if (!latest && p.devices?.catalogError) foot += ` Couldn't read the latest firmware list: ${p.devices.catalogError}`;
  return Section({ title: 'Board firmware', meta: 'boards never update by themselves', content: [rows.length ? blk(...rows) : null, foot ? h('span', { class: 'sub' }, foot) : null] }).el;
}

export function UpdatesPage({ el }) {
  function update(props) {
    swap(el, () => [...appPart(props), firmwarePart(props)], props.force);
  }
  return { el, update };
}
