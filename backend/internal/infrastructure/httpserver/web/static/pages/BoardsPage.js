// BoardsPage: the boards, under four tabs: Your boards (what waits for you,
// the grid of boards), Add a board (over USB, or found over Bluetooth),
// Magic trick, and USB ports.
//
// It draws into its section's body (el, in settings.html). The page
// (pages/app.js) passes what it read and the commands:
//   tab         the address's argument: '', add, magic or ports
//   devices     GET /admin/v1/devices
//   ports       GET /admin/v1/ports
//   system      GET /admin/v1/system (what waits, for the tab's count)
//   settings    GET /admin/v1/settings (the magic trick)
//   bt, btBoards  Bluetooth on this computer, and the boards it hears
//               (absent on an older service)
//   jobs        every job the page knows, by id
//   btAdd       Bluetooth identifier -> the job adding that board
//   btScope     Bluetooth identifier -> what it may do, picked before Add
//   syncJobs()  takes in the jobs the service listed (Your boards)
//   deviceAction(device, action, body, button, done)  approve, remove...
//   portAction(port, action, body, button, done)      forget...
//   go(address)             opens another page (#new-board/<port>...)
//   btScan(on, switch)      looks for boards over Bluetooth, or stops
//   addBoard(board, button) adds a board found over Bluetooth
//   setBtScope(id, scope)   what it may do once added
//   closeAdd(id)            forgets an add that ended
//   cancelJob(id, button)   stops a job
//   saveMagic(magic, button)  the magic trick's settings
//   force       redraw even while you type in it
// update(props) draws it with new ones.

import { h, swap } from '../atoms/dom.js';
import { icon, ico } from '../atoms/icon.js';
import { Button } from '../atoms/Button.js';
import { Chip } from '../atoms/Chip.js';
import { Switch } from '../atoms/Switch.js';
import { Note } from '../atoms/Note.js';
import { BoardScreen } from '../atoms/BoardScreen.js';
import { SettingRow } from '../molecules/SettingRow.js';
import { Section } from '../molecules/Section.js';
import { Block } from '../molecules/Block.js';
import { Card } from '../molecules/Card.js';
import { BoardCard } from '../molecules/BoardCard.js';
import { NearbyBoard } from '../molecules/NearbyBoard.js';
import { BluetoothAddFlow } from '../molecules/BluetoothAddFlow.js';
import { MagicTrick } from '../organisms/MagicTrick.js';
import { devBoard, portWords } from '../rules/boards.js';
import { boardsWaiting } from '../rules/ready.js';
import { cap } from '../rules/words.js';

const TABS = [['', 'Your boards'], ['add', 'Add a board'], ['magic', 'Magic trick'], ['ports', 'USB ports']];

const btn = (text, onClick, cls = '', attrs = {}) => Button({ text, onClick, cls, attrs }).el;
const link = (text, href, cls = '', attrs = {}) => Button({ text, href, cls, attrs }).el;
const chip = (text, cls = '', ic = null, attrs = {}) => Chip({ text, cls, icon: ic, attrs }).el;
const toggle = (label, on, onChange, opts = {}) => Switch({ label, on, onChange, ...opts }).el;
const sec = (title, meta, more, ...content) => Section({ title, meta, more, content }).el;
const blk = (...rows) => Block({ rows }).el;
const row = (title, meta, right, opts = {}) => SettingRow({ title, meta, right, ...opts }).el;
const note = (text, cls = '') => Note({ text, cls }).el;
const devScreen = (d, size) => BoardScreen({ board: devBoard(d), size, off: !d.online, kind: d.kind }).el;

