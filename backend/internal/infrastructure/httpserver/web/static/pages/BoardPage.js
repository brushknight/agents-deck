// BoardPage: one paired device: a board of yours, or a phone or panel on the
// network. Its screen, name (Rename) and chips; what waits on it (Approve,
// an update); how it reaches this computer (USB, Wi-Fi and Bluetooth tiles,
// what it uses off USB, the Wi-Fi form, adding it over Bluetooth); what it
// may do; its part in the magic trick; its firmware (a file of your own,
// Reinstall); Cut it off and Remove.
//
// It draws into its section's body (el, in settings.html). The page
// (pages/app.js) passes what it read and the commands:
//   id          the device's id (the address's argument)
//   devices     GET /admin/v1/devices
//   settings    GET /admin/v1/settings (the Wi-Fi boards get, the magic trick)
//   btBoards    the boards Bluetooth hears (absent on an older service)
//   jobs        every job the page knows, by id
//   btAdd, btFind  Bluetooth identifier -> the job adding that board;
//               device id -> looking for it over Bluetooth
//   files       target key -> a firmware file on its way (FirmwareFile's state)
//   openWifi, openRename  the device whose Wi-Fi form, or name field, is open
//   setOpenWifi(id), setOpenRename(id)
//   syncJobs()  takes in the jobs the service listed
//   deviceAction(device, action, body, button, done)  rename, scope, uplink...
//   updateDevice(device, button)  installs what its line offers
//   btAddFor(device, button)      finds it over Bluetooth and adds it
//   addBoard(board, button), closeAdd(id), cancelJob(id, button)  the add's steps
//   wifiForm(device, onDone)      the Wi-Fi form (Network has it too)
//   reload(...names)              reads again
//   saveMagic(magic)              the magic trick's settings
//   onFile(target, file), installFile(target, state, button), closeFile(key)
//   go(address), redraw(force)
//   force       redraw even while you type in it
// update(props) draws it with new ones.

import { h, swap } from '../atoms/dom.js';
import { icon, dot } from '../atoms/icon.js';
import { Button } from '../atoms/Button.js';
import { Chip } from '../atoms/Chip.js';
import { PageHead } from '../atoms/PageHead.js';
import { Note } from '../atoms/Note.js';
import { Select } from '../atoms/Select.js';
import { BoardScreen } from '../atoms/BoardScreen.js';
import { ConnChip } from '../atoms/ConnChip.js';
import { ChoiceGroup } from '../molecules/ChoiceGroup.js';
import { Block } from '../molecules/Block.js';
import { Card } from '../molecules/Card.js';
import { JobProgress } from '../molecules/JobProgress.js';
import { FileButton } from '../molecules/FileButton.js';
import { FirmwareFile } from '../molecules/FirmwareFile.js';
import { BluetoothAddFlow } from '../molecules/BluetoothAddFlow.js';
import { devBoard, hasUpdate } from '../rules/boards.js';
import { VIA, VIA_ICON, linkStates } from '../rules/links.js';
import { SCOPES, scopeWords, scopeLower } from '../rules/scopes.js';
import { fwText, deviceFileTarget } from '../rules/firmware.js';
import { CORNERS, roleOf, withRole } from '../rules/magic.js';
import { cap } from '../rules/words.js';
import { ago } from '../rules/time.js';

// The uplink preference: what the board uses when it isn't on USB.
const UPLINKS = [{ value: 'auto', text: 'Auto', icon: 'auto', title: 'USB, else Wi-Fi, else Bluetooth' }, { value: 'wifi', text: 'Wi-Fi', icon: 'wifi' }, { value: 'ble', text: 'Bluetooth', icon: 'bluetooth' }];

const btn = (text, onClick, cls = '', attrs = {}) => Button({ text, onClick, cls, attrs }).el;
const chip = (text, cls = '', ic = null, attrs = {}) => Chip({ text, cls, icon: ic, attrs }).el;
const seg = (label, options, current, onChange, opts = {}) => ChoiceGroup({ label, options, current, onChange, ...opts }).el;
const note = (text, cls = '') => Note({ text, cls }).el;
const blk = (...rows) => Block({ rows }).el;
const devScreen = (d, size) => BoardScreen({ board: devBoard(d), size, off: !d.online, kind: d.kind }).el;
const pickSel = (label, options, current, onChange, key) => Select({ label, options, current, onChange, key }).el;
const $ = (sel) => document.querySelector(sel);

