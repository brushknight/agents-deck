// KitPage: every atom and molecule drawn once, with fixed props, outside any
// screen (the web's kit, like the Flutter kit golden). It opens only at
// #kit, never from the sidebar; the screenshot tests shoot it, so a change to
// a shared piece shows even when no page uses it the way the kit does.
//
// Times are fixed against the page's clock (minutes ago, hours ahead), so
// the words stay the same while the clock stands still. A new atom or
// molecule gets a place here.

import { h } from '../atoms/dom.js';
import { icon, ico, dot } from '../atoms/icon.js';
import { Button } from '../atoms/Button.js';
import { Chip } from '../atoms/Chip.js';
import { Switch } from '../atoms/Switch.js';
import { PageHead } from '../atoms/PageHead.js';
import { BoardScreen, thumb } from '../atoms/BoardScreen.js';
import { spriteNode, petNode, projectFace } from '../atoms/sprite.js';
import { acctSwatch } from '../atoms/swatch.js';
import { TwoStepButton } from '../atoms/TwoStepButton.js';
import { CopyButton } from '../atoms/CopyButton.js';
import { Select } from '../atoms/Select.js';
import { Note } from '../atoms/Note.js';
import { tgDat } from '../atoms/tgParts.js';
import { AgentNumbers } from '../molecules/AgentNumbers.js';
import { LimitRow } from '../molecules/LimitRow.js';
import { PromptBox } from '../molecules/PromptBox.js';
import { QueueList } from '../molecules/QueueList.js';
import { ChoiceGroup } from '../molecules/ChoiceGroup.js';
import { SettingRow } from '../molecules/SettingRow.js';
import { Section } from '../molecules/Section.js';
import { Block } from '../molecules/Block.js';
import { Terminal, prompt } from '../molecules/Terminal.js';
import { JobProgress } from '../molecules/JobProgress.js';
import { LogView } from '../molecules/LogView.js';
import { ErrorBox } from '../molecules/ErrorBox.js';
import { MenuButton } from '../molecules/MenuButton.js';
import { WifiForm } from '../molecules/WifiForm.js';
import { LinkDots } from '../molecules/LinkDots.js';
import { NeedsYouRow } from '../molecules/NeedsYouRow.js';
import { ReadyRow } from '../molecules/ReadyRow.js';
import { HAT_SHAPES, HAT_COLOR_NAMES } from '../art/hats.js';
import { STAGES } from '../rules/levels.js';

const ICONS = ['usb', 'wifi', 'bluetooth', 'offline', 'plus', 'x', 'check', 'copy', 'key', 'magic', 'lock', 'phone', 'panel', 'board',
  'back', 'restart', 'out', 'eye', 'reply', 'auto', 'power', 'gauge', 'send', 'link', 'down', 'user', 'shield', 'ban', 'warn', 'users'];
const POSES = ['idle', 'think', 'read', 'bash', 'web', 'plan', 'delegate', 'hungry', 'celebrate', 'run', 'wait', 'err', 'start', 'compact', 'exit'];

const MIN = 60 * 1000;
const at = (ms) => new Date(Date.now() + ms).toISOString();

// A cell: a label over what it shows.
const cell = (label, ...kids) => h('div', { class: 'kitcell' }, h('span', { class: 'kl' }, label), ...kids);
const group = (title, ...cells) => h('section', { class: 'kitgroup', 'aria-label': title }, h('h2', { class: 'kitttl' }, title), h('div', { class: 'kitgrid' }, ...cells));

function agent() {
  return {
    tool: 'claude',
    context: { used: 84000, window: 200000 },
    tokens: { input: 1200, output: 3400, cacheRead: 56000, cacheWrite: 7800 },
    costUsd: 1.23,
    turns: 12,
  };
}

function limits() {
  return {
    tool: 'claude',
    account: 'work',
    asOf: at(-5 * MIN),
    windows: [
      { id: 'five_hour', label: '5 hours', used: 42, level: 'ok', resetsAt: at(90 * MIN) },
      { id: 'seven_day', label: 'week', used: 81, level: 'near', resetsAt: at(3 * 24 * 60 * MIN) },
      { id: 'seven_day_opus', label: 'opus week', model: 'opus', used: 100, level: 'out' },
    ],
  };
}