export function BoardsPage({ el }) {
  let p = {};

  function boardTabs(cur) {
    const devs = p.devices?.devices || [];
    const boards = devs.filter((d) => d.kind === 'serial' && d.state !== 'waiting');
    const ports = (p.ports?.ports || []).filter((x) => x.state === 'new' || x.registered || x.state === 'ignored' || x.state === 'other');
    const counts = { '': boards.length, ports: ports.length };
    const nav = h('nav', { class: 'tabs', 'aria-label': 'Boards' });
    for (const [k, text] of TABS) {
      const c = counts[k];
      const hot = k === '' && boardsWaiting(p.system) > 0;
      nav.append(h('a', { href: k ? `#boards/${k}` : '#boards', class: k === 'magic' ? 'magic' : '', 'aria-current': k === cur ? 'page' : null },
        k === 'magic' ? icon('magic', 14) : null, text,
        c !== undefined ? h('span', { class: `c${hot ? ' hot' : ''}`, 'aria-label': hot ? `${boardsWaiting(p.system)} waiting` : `${c}` }, hot ? String(boardsWaiting(p.system)) : String(c)) : null));
    }
    return nav;
  }

  function waitingCard(d) {
    const how = d.connection === 'bluetooth' ? 'Over Bluetooth.' : d.connection === 'usb' ? 'Plugged in over USB.' : d.kind === 'network' ? 'Over the network.' : '';
    return Card({ vis: devScreen(d, ''), eyebrow: 'Wants to join', title: d.name, meta: [how, d.model ? `${d.model}.` : ''].filter(Boolean).join(' '), actions: [
      btn('Approve', (e) => p.deviceAction(d, 'approve', {}, e.currentTarget, `${d.name} approved`), 'p'),
      btn('Not mine', (e) => p.deviceAction(d, 'remove', {}, e.currentTarget, `${d.name} removed`)),
    ] }).el;
  }

  function newPortCard(port) {
    return Card({ vis: h('span', { class: 'dash s72', 'aria-hidden': 'true' }, icon('usb', 26, 1.8)), eyebrow: 'New USB port', title: port.likely === 'esp32-usb' || port.likelyName ? 'ESP32 board' : 'USB serial port',
      meta: `${port.path || port.id}. ${cap(portWords(port))}. Not opened yet.`, actions: [
        btn('Set it up', () => p.go(`#new-board/${encodeURIComponent(port.id)}`), 'p'),
        btn('Not mine', (e) => p.portAction(port, 'forget', {}, e.currentTarget, 'It won\'t be asked about again')),
      ] }).el;
  }

  function yours() {
    const out = [];
    const ports = p.ports.ports || [];
    const devs = p.devices.devices || [];
    const cards = [];
    devs.filter((x) => x.state === 'waiting').forEach((d) => cards.push(waitingCard(d)));
    ports.filter((x) => x.state === 'new').forEach((port) => cards.push(newPortCard(port)));
    if (cards.length) out.push(sec('Waiting for you', 'nothing opens a board until you say so', null, h('div', { class: 'pair' }, cards)));
    p.syncJobs();
    const boards = devs.filter((d) => d.kind === 'serial' && d.state !== 'waiting');
    const active = boards.some((d) => d.state === 'active');
    if (active && p.devices.releaseKey === false && !devs.some((d) => d.status?.state === 'local')) {
      out.push(h('div', { class: 'blk pad notice', 'data-k': 'nokey' },
        h('p', { class: 'ttl' }, 'This copy installs firmware you build on this computer, not releases.'),
        note('It was built from source, so it can\'t check that firmware from a release is genuine and never installs one. ' +
          'Build the firmware, then run agentctl firmware add <folder> with the folder the release script wrote: a board that runs an older version gets an Install button. ' +
          'A board\'s page also installs a single .bin.')));
    }
    if (active && p.devices.catalogError && !p.devices.latest) out.push(note(`Couldn't check for updates: ${p.devices.catalogError}`, 'err'));
    const online = boards.filter((d) => d.online).length;
    const grid = h('div', { class: 'boards' }, boards.map((d) => BoardCard({ device: d, job: d.job ? p.jobs[d.job] : undefined }).el),
      h('a', { class: 'board', href: '#boards/add' }, h('span', { class: 'stage' }, h('span', { class: 'dash s92', 'aria-hidden': 'true' }, icon('plus', 26, 1.8))),
        h('b', { class: 'off' }, 'ADD'), chip('USB · BT', 'off st')));
    const mine = sec('Your boards', boards.length ? `${online} of ${boards.length} online` : null, null, grid);
    if (!boards.length && !cards.length) {
      mine.append(note('No boards yet. Plug one in with a USB cable that carries data (many charging cables don\'t). It shows up here within a few seconds; nothing opens it until you say it\'s yours.'
        + (p.bt?.available ? ' A board with Bluetooth can be added without a cable: Add a board.' : '')));
    }
    out.push(mine);
    return out;
  }

  const addFlow = (b, j) => BluetoothAddFlow({
    board: b, job: j,
    onCancel: (button) => p.cancelJob(j.id, button),
    onRetry: (button) => p.addBoard(b, button),
    onClose: () => p.closeAdd(b.id),
  }).el;

  function nearbyRow(b) {
    const j = p.jobs[p.btAdd[b.id]];
    if (j) return addFlow(b, j);
    return NearbyBoard({
      board: b, scope: p.btScope[b.id],
      nameOf: (id) => (p.devices?.devices || []).find((d) => d.id === id)?.name || id,
      onScope: (v) => p.setBtScope(b.id, v),
      onAdd: (button) => p.addBoard(b, button),
    }).el;
  }

  function add() {
    const bt = p.bt;
    const usb = h('div', { class: 'blk pad' }, h('div', { class: 'line top' }, ico('usb'), h('div', { class: 'grow' }, h('span', { class: 'nm' }, 'Plug it in over USB'),
      h('span', { class: 'txt' }, 'Use a cable that carries data. It shows up under Waiting for you, on Your boards, in a few seconds.'))));
    let btBlock;
    if (!bt) btBlock = h('div', { class: 'blk pad' }, h('span', { class: 'nm' }, 'Bluetooth'), note('This service has no Bluetooth.'));
    else if (!bt.available) {
      btBlock = h('div', { class: 'blk pad' }, h('div', { class: 'line' }, ico('bluetooth'), h('span', { class: 'nm wrap grow' }, 'Look for Bluetooth boards'), chip('Off', 'off st')),
        note(bt.why || 'Bluetooth isn\'t available.'), link('Network: Bluetooth', '#network', 'link small'));
    } else {
      const list = (p.btBoards?.boards || []);
      btBlock = h('div', { class: 'blk pad' },
        h('div', { class: 'line' }, ico('bluetooth'), h('div', { class: 'grow' }, h('span', { class: 'nm wrap' }, 'Look for Bluetooth boards'),
          h('span', { class: 'sub' }, bt.scanning ? 'Looking…' : 'A board in setup shows its name, deck- and six letters or digits, on its screen.')),
        bt.scanning ? chip('Looking', 'acc', null, { role: 'status' }) : null,
        toggle('Look for boards over Bluetooth', bt.scanning, (on, sw) => p.btScan(on, sw), { key: 'bt-scan' })));
      const adding = Object.keys(p.btAdd).filter((id) => !list.some((b) => b.id === id));
      for (const b of list) {
        if (b.device && p.jobs[p.btAdd[b.id]] && (p.devices?.devices || []).some((d) => d.id === b.device)) continue; // its page shows the add
        btBlock.append(nearbyRow(b));
      }
      for (const id of adding) { // a board being added that the list no longer shows
        const j = p.jobs[p.btAdd[id]];
        if (j) btBlock.append(addFlow({ id, name: 'the board' }, j));
      }
      if (bt.scanning && !list.length) btBlock.append(h('p', { class: 'note', role: 'status' }, 'Nothing yet. Put the board in setup from its screen and bring it closer.'));
    }
    return [sec('Add a board', null, null, h('div', { class: 'pair' }, usb, btBlock))];
  }

  function ports() {
    const list = p.ports.ports || [];
    const rows = [];
    const setUp = (port) => () => p.go(`#new-board/${encodeURIComponent(port.id)}`);
    for (const port of list.filter((x) => x.state === 'new')) {
      rows.push(row(port.id, `New · ${portWords(port)} · not opened yet`, [
        btn('Set it up', setUp(port), 'p'),
        btn('Not mine', (e) => p.portAction(port, 'forget', {}, e.currentTarget, 'It won\'t be asked about again')),
      ], { name: true, pic: ico('usb', 'acc') }));
    }
    for (const port of list.filter((x) => x.registered)) {
      const meta = port.device ? `Registered · ${port.name || port.device}` : ({
        registered: 'Registered · waiting for the board to say hello',
        busy: `Registered · ${port.detail || 'in use by another program'}`,
        flashing: 'The service is writing to the board',
        unplugged: 'Registered · not plugged in',
      }[port.state] || port.detail || port.state);
      const right = [];
      if (port.state === 'flashing' && port.job) right.push(link('Show progress', `#flash/${port.job}`));
      if (!port.device && port.state !== 'flashing' && port.state !== 'unplugged') right.push(btn('Set it up', setUp(port)));
      if (port.state !== 'flashing') right.push(btn('Forget', (e) => p.portAction(port, 'forget', {}, e.currentTarget, 'The deck no longer opens it')));
      rows.push(row(port.id, meta, right, { name: true, off: port.state === 'unplugged', pic: ico('usb') }));
    }
    for (const port of list.filter((x) => x.state === 'ignored' || x.state === 'other')) {
      rows.push(row(port.id, port.state === 'ignored' ? `You said it isn't a board · ${portWords(port)}` : cap(portWords(port)), [
        btn('It\'s a board', setUp(port)),
      ], { name: true, off: true, pic: ico('usb') }));
    }
    if (!rows.length) rows.push(h('div', { class: 'row thin' }, h('span', { class: 'txt dim' }, 'No USB serial ports right now.')));
    return [sec('USB ports', 'advanced', null, h('p', { class: 'txt' }, 'Forget a port, or tell the deck a port is a board.'), blk(...rows))];
  }

  const magic = () => [MagicTrick({ magic: p.settings?.magic, devices: p.devices, onSave: p.saveMagic }).el];

  function update(props) {
    p = props;
    const tab = TABS.some(([k]) => k === p.tab) ? p.tab : '';
    swap(el, () => {
      const body = { '': yours, add, magic, ports }[tab]();
      return [h('h1', { class: 'sr' }, 'Boards'), boardTabs(tab), ...body];
    }, props.force);
  }
  return { el, update };
}