// labelled: a setting's line on the page: a label on the left.
function labelled(label, content, right, opts = {}) {
  return h('div', { class: 'row top', 'data-row': opts.id },
    h('span', { class: 'lbl' }, label),
    h('div', { class: 'grow' }, content),
    right && [right].flat().filter(Boolean).length ? h('div', { class: 'r' }, right) : null,
    opts.extra ? [opts.extra].flat().filter(Boolean).map((e) => (e.classList ? (e.classList.add('full'), e) : e)) : null);
}

// lane: one way a board reaches this computer, as a tile: its icon, a dot
// for its state, a short word, and what it is on (the Wi-Fi's name).
function lane(ic, label, kind, word, sub, acts) {
  return h('div', { class: `lane ${kind}`, role: 'listitem', 'aria-label': `${label}: ${word}${sub ? `, ${sub}` : ''}` },
    h('div', { class: 'lhd' }, icon(ic, 18, 1.8), h('span', { class: 'ln' }, label)),
    h('div', { class: 'lst' }, dot(kind, word), h('span', {}, word)),
    sub ? h('span', { class: 'lsub', title: sub }, sub) : h('span', { class: 'lsub dim' }, '·'),
    acts && acts.filter(Boolean).length ? h('div', { class: 'lact' }, acts) : null);
}