function atoms() {
  const sprites = POSES.map((pose) => h('span', { class: 'spr c dk kitspr', title: pose }, spriteNode(pose, 'claude')));
  const bots = ['idle', 'think', 'wait'].map((pose) => h('span', { class: 'spr c dk kitspr', title: `codex ${pose}` }, spriteNode(pose, 'codex')));
  const hats = HAT_SHAPES.map((shape, i) => h('span', { class: 'spr c dk kitspr', title: shape },
    spriteNode('idle', 'claude', { shape, color: HAT_COLOR_NAMES[i % HAT_COLOR_NAMES.length] })));
  const pets = STAGES.map((stage) => h('span', { class: 'spr pet dk kitspr', title: stage }, petNode({ stage, mood: 'fed', ate: 0 }, { still: true }).node));
  const moods = ['hungry', 'weak', 'asleep'].map((mood) => h('span', { class: 'spr pet dk kitspr', title: mood }, petNode({ stage: 'kid', mood, ate: 0 }, { still: true }).node));
  return group('Atoms',
    cell('icon', h('div', { class: 'kitrow' }, ICONS.map((n) => h('span', { class: 'kitic', title: n }, icon(n, 16, 1.8))))),
    cell('sprite: the critter in each pose', h('div', { class: 'kitrow' }, sprites)),
    cell('sprite: codex', h('div', { class: 'kitrow' }, bots)),
    cell('sprite: each hat', h('div', { class: 'kitrow' }, hats)),
    cell('sprite: a pet at each stage', h('div', { class: 'kitrow' }, pets)),
    cell('sprite: a pet hungry, weak, asleep', h('div', { class: 'kitrow' }, moods)),
    cell('swatch: each account colour', h('div', { class: 'kitrow' }, HAT_COLOR_NAMES.map((color) => h('span', { class: 'kitsw', title: color }, acctSwatch({ color }))))),
    cell('TwoStepButton', h('div', { class: 'kitrow' },
      TwoStepButton({ label: 'Continue on work', confirm: 'Again: stops it, resumes in work', run: async () => {} }).el,
      TwoStepButton({ label: 'Stop', confirm: 'Click again to stop', cls: 'd', run: async () => {} }).el)),
    cell('Button: plain, main, dangerous, a link', h('div', { class: 'kitrow' },
      Button({ text: 'Check now', onClick: () => {} }).el,
      Button({ text: 'Install', onClick: () => {}, cls: 'p' }).el,
      Button({ text: 'Turn off and stop', onClick: () => {}, cls: 'd' }).el,
      Button({ text: 'Show progress', href: '#kit' }).el)),
    cell('Chip: ok, off, busy, plain', h('div', { class: 'kitrow' },
      Chip({ text: 'Up to date', cls: 'ok st', icon: 'dot' }).el,
      Chip({ text: 'Offline', cls: 'off st', icon: 'offline' }).el,
      Chip({ text: 'Installing', cls: 'acc', icon: 'dot' }).el,
      Chip({ text: 'v9.9.9 is the latest', cls: 'acc' }).el)),
    cell('Switch: on, off, disabled', h('div', { class: 'kitrow' },
      Switch({ label: 'Kit on', on: true, onChange: () => {} }).el,
      Switch({ label: 'Kit off', on: false, onChange: () => {} }).el,
      Switch({ label: 'Kit disabled', on: false, onChange: () => {}, disabled: true }).el)),
    cell('PageHead', PageHead({ eyebrow: 'General', title: 'How the deck', em: 'starts.' }).el),
    cell('BoardScreen: xs, 64, none, network', h('div', { class: 'kitrow' },
      thumb(BoardScreen({ board: 'waveshare-touch-lcd-28c', size: 'xs' }).el),
      BoardScreen({ board: 'lilygo-t4-s3' }).el,
      BoardScreen({ board: '', off: true }).el,
      BoardScreen({ board: '', kind: 'network' }).el)),
    cell('ico', h('div', { class: 'kitrow' }, ico('power'), ico('restart'), ico('wifi', 'ok'))),
    cell('CopyButton: xs, main, normal', h('div', { class: 'kitrow' },
      CopyButton({ label: 'Copy the kit address', onCopy: () => {} }).el,
      CopyButton({ cls: 'xs p', text: 'Copy token', onCopy: () => {} }).el,
      CopyButton({ cls: '', size: 14, stroke: 1.8, onCopy: () => {} }).el)),
    cell('Select: with a first option, small', h('div', { class: 'kitrow' },
      Select({ label: 'Kit project', options: [{ value: 'a', text: 'shop' }, { value: 'b', text: 'docs' }], current: '', onChange: () => {}, empty: 'Add to…' }).el,
      Select({ label: 'Kit time', options: [{ value: '09:00', text: '09:00' }, { value: '09:30', text: '09:30' }], current: '09:30', onChange: () => {}, size: 'sm' }).el)),
    cell('Note', Note({ text: 'Turn on Paired devices over the network above to pair one.' }).el),
    cell('dot: on, wait, standby, off', h('div', { class: 'kitrow' }, dot('on', 'on'), dot('wait', 'wait'), dot('sb', 'standby'), dot('off', 'off'))),
    cell('projectFace, tgDat', h('div', { class: 'kitrow' }, projectFace({ tool: 'claude', hat: { shape: 'propeller', color: 'blue' } }), projectFace({ tool: 'codex' }), tgDat('Robin Vale'))),
  );
}

