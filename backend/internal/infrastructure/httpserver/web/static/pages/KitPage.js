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
import { ConnChip } from '../atoms/ConnChip.js';
import { Hearts } from '../atoms/Hearts.js';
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
import { Card } from '../molecules/Card.js';
import { BootHelp } from '../molecules/BootHelp.js';
import { BoardCard } from '../molecules/BoardCard.js';
import { NearbyBoard } from '../molecules/NearbyBoard.js';
import { BluetoothAddFlow } from '../molecules/BluetoothAddFlow.js';
import { FileButton } from '../molecules/FileButton.js';
import { FirmwareFile } from '../molecules/FirmwareFile.js';
import { SetupSteps } from '../molecules/SetupSteps.js';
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
    cell('CopyButton: xs, main, sm beside a Button, md beside a plain btn', h('div', { class: 'kitrow' },
      CopyButton({ label: 'Copy the kit address', onCopy: () => {} }).el,
      CopyButton({ cls: 'p', text: 'Copy token', onCopy: () => {} }).el)),
    cell('CopyButton sm beside Button', h('div', { class: 'kitrow', 'data-k': 'kit-copy-sm' },
      CopyButton({ size: 'sm', onCopy: () => {} }).el,
      Button({ text: 'New code', onClick: () => {} }).el)),
    cell('CopyButton md beside btn p', h('div', { class: 'kitrow', 'data-k': 'kit-copy-md' },
      CopyButton({ size: 'md', onCopy: () => {} }).el,
      h('button', { type: 'button', class: 'btn p' }, 'Open'))),
    cell('Select: with a first option, small', h('div', { class: 'kitrow' },
      Select({ label: 'Kit project', options: [{ value: 'a', text: 'shop' }, { value: 'b', text: 'docs' }], current: '', onChange: () => {}, empty: 'Add to…' }).el,
      Select({ label: 'Kit time', options: [{ value: '09:00', text: '09:00' }, { value: '09:30', text: '09:30' }], current: '09:30', onChange: () => {}, size: 'sm' }).el)),
    cell('Note', Note({ text: 'Turn on Paired devices over the network above to pair one.' }).el),
    cell('dot: on, wait, standby, off', h('div', { class: 'kitrow' }, dot('on', 'on'), dot('wait', 'wait'), dot('sb', 'standby'), dot('off', 'off'))),
    cell('projectFace, tgDat', h('div', { class: 'kitrow' }, projectFace({ tool: 'claude', hat: { shape: 'propeller', color: 'blue' } }), projectFace({ tool: 'codex' }), tgDat('Robin Vale'))),
    cell('ConnChip: USB, Wi-Fi, updating, offline, waiting, cut off', h('div', { class: 'kitrow' },
      ConnChip({ device: { online: true, connection: 'usb' } }).el,
      ConnChip({ device: { online: true, connection: 'wifi' } }).el,
      ConnChip({ device: { online: true, job: 'j1' }, job: { percent: 40 } }).el,
      ConnChip({ device: { online: false } }).el,
      ConnChip({ device: { state: 'waiting' } }).el,
      ConnChip({ device: { state: 'revoked' } }).el)),
    cell('Hearts: 3 of 4, on orange', h('div', { class: 'kitrow' },
      Hearts({ cls: 'pvhearts', hearts: 3 }).el,
      h('span', { class: 'kitorange' }, Hearts({ cls: 'pvhearts', hearts: 1, onOrange: true }).el))),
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
    ...boardCells(),
  );
}

