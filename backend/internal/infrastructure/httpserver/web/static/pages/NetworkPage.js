// NetworkPage: paired devices over the network, the Wi-Fi boards get,
// boards on Wi-Fi, Bluetooth, and pairing a phone or a desk panel.
//
// It draws into its section's body (el, in settings.html). The page
// (pages/app.js) passes what it read and the commands:
//   settings    GET /admin/v1/settings
//   devices     GET /admin/v1/devices
//   bt          GET /admin/v1/bluetooth (absent on an older service)
//   openWifi    the board whose Wi-Fi form is open (a board's page has it too)
//   setOpenWifi(id)
//   wifiForm(device, onDone)        that form
//   deviceAction(device, action, body, button, done)  approve, revoke...
//   patch(body, button)     PATCH /admin/v1/settings, then draws again
//   setSettings(settings)   what an answer brought
//   restart(button)         restarts the service
//   busy(button, fn, done), toast(text, bad), reload(...names), redraw(force)
//   force       redraw even while you type in it
// It keeps its own forms: the Wi-Fi being changed and pairing (the form,
// then the code). update(props) draws it with new ones; leave() when
// another page opens; editing() while pairing.

import { h, swap } from '../atoms/dom.js';
import { icon, ico, dot } from '../atoms/icon.js';
import { Button } from '../atoms/Button.js';
import { Chip } from '../atoms/Chip.js';
import { Switch } from '../atoms/Switch.js';
import { PageHead } from '../atoms/PageHead.js';
import { Note } from '../atoms/Note.js';
import { BoardScreen, thumb } from '../atoms/BoardScreen.js';
import { ChoiceGroup } from '../molecules/ChoiceGroup.js';
import { SettingRow } from '../molecules/SettingRow.js';
import { Section } from '../molecules/Section.js';
import { Block } from '../molecules/Block.js';
import { LinkDots } from '../molecules/LinkDots.js';
import { devBoard } from '../rules/boards.js';
import { SCOPES, scopeWords } from '../rules/scopes.js';
import { plural } from '../rules/words.js';
import { ago } from '../rules/time.js';
import * as commands from '../data/commands.js';

const btn = (text, onclick, cls = '', attrs = {}) => Button({ text, onClick: onclick, cls, attrs }).el;
const link = (text, href, cls = '', attrs = {}) => Button({ text, href, cls, attrs }).el;
const chip = (text, cls = '', ic = null, attrs = {}) => Chip({ text, cls, icon: ic, attrs }).el;
const toggle = (label, on, onChange, opts = {}) => Switch({ label, on, onChange, ...opts }).el;
const seg = (label, options, current, onChange, opts = {}) => ChoiceGroup({ label, options, current, onChange, ...opts }).el;
const head = (eyebrow, title, em) => PageHead({ eyebrow, title, em }).el;
const sec = (title, meta, more, ...content) => Section({ title, meta, more, content }).el;
const blk = (...rows) => Block({ rows }).el;
const row = (title, meta, right, opts = {}) => SettingRow({ title, meta, right, ...opts }).el;
const note = (text, cls = '') => Note({ text, cls }).el;
const devScreen = (d, size) => BoardScreen({ board: devBoard(d), size, off: !d.online, kind: d.kind }).el;
const $ = (sel) => document.querySelector(sel);

