// TroubleshootPage: whether the service runs and for how long, restarting
// it, a report to copy, the latest from its log, and where its files are.
//
// It draws into its section's body (el, in settings.html). The page
// (pages/app.js) passes what it read and the commands:
//   diag        GET /admin/v1/diagnostics
//   system      GET /admin/v1/system
//   connected   the service answers
//   showReport  the report is open
//   onToggleReport()   opens or closes the report
//   onCopyReport(text) copies the report (the page has the clipboard)
//   onRestart(button)  restarts the service
//   onOpenData(button) shows the data folder (and the log in it)
//   force       redraw even while you type in it
// update(props) draws it with new ones.

import { h, swap } from '../atoms/dom.js';
import { ico } from '../atoms/icon.js';
import { Button } from '../atoms/Button.js';
import { PageHead } from '../atoms/PageHead.js';
import { SettingRow } from '../molecules/SettingRow.js';
import { Section } from '../molecules/Section.js';
import { Block } from '../molecules/Block.js';
import { Terminal, prompt } from '../molecules/Terminal.js';
import { LogView } from '../molecules/LogView.js';

const row = (title, meta, right, opts) => SettingRow({ title, meta, right, ...opts }).el;
const btn = (text, onClick, cls = '', attrs = {}) => Button({ text, onClick, cls, attrs }).el;
const stat = (k, v, cls) => h('div', { class: 'stat' }, h('span', { class: 'kl' }, k), h('span', { class: `v ${cls || ''}`.trim() }, v));

function build(p) {
  const d = p.diag;
  const sys = p.system || {};
  const ok = p.connected;
  const out = [ok ? PageHead({ eyebrow: 'Troubleshoot', title: 'Running for', em: `${d.uptime}.` }).el : PageHead({ eyebrow: 'Troubleshoot', title: 'The service isn\'t', em: 'answering.' }).el];
  out.push(Block({
    cls: 'stats4',
    rows: [
      stat('Service', ok ? [h('span', { class: 'sq ok' }), 'running'] : [h('span', { class: 'sq' }), 'down']),
      stat('Up for', d.uptime), stat('Agents', String(d.agents)), stat('Boards online', `${d.boardsOnline} of ${d.boards}`),
    ],
  }).el);
  out.push(Block({
    rows: [
      row('Restart the service', `Running since ${new Date(d.started).toLocaleString()}. Agents keep running. Boards reconnect in seconds.`, [btn('Restart', (e) => p.onRestart(e.currentTarget))], { name: true, pic: ico('restart') }),
      row('Copy a report', 'Versions, system, board models. No names, folders or prompts.', [
        btn(p.showReport ? 'Hide it' : 'Show', () => p.onToggleReport(), '', { 'aria-expanded': p.showReport ? 'true' : 'false', 'aria-controls': 'report', 'data-k': 'show-report' }),
        btn('Copy report', () => p.onCopyReport(d.report), 'p'),
      ], { name: true, pic: ico('copy') }),
    ],
  }).el);
  if (p.showReport) out.push(h('pre', { class: 'report', id: 'report', tabindex: '0' }, d.report));
  const openData = (e) => p.onOpenData(e.currentTarget);
  const log = !d.log.length
    ? [Terminal({ lines: [prompt('tail agentctl.log'), h('div', { class: 'd' }, 'nothing yet')] }).el,
      h('p', { class: 'txt' }, 'Or the service writes it elsewhere: ', h('span', { class: 'mono' }, 'agentctl serve'), ' in a terminal prints it there.')]
    : [LogView({ lines: d.log }).el];
  out.push(Section({
    title: 'Latest from the log', meta: 'problems in red',
    tools: [h('button', { type: 'button', class: 'btn link small', onclick: openData }, 'Open the log folder →')],
    content: log,
  }).el);
  const inData = d.logFile && d.dataDir && d.logFile.startsWith(d.dataDir);
  out.push(Section({
    title: 'Where its files are',
    content: [
      Block({
        rows: [
          row('Data folder', d.dataDir, [btn('Show', openData, '', { 'aria-label': 'Show the data folder' })], { name: true, pic: ico('board') }),
          row('Log', d.logFile, inData ? [btn('Show', openData, '', { 'aria-label': 'Show the log' })] : [], { name: true, pic: ico('copy') }),
        ],
      }).el,
      sys.platform ? h('span', { class: 'sub' }, `agents deck ${sys.version} · ${sys.platform} · installed as ${sys.install}`) : null,
    ],
  }).el);
  return out;
}

export function TroubleshootPage({ el }) {
  function update(props) {
    swap(el, () => build(props), props.force);
  }
  return { el, update };
}