// The Boards pages' molecules, with a made-up board.
function boardCells() {
  const board = { id: 'kit-board', name: 'Kit board', kind: 'serial', state: 'active', online: true, connection: 'usb', board: 'waveshare-touch-lcd-28c', model: 'Touch LCD 2.8',
    firmware: '0.7.0', canWifi: true, wifi: { ssid: 'kitnet' }, hasBluetooth: true, uplinks: [{ via: 'usb', state: 'in use' }, { via: 'wifi', state: 'standing by' }] };
  const target = { key: 'kit-board', name: 'Kit board', base: '/admin/v1/devices/kit-board', about: 'Kit board · Touch LCD 2.8 · runs 0.7.0' };
  const steps = SetupSteps({ el: h('ol', { class: 'steps', 'aria-label': 'Kit steps' }, ['1 confirm', '2 which board is it?', '3 install', '4 done'].map((t, i) => h('li', { 'data-step': String(i + 1) }, t))) });
  steps.update({ at: 2, show: true });
  return [
    cell('Card', Card({ vis: BoardScreen({ board: 'waveshare-touch-lcd-28c' }).el, eyebrow: 'Wants to join', title: 'Kit board', meta: 'Plugged in over USB.',
      actions: [Button({ text: 'Approve', onClick: () => {}, cls: 'p' }).el, Button({ text: 'Not mine', onClick: () => {} }).el] }).el),
    cell('Card: flat', Card({ eyebrow: 'Update ready', meta: '0.7.0 → 0.8.0. Over USB · about a minute.', cls: 'flat', actions: [Button({ text: 'Update to 0.8.0', onClick: () => {}, cls: 'p' }).el] }).el),
    cell('BoardCard: update ready, offline', h('div', { class: 'boards' },
      BoardCard({ device: { ...board, status: { state: 'update', ready: true } } }).el,
      BoardCard({ device: { ...board, id: 'kit-off', name: 'Kit strip', board: 'waveshare-lcd-147', online: false } }).el)),
    cell('BootHelp', BootHelp({ actions: [Button({ text: 'Try again', onClick: () => {}, cls: 'p' }).el] }).el),
    cell('NearbyBoard: in setup, yours', h('div', { class: 'blk pad' },
      NearbyBoard({ board: { id: 'kit-bt1', name: 'deck-a1b2c3', board: 'waveshare-touch-amoled-18', model: 'Touch AMOLED 1.8', firmware: '0.8.0', rssi: -58, setup: true },
        nameOf: (id) => id, scope: 'act', onScope: () => {}, onAdd: () => {} }).el,
      NearbyBoard({ board: { id: 'kit-bt2', name: 'deck-d4e5f6', board: 'waveshare-touch-lcd-21', rssi: -80, added: true, device: 'Kit round' },
        nameOf: (id) => id, onScope: () => {}, onAdd: () => {} }).el)),
    cell('BluetoothAddFlow: the code, failed', h('div', { class: 'kitrows' },
      BluetoothAddFlow({ board: { id: 'kit-bt1', name: 'deck-a1b2c3' }, job: { id: 'kj1', state: 'running', stage: 'passkey' }, onCancel: () => {}, onRetry: () => {}, onClose: () => {} }).el,
      BluetoothAddFlow({ board: { id: 'kit-bt2', name: 'deck-d4e5f6' }, job: { id: 'kj2', state: 'failed', error: 'the board didn\'t answer' }, onCancel: () => {}, onRetry: () => {}, onClose: () => {} }).el)),
    cell('FileButton, FirmwareFile: confirm', h('div', { class: 'kitrows' },
      h('div', { class: 'kitrow' }, ...FileButton({ target: { ...target, key: 'kit-pick' }, canFile: true, onFile: () => {} }).nodes),
      FirmwareFile({ target, state: { stage: 'confirm', name: 'deck.bin', size: 1572864, version: '', up: { name: 'deck.bin', size: 1572864, kind: 'app', chip: 'ESP32-S3', chipChecked: true, via: 'wifi' } },
        onClose: () => {}, onInstall: () => {} }).el)),
    cell('SetupSteps: at 2', steps.el),
  ];
}

export function KitPage() {
  const el = h('div', { class: 'kit' },
    h('header', { class: 'hd' }, h('span', { class: 'eyebrow acc' }, 'Kit'), h('h1', {}, 'Every atom and ', h('em', {}, 'molecule.'))),
    h('p', { class: 'note' }, 'Each shared piece of the dashboard, drawn once with fixed values.'),
    atoms(),
    molecules());
  return { el, update() {} };
}