export function NetworkPage({ el }) {
  const ui = { wifiMain: false, pairing: null };
  let p = {};

  // bluetoothNetwork: whether Bluetooth is on, and what to do when it isn't.
  function bluetoothNetwork() {
    const bt = p.bt;
    if (!bt) return [];
    let title = 'Bluetooth is on';
    let meta = 'Boards use it when there is no cable and no Wi-Fi. New boards can be set up through it.';
    if (!bt.available) {
      title = { none: 'Bluetooth isn\'t available here', unauthorized: 'Bluetooth needs your permission', off: 'Bluetooth is off' }[bt.helper === 'none' ? 'none' : bt.radio] || 'Bluetooth is starting';
      meta = bt.why || '';
    }
    const content = [h('div', { class: 'cards' }, h('div', { class: 'blk fit' }, row(bt.available ? h('span', { class: 'ttl' }, 'Bluetooth ', dot('on', 'on')) : title, bt.available ? null : meta,
      bt.available ? [link('Add a board', '#boards/add', '', { title: 'New boards can be set up over Bluetooth' })] : [chip(bt.radio === 'unauthorized' ? 'Blocked' : 'Off', 'off st')], { pic: ico('bluetooth', bt.available ? 'ok' : '') })))];
    if (bt.radio === 'unauthorized' || (bt.available === false && bt.helper !== 'none' && bt.radio !== 'off')) {
      content.push(note('macOS asks once whether "agents deck Bluetooth" may use Bluetooth. If the answer was no, turn it on in System Settings, Privacy & Security, Bluetooth.'));
    }
    if (bt.lastError) content.push(h('p', { class: 'sub' }, `Last problem: ${bt.lastError}`));
    return [sec('Bluetooth', null, null, ...content)];
  }

  // phones: pairing a phone or a desk panel, and the ones paired.
  function phones(s) {
    const devs = (p.devices?.devices || []).filter((d) => d.kind === 'network');
    const content = [];
    const pairBtn = h('button', { type: 'button', class: 'btn p sm', disabled: !s.networkRunning, 'data-k': 'pair', onclick: () => { ui.pairing = { form: true }; p.redraw(true); $('#pair-name')?.focus(); } }, icon('plus', 14, 2.2), 'Pair a phone or panel');
    pairBtn.title = 'With a one-time code; it sees the deck while it is on your network';
    if (!ui.pairing) content.push(blk(row('Pair a phone or panel', 'With a one-time code', [pairBtn], { pic: ico('phone') })));
    if (!s.networkRunning && !ui.pairing) content.push(note('Turn on Paired devices over the network above to pair one.'));
    if (ui.pairing?.form) {
      const scope = ui.pairing.scope || 'view';
      content.push(h('div', { class: 'blk pad' },
        h('span', { class: 'eyebrow acc2' }, 'Pair a phone or panel'),
        h('div', { class: 'fields' },
          h('div', { class: 'field' }, h('label', { for: 'pair-name' }, 'A name for it'), h('input', { id: 'pair-name', type: 'text', value: ui.pairing.name || 'phone', 'data-k': 'pair-name' })),
          h('div', { class: 'field' }, h('span', { class: 'kl' }, 'It may'), seg('What it may do', SCOPES.slice(0, 2), scope, (v) => { ui.pairing.scope = v; ui.pairing.name = $('#pair-name').value; p.redraw(true); }, { key: 'pair-scope' }))),
        h('div', { class: 'actions' },
          btn('Make a code', async (e) => {
            const r = await p.busy(e.currentTarget, () => commands.pair($('#pair-name').value.trim(), scope));
            if (r) { ui.pairing = { code: r }; p.redraw(true); }
          }, 'p'),
          btn('Cancel', () => { ui.pairing = null; p.redraw(true); }))));
    } else if (ui.pairing?.code) {
      const c = ui.pairing.code;
      const code = String(c.code || '');
      const half = code.length === 6 ? [code.slice(0, 3), code.slice(3)] : [code, ''];
      content.push(h('div', { class: 'blk pad' },
        h('span', { class: 'eyebrow acc2' }, 'Pair a phone or panel · the code'),
        h('div', { class: 'term hot', 'aria-label': 'Pairing details' }, h('div', { class: 'bar' }, h('i', {}), 'pairing · works once, for 2 min'),
          h('div', { class: 'body' },
            h('div', {}, h('span', { class: 'd' }, 'address  '), h('span', { class: 'w' }, c.url)),
            h('div', { class: 'big' }, half[0], half[1] ? ' ' : '', h('span', { class: 'p' }, half[1])),
            h('div', {}, h('span', { class: 'd' }, 'deck  '), c.ca))),
        h('span', { class: 'sub' }, 'Type these in the app on the phone or panel.'),
        h('div', { class: 'actions' }, btn('Done', () => { ui.pairing = null; p.redraw(true); }, 'p'))));
    }
    if (devs.length) {
      content.push(blk(...devs.map((d) => {
        const seen = d.online ? 'seen now' : d.lastSeen ? `seen ${ago(d.lastSeen)}` : 'never connected';
        const right = [d.state === 'revoked' ? chip('Cut off', 'off st') : d.state === 'waiting' ? chip('Waiting', 'fill st') : chip(scopeWords(d.scope), 'acc st')];
        if (d.state === 'waiting') right.push(btn('Approve', (e) => p.deviceAction(d, 'approve', {}, e.currentTarget, `${d.name} approved`), 'p'));
        if (d.state === 'revoked') right.push(btn('Remove', (e) => p.deviceAction(d, 'remove', {}, e.currentTarget, `${d.name} removed`)));
        else right.push(btn('Cut off', (e) => p.deviceAction(d, 'revoke', {}, e.currentTarget, `${d.name} can't connect any more`), 'd', { 'aria-label': `Cut off ${d.name}` }));
        return row(h('a', { href: `#board/${encodeURIComponent(d.id)}` }, d.name), null, right, { below: h('span', { class: 'ldots' }, h('span', { class: `ld ${d.online ? 'on' : 'off'}` }, dot(d.online ? 'on' : 'off', d.online ? 'connected' : 'not connected'), h('span', { class: 'ssid' }, d.online ? 'connected' : seen))), name: true, off: d.state === 'revoked', pic: ico(/panel/i.test(d.model || d.type || '') ? 'panel' : 'phone') });
      })));
    }
    return sec('Phones and panels', devs.length ? `${devs.length} paired` : null, null, ...content);
  }

  function build() {
    const s = p.settings;
    const out = [head('Network', 'No cable', 'needed.')];
    const pending = s.network !== s.networkRunning;
    out.push(h('div', { class: 'cards' }, h('div', { class: 'blk fit' },
      row('Paired devices over the network',
        pending ? `${s.network ? 'On' : 'Off'} after the service restarts.` : 'Encrypted · only devices you paired',
        [pending ? btn('Restart now', (e) => p.restart(e.currentTarget), 'sm') : null,
          toggle('Let paired devices connect over the network', s.network, (on, el) => p.patch({ network: on }, el))],
        { pic: ico('lock') }))));

    const err = h('p', { class: 'sub err', role: 'alert' });
    const editing = !s.wifi?.ssid || ui.wifiMain;
    const wifiCard = h('div', { class: 'cards' }, h('div', { class: 'blk fit' }, row(h('span', { class: 'ssidbig' }, s.wifi?.ssid), null, [
      chip('2.4 GHz', '', null, { title: 'Boards use 2.4 GHz Wi-Fi only' }),
      btn('Change', () => { ui.wifiMain = true; p.redraw(true); $('#ssid')?.focus(); }, 'sm'),
      btn('Forget', (e) => p.patch({ wifi: { forget: true } }, e.currentTarget), 'sm')], { pic: ico('wifi', 'ok') })));
    if (!editing) out.push(sec('Wi-Fi for boards', 'sent to boards on USB or Bluetooth', null, wifiCard));
    else out.push(sec('Wi-Fi for boards', 'sent to boards on USB or Bluetooth', null, h('div', { class: 'blk pad' },
      h('div', { class: 'fields' },
        h('div', { class: 'field' }, h('label', { for: 'ssid' }, 'Network name'), h('input', { id: 'ssid', type: 'text', autocomplete: 'off', value: s.wifi?.ssid || '', 'data-k': 'ssid' })),
        h('div', { class: 'field' }, h('label', { for: 'pw' }, 'Password'), h('input', { id: 'pw', type: 'password', autocomplete: 'new-password', placeholder: s.wifi?.ssid ? 'type it again to change it' : '', 'data-k': 'pw' }))),
      err,
      h('div', { class: 'actions' },
        h('span', { class: 'sub grow' }, '2.4 GHz only.'),
        s.wifi?.ssid ? btn('Cancel', () => { ui.wifiMain = false; p.redraw(true); }) : null,
        btn('Save and send to boards', async (e) => {
          err.textContent = '';
          const b = e.currentTarget;
          b.disabled = true;
          try {
            const r = await commands.settingsPatch({ wifi: { ssid: $('#ssid').value.trim(), password: $('#pw').value, send: true } });
            p.setSettings(r.settings);
            const n = (r.sent || []).length;
            p.toast(n ? `Saved and sent to ${plural(n, 'board')} on USB or Bluetooth` : 'Saved. Boards get it when they\'re plugged in or on Bluetooth.');
            $('#pw').value = '';
            ui.wifiMain = false;
            p.redraw(true);
          } catch (ex) {
            err.textContent = ex.message;
          } finally {
            if (b.isConnected) b.disabled = false;
          }
        }, 'p')))));

    const boards = (p.devices?.devices || []).filter((d) => d.kind === 'serial' && d.state === 'active');
    const onWifi = boards.filter((d) => d.wifi?.state === 'connected' || d.connection === 'wifi').length;
    const rows = boards.map((d) => {
      const right = [];
      const inHand = d.connection === 'usb' || d.connection === 'bluetooth';
      if (inHand && d.canWifi !== false && p.openWifi !== d.id) {
        if (s.wifi?.ssid && (d.wifi?.own || !d.wifi?.ssid)) {
          right.push(btn('Send Wi-Fi', (e) => p.deviceAction(d, 'wifi', { useDefault: true }, e.currentTarget, (r) => r?.message || 'Sent'), 'sm', { title: `Send ${s.wifi.ssid} to it` }));
        }
        right.push(btn('Change Wi-Fi', () => { p.setOpenWifi(d.id); p.redraw(true); $(`#ssid-${CSS.escape(d.id)}`)?.focus(); }, 'sm', { title: 'Give it another network' }));
      } else if (!d.online) right.push(chip('Offline', 'off st', 'offline', { title: d.canWifi !== false ? 'Plug it in to change its Wi-Fi' : null }));
      return row(h('a', { href: `#board/${encodeURIComponent(d.id)}` }, d.name), null, right, { cls: 'fixr', name: true, off: !d.online, below: LinkDots({ device: d }).el, pic: thumb(devScreen(d, 'xs')), extra: p.openWifi === d.id ? p.wifiForm(d, () => p.reload('devices')) : null });
    });
    if (!rows.length) rows.push(h('div', { class: 'row thin' }, h('span', { class: 'txt dim' }, 'No boards yet.')));
    out.push(sec('Boards on Wi-Fi', boards.length ? `${onWifi} of ${boards.length}` : null, ['Boards', '#boards'], blk(...rows)));

    out.push(...bluetoothNetwork());
    out.push(phones(s));
    return out;
  }

  function update(props) {
    p = props;
    swap(el, build, props.force);
  }
  const leave = () => { ui.wifiMain = false; };
  const editing = () => !!ui.pairing;
  return { el, update, leave, editing };
}