export function BoardPage({ el }) {
  let p = {};

  const nearbyOf = (d) => (p.btBoards?.boards || []).find((b) => b.device === d.id);
  const addFlow = (b, j) => BluetoothAddFlow({
    board: b, job: j,
    onCancel: (button) => p.cancelJob(j.id, button),
    onRetry: (button) => p.addBoard(b, button),
    onClose: () => p.closeAdd(b.id),
  }).el;
  const openWifi = (d) => { p.setOpenWifi(d.id); p.redraw(); $(`#ssid-${CSS.escape(d.id)}`)?.focus(); };

  function lanes(d) {
    const st = linkStates(d);
    const s = p.settings || {};
    const inHand = d.connection === 'usb' || d.connection === 'bluetooth';
    const out = [];
    out.push(lane('usb', 'USB', ...st.usb));
    if (st.wifi) {
      const [k, word] = st.wifi;
      const acts = [];
      if (d.online && inHand && d.canWifi !== false && p.openWifi !== d.id) {
        if (s.wifi?.ssid && (d.wifi?.own || !d.wifi?.ssid)) acts.push(btn('Send', (e) => p.deviceAction(d, 'wifi', { useDefault: true }, e.currentTarget, (r) => r?.message || 'Sent'), 'xs', { title: `Send ${s.wifi.ssid} to it` }));
        acts.push(btn(d.wifi?.ssid ? 'Change' : 'Set up', () => openWifi(d), 'xs', { title: 'Give it another Wi-Fi network' }));
      }
      out.push(lane('wifi', 'Wi-Fi', k, word, st.wifi[2], acts));
    }
    if (st.bluetooth) {
      const nb = nearbyOf(d);
      const acts = !d.bluetooth && !(nb && p.jobs[p.btAdd[nb.id]])
        ? [btn(p.btFind[d.id] ? 'Looking…' : 'Link', (e) => p.btAddFor(d, e.currentTarget), 'xs', { 'data-k': `btfor-${d.id}`, disabled: !!p.btFind[d.id], title: 'Add it over Bluetooth' })] : [];
      out.push(lane('bluetooth', 'Bluetooth', ...st.bluetooth, acts));
    }
    return h('div', { class: 'lanes', role: 'list', 'aria-label': `How ${d.name} reaches this computer` }, out);
  }

  // connectionTiles: the Connection row: a tile per link, the preference
  // off USB under them, the Wi-Fi form or Bluetooth flow when open.
  function connectionTiles(d) {
    const content = [lanes(d)];
    if (d.hasBluetooth && d.state !== 'revoked') {
      const opts = UPLINKS.map((o) => (o.value === 'ble' && !d.bluetooth
        ? { ...o, disabled: true, title: 'Link it over Bluetooth first' } : o));
      content.push(h('div', { class: 'pref' }, h('span', { class: 'kl' }, 'Off USB'),
        seg(`When ${d.name} is off USB, use`, opts, d.uplinkPref || 'auto',
          (v) => p.deviceAction(d, 'uplink', { uplink: v }, null, `${d.name} uses ${UPLINKS.find((o) => o.value === v).text} off USB`),
          { key: `uplink-${d.id}` })));
    }
    for (const u of d.uplinks || []) {
      if (u.via === 'bluetooth' && u.state === 'connecting' && u.detail && u.detail !== 'waiting for it to come in range') content.push(h('p', { class: 'sub err' }, `Bluetooth: ${u.detail}`));
    }
    if (d.wifi?.note) content.push(h('p', { class: 'sub' }, `Wi-Fi: ${d.wifi.note}`));
    if (d.uplinkNote) content.push(h('p', { class: 'sub err' }, d.uplinkNote));
    const nb = nearbyOf(d);
    const job = nb && p.jobs[p.btAdd[nb.id]];
    const extra = p.openWifi === d.id ? p.wifiForm(d, () => p.reload('devices')) : job ? addFlow(nb, job) : null;
    return labelled('Connection', content, null, { extra });
  }

  function firmwareLine(d) {
    const st = d.status;
    const content = [];
    if (d.job) content.push(JobProgress({ device: d, job: p.jobs[d.job] }).el);
    else if (st) content.push(h('span', { class: `sub${st.state === 'error' ? ' err' : ''}` }, fwText(st)));
    else content.push(h('span', { class: 'sub' }, d.firmware ? `Runs ${d.firmware}.` : 'Its version isn\'t known.'));
    const t = deviceFileTarget(d);
    const canFile = (d.fileVia || []).length > 0;
    const upNote = st && (st.state === 'update' || st.state === 'local') && !st.ready ? st.note : '';
    if (upNote && upNote === d.fileNote) content.push(h('p', { class: 'sub', id: `fwn-${t.key}` }, `To update or install a file: ${upNote}.`));
    else {
      if (upNote) content.push(h('p', { class: 'sub' }, `${st.state === 'local' ? 'To install it' : 'To update'}: ${upNote}.`));
      if (!canFile && d.fileNote) content.push(h('p', { class: d.online ? 'sub' : 'sr', id: `fwn-${t.key}` }, `A firmware file: ${d.fileNote}.`));
    }
    const right = [...FileButton({ target: t, canFile, why: d.fileNote, busy: p.files[t.key], onFile: (f) => p.onFile(t, f) }).nodes];
    if (d.connection === 'usb' && d.port) right.push(btn('Reinstall', () => p.go(`#new-board/${encodeURIComponent(d.port)}`), '', { title: 'Install the firmware again over the cable' }));
    const file = p.files[t.key];
    return labelled('Firmware', content, right, { extra: file ? FirmwareFile({ target: t, state: file, onClose: () => p.closeFile(t.key), onInstall: (button) => p.installFile(t, file, button) }).el : null });
  }

  // magicLine: the part and its corners, on the device's own page.
  function magicLine(d) {
    const m = p.settings.magic;
    const role = roleOf(m, d);
    const save = (patch) => p.saveMagic({ ...m, ...patch });
    const content = [seg(`${d.name}'s part in the magic trick`, [
      { value: '', text: 'Not in it' },
      { value: 'giver', text: 'Giver', title: 'Its agents fly to the receiver' },
      { value: 'receiver', text: 'Receiver', disabled: !d.motion, title: d.motion ? 'Knock on it to take the agents' : 'Needs a motion sensor (the 1.8 inch AMOLED)' },
    ], role, (v) => p.saveMagic(withRole(m, d, v)), { key: `role-${d.id}` })];
    const corner = (label, key) => h('div', { class: 'actions' }, h('span', { class: 'kl' }, label), pickSel(`${d.name}: ${label}`, CORNERS, m[key], (v) => save({ [key]: v }), `${key}-${d.id}`));
    if (role === 'giver') content.push(corner('They leave to', 'giverLeave'), corner('They come back from', 'giverArrive'));
    if (role === 'receiver') content.push(corner('They arrive from', 'receiverArrive'), corner('They leave to', 'receiverLeave'));
    if (role && !m.on) content.push(h('span', { class: 'sub' }, 'The trick is off.'));
    return labelled('Magic trick', content, [h('a', { class: 'btn xs', href: '#boards/magic', title: 'Set up the magic trick' }, icon('magic', 13), 'Set up')]);
  }

  function renameLine(d) {
    const nameId = `name-${d.id}`;
    const close = () => { p.setOpenRename(''); p.redraw(true); };
    const save = (e) => p.deviceAction(d, 'rename', { name: $(`#${CSS.escape(nameId)}`).value }, e?.currentTarget, 'Renamed').then(close);
    return h('div', { class: 'rename' },
      h('label', { for: nameId, class: 'sr' }, 'Name'),
      h('input', { id: nameId, type: 'text', value: d.name, maxlength: '40', 'data-k': nameId, onkeydown: (e) => { if (e.key === 'Enter') save(); if (e.key === 'Escape') close(); } }),
      btn('Save', save, 'p'), btn('Cancel', close));
  }

  function build() {
    const d = (p.devices.devices || []).find((x) => x.id === p.id);
    const backTo = d && d.kind === 'network' ? ['#network', 'Network'] : ['#boards', 'All boards'];
    const back = h('a', { class: 'btn link', href: backTo[0] }, icon('back', 14), backTo[1]);
    if (!d) return [back, PageHead({ eyebrow: 'Boards', title: 'Not here', em: 'any more.' }).el, note('This board was removed, or the link is old.')];
    p.syncJobs();
    const st = d.status;
    const chips = [ConnChip({ device: d, job: d.job ? p.jobs[d.job] : undefined }).el];
    if (d.online && VIA[d.connection]) chips[0] = chip(VIA[d.connection], 'ok', VIA_ICON[d.connection], { title: `Connected over ${VIA[d.connection]}` });
    if (d.firmware) chips.push(chip(`Firmware ${d.firmware}`));
    if (d.kind === 'network') chips.push(chip(scopeWords(d.scope), 'acc'));
    let side = null;
    if (d.state === 'waiting') {
      side = Card({ eyebrow: 'Wants to join', meta: 'Approve it to show your deck on it.', cls: 'flat', actions: [
        btn('Approve', (e) => p.deviceAction(d, 'approve', {}, e.currentTarget, `${d.name} approved`), 'p')] }).el;
    } else if (hasUpdate(d) && !d.job) {
      side = Card({ eyebrow: 'Update ready', meta: `${d.firmware || '?'} → ${st.latest}. ${cap(st.note || '')}.`, cls: 'flat', actions: [
        btn(st.state === 'local' ? `Install ${st.latest}` : `Update to ${st.latest}`, (e) => p.updateDevice(d, e.currentTarget), 'p', {
          'data-k': `upd-${d.id}`, 'aria-label': st.state === 'local' ? `Install ${st.latest}, built on this computer, on ${d.name} ${st.note}` : null,
        })] }).el;
    }
    const title = p.openRename === d.id ? renameLine(d)
      : h('div', { class: 'nmrow' }, h('h1', { class: 'sm' }, d.name), d.state !== 'revoked' ? h('button', { type: 'button', class: 'btn link', 'data-k': `ren-${d.id}`, onclick: () => { p.setOpenRename(d.id); p.redraw(); $(`#name-${CSS.escape(d.id)}`)?.select(); } }, 'Rename') : null);
    const header = h('header', { class: 'bhead' },
      h('span', { class: 'm6' }, devScreen(d, 'xl')),
      h('div', { class: 'grow' }, h('span', { class: 'eyebrow acc' }, d.model || (d.kind === 'network' ? 'Phone or panel' : d.type || 'Board')), title, h('div', { class: 'chips' }, chips)),
      side);
    if (p.openRename === d.id) header.querySelector('.grow').prepend(h('h1', { class: 'sr' }, d.name));

    const rows = [];
    if (d.kind === 'serial' && d.state !== 'revoked') {
      rows.push(connectionTiles(d));
    } else {
      rows.push(labelled('Connection', h('div', { class: 'lanes', role: 'list' }, lane('wifi', 'Network', d.online ? 'on' : 'off', d.online ? 'connected' : d.lastSeen ? `seen ${ago(d.lastSeen)}` : 'never', null))));
    }
    if (d.state !== 'revoked') {
      rows.push(labelled('Access', seg(`What ${d.name} may do`, SCOPES, d.scope, (v) => p.deviceAction(d, 'scope', { scope: v }, null, `${d.name} may now: ${scopeLower(v)}`), { key: `scope-${d.id}` })));
    }
    if (d.state === 'active' && p.settings?.magic) rows.push(magicLine(d));
    if (d.kind === 'serial' && d.state === 'active') rows.push(firmwareLine(d));
    const foot = h('div', { class: 'actions end' }, d.state === 'revoked' ? h('span', { class: 'sub grow' }, 'Cut off: it can\'t connect any more.') : null,
      d.state !== 'revoked' ? btn('Cut it off', (e) => p.deviceAction(d, 'revoke', {}, e.currentTarget, `${d.name} can't connect any more`), 'd', { title: 'It stops connecting now, and stays in the list' }) : null,
      btn('Remove', (e) => p.deviceAction(d, 'remove', {}, e.currentTarget, `${d.name} removed`), 'd', { title: 'Forget it; it pairs again over USB' }));
    return [back, header, blk(...rows), foot];
  }

  function update(props) {
    p = props;
    swap(el, build, props.force);
  }
  return { el, update };
}