function molecules() {
  const rows = (ws) => h('div', { class: 'kitrows' }, ws.map((w) => LimitRow({ limits: limits(), window: w, ticks: 10 }).el));
  const narrow = AgentNumbers({ wide: false });
  narrow.update({ agent: agent(), limits: limits(), outUntil: null, canMove: false });
  const wide = AgentNumbers({ wide: true });
  wide.update({ agent: agent(), limits: limits(), outUntil: at(90 * MIN), canMove: true });
  const queue = QueueList({ onCancel: async () => false, onRelease: () => {}, onNote: () => {} });
  queue.update({ items: [{ id: 'q1', text: 'then open a PR', by: 'web', queuedAt: at(-3 * MIN) }, { id: 'q2', text: 'and run the tests', by: 'local', queuedAt: at(-1 * MIN) }] });
  const held = QueueList({ onCancel: async () => false, onRelease: () => {}, onNote: () => {} });
  held.update({ items: [{ id: 'q3', text: 'build the docs', by: 'mcp:planner', queuedAt: at(-2 * MIN) }], held: true, machine: 'Mac' });
  const send = { onSend: () => {} };
  return group('Molecules',
    cell('LimitRow: ok, near, out, reset', rows([
      { id: 'five_hour', label: '5 hours', used: 42, level: 'ok', resetsAt: at(90 * MIN) },
      { id: 'seven_day', label: 'week', used: 81, level: 'near' },
      { id: 'seven_day_opus', label: 'opus week', model: 'opus', used: 100, level: 'out' },
      { id: 'five_hour', label: '5 hours', used: 0, level: 'ok', reset: true },
    ])),
    cell('PromptBox: dark, with now', h('div', { class: 'kitorange' }, PromptBox({ placeholder: 'Tell it what to do next', go: 'Send', dark: true, id: 'kit-prompt', ...send,
      now: { text: 'Now', title: 'Stop the turn, then send', ...send } }).el)),
    cell('PromptBox: on orange', h('div', { class: 'kitorange' }, PromptBox({ placeholder: 'Your own answer', go: 'Send', id: 'kit-own', ...send }).el)),
    cell('QueueList', h('div', { class: 'kitorange' }, queue.el)),
    cell('QueueList: held', h('div', { class: 'kitorange' }, held.el)),
    cell('AgentNumbers', h('div', { class: 'kitorange' }, narrow.el)),
    cell('AgentNumbers: wide, out of usage', h('div', { class: 'kitorange' }, wide.el)),
    cell('ChoiceGroup', ChoiceGroup({ label: 'Kit mode', options: [{ value: 'notify', text: 'Tell me' }, { value: 'auto', text: 'Automatic' }, { value: 'off', text: 'Never check' }], current: 'auto', onChange: () => {} }).el),
    cell('SettingRow in a Block', Block({ rows: [
      SettingRow({ title: 'Start when I log in', meta: 'The service and the tray icon.', right: [Switch({ label: 'Kit login', on: true, onChange: () => {} }).el], name: true, pic: ico('power') }).el,
      SettingRow({ title: 'Plain title', meta: 'A line under it.', right: [Button({ text: 'Show', onClick: () => {} }).el], pic: ico('board') }).el,
    ] }).el),
    cell('Section', Section({ title: 'Board firmware', meta: 'boards never update by themselves', more: ['Boards', '#kit'], content: [h('span', { class: 'sub' }, 'Every board is on 0.2.0.')] }).el),
    cell('Block: pad', Block({ cls: 'pad', rows: [h('span', { class: 'eyebrow acc2' }, 'Installing'), h('span', { class: 'nm' }, 'agents deck v9.9.9'), h('p', { class: 'txt' }, 'Replacing the app. It restarts by itself.')] }).el),
    cell('Terminal', Terminal({ bar: 'In a terminal', lines: [prompt('agentctl version'), h('div', { class: 'd' }, 'agentctl v0.8.0')] }).el),
    cell('Terminal: hot, with controls', Terminal({ cls: 'hot', bar: 'update · out', lines: [prompt('agentctl update'), h('div', {}, h('span', { class: 'p' }, '+ '), 'one thing')],
      foot: [Button({ text: 'Install and restart', onClick: () => {}, cls: 'p' }).el, h('span', { class: 'sub' }, 'A few seconds.')] }).el),
    cell('JobProgress: running, not heard of yet', h('div', { class: 'kitrows' },
      JobProgress({ device: { name: 'Kit board', job: 'j1' }, job: { id: 'j1', version: '0.2.0', stage: 'downloading', percent: 40 } }).el,
      JobProgress({ device: { name: 'Kit board', job: 'j2' }, job: null }).el)),
    cell('LogView', LogView({ lines: ['link: board connected over Wi-Fi', 'link: board stopped answering', 'new USB port'] }).el),
    cell('NeedsYouRow', h('div', { class: 'qlist' },
      NeedsYouRow({ agent: { id: 'kit-a', title: 'checkout-api', tool: 'claude', status: 'waiting', waiting: { kind: 'permission', context: 'Bash · npm test' } }, href: '#kit', fx: {} }).el,
      NeedsYouRow({ agent: { id: 'kit-b', title: 'docs-site', tool: 'codex', status: 'error', error: { message: 'exit 1' } }, href: '#kit', fx: {} }).el)),
    cell('ReadyRow', h('div', { class: 'qlist' },
      ReadyRow({ vis: icon('usb', 18, 1.8), eyebrow: 'New USB port', title: 'ESP32 board', href: '#kit' }).el,
      ReadyRow({ vis: h('span', { class: 'mono p vv' }, '0.8.0'), eyebrow: 'Update', title: 'agents deck 0.8.0', href: '#kit' }).el)),
    cell('ErrorBox', ErrorBox({ message: 'The service isn\'t answering.', onRetry: () => {} }).el),
    cell('MenuButton', MenuButton({ key: 'kit-menu', label: 'Linked · checkout-api', items: [{ text: 'Unlink', bad: true, run: () => {} }], getOpen: () => '', setOpen: () => {} }).el),
    cell('WifiForm', WifiForm({ device: { id: 'kit', connection: 'usb' }, ssid: 'Home 2.4', onCancel: () => {}, onSend: async () => {} }).el),
    cell('LinkDots', h('div', { class: 'kitrows' },
      LinkDots({ device: { online: true, connection: 'wifi', wifi: { ssid: 'Home 2.4' }, hasBluetooth: true, bluetooth: true } }).el,
      LinkDots({ device: { online: false, canWifi: false } }).el)),
  );
}

export function KitPage() {
  const el = h('div', { class: 'kit' },
    h('header', { class: 'hd' }, h('span', { class: 'eyebrow acc' }, 'Kit'), h('h1', {}, 'Every atom and ', h('em', {}, 'molecule.'))),
    h('p', { class: 'note' }, 'Each shared piece of the dashboard, drawn once with fixed values.'),
    atoms(),
    molecules());
  return { el, update() {} };
}
