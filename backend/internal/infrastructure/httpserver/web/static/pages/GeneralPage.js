// GeneralPage: how the deck starts (at login, bringing agents back),
// notifications, and the agentctl command and the deck in a browser.
//
// It draws into its section's body (el, in settings.html). The page
// (pages/app.js) reads the settings and passes them in; every change goes
// back through the commands it passes:
//   settings    GET /admin/v1/settings
//   platform    the service's platform (darwin/arm64...)
//   agents      the deck's agents (a waiting one is the sample notification)
//   inApp       the page is in the agents deck app
//   confirmOff  turning off Start when I log in waits for a second answer
//   drawFace(el, agent, pose)   an agent's face (its pet or its critter)
//   onConfirmOff(on, redraw)    asks for, or drops, that second answer
//   onPatch(body, button)       PATCH /admin/v1/settings
//   onCli(install, button)      installs or removes the agentctl command
//   onOpenBrowser()             the deck in a browser, from the app
//   force       redraw even while you type in it
// update(props) draws it with new ones.

import { h, swap } from '../atoms/dom.js';
import { ico } from '../atoms/icon.js';
import { setSprite, petNode } from '../atoms/sprite.js';
import { Button } from '../atoms/Button.js';
import { Switch } from '../atoms/Switch.js';
import { PageHead } from '../atoms/PageHead.js';
import { ChoiceGroup } from '../molecules/ChoiceGroup.js';
import { SettingRow } from '../molecules/SettingRow.js';
import { Section } from '../molecules/Section.js';
import { Block } from '../molecules/Block.js';
import { agentName, askOf } from '../rules/agent.js';

// Agent pets can't be turned off for now: General hides the switch (the
// service treats them as on). true brings the switch back.
const PETS_SWITCH = false;

const row = (title, meta, right, opts) => SettingRow({ title, meta, right, ...opts }).el;
const blk = (...rows) => Block({ rows }).el;
const sec = (title, meta, ...content) => Section({ title, meta, content }).el;
const btn = (text, onClick, cls = '', attrs = {}) => Button({ text, onClick, cls, attrs }).el;
const toggle = (label, on, onChange, opts = {}) => Switch({ label, on, onChange, ...opts }).el;
const choice = (label, options, current, onChange) => ChoiceGroup({ label, options, current, onChange }).el;

function startRows(p) {
  const s = p.settings;
  const start = [];
  const login = 'Start when I log in';
  if (s.startAtLogin === null || s.startAtLogin === undefined) {
    start.push(row(login, 'This computer can\'t start it at login. Start the service in a terminal:', [toggle(login, false, () => {}, { disabled: true })],
      { name: true, pic: ico('power'), below: h('span', { class: 'term inl' }, h('span', { class: 'p' }, '$ '), h('span', { class: 'w' }, 'agentctl serve')) }));
  } else if (p.confirmOff) {
    start.push(h('div', { class: 'row tint top' }, ico('power'), h('div', { class: 'grow' }, h('span', { class: 'eyebrow acc2' }, 'Turning off Start when I log in'),
      h('p', { class: 'txt' }, 'This also stops the service now. Boards show ', h('span', { class: 'mono' }, 'waiting for the deck'), ' until it starts again.')),
    h('div', { class: 'r' }, btn('Keep it on', () => p.onConfirmOff(false), '', { 'data-k': 'login-keep' }),
      btn('Turn off and stop', (e) => { p.onConfirmOff(false, false); p.onPatch({ startAtLogin: false }, e.currentTarget); }, 'd'))));
  } else {
    let what = 'The service. Without it, boards show "waiting for the deck".';
    if (s.trayAtLogin !== undefined) what = 'The service and the tray icon.';
    else if ((p.platform || '').startsWith('darwin')) what = 'The service. To open the app at login too, add agents deck in System Settings, General, Login Items.';
    start.push(row(login, s.loginNote ? `${s.loginNote}.` : what, [toggle(login, s.startAtLogin, (on, el) => {
      if (!on) { p.onConfirmOff(true); p.focus('login-keep'); return; }
      p.onPatch({ startAtLogin: true }, el);
    })], { name: true, pic: ico('power') }));
  }
  start.push(row('After a restart, bring agents back', 'The ones the deck started, where they stopped.', [
    choice('Bring agents back after a restart', [{ value: 'ask', text: 'Ask me' }, { value: 'auto', text: 'Automatically' }], s.restore, (v) => p.onPatch({ restore: v })),
  ], { name: true, pic: ico('restart') }));
  return start;
}

function notifyBlock(p) {
  const s = p.settings;
  const sample = (p.agents || []).find((a) => a.status === 'waiting');
  const face = h('span', { class: 'face dk' });
  face.style.setProperty('--body', '#FF4D00');
  face.style.setProperty('--cut', '#141412');
  const spr = h('span', { class: 'spr c' });
  if (sample) p.drawFace(spr, sample, 'wait');
  else setSprite(spr, 'wait', 'claude', { shape: 'top hat', color: 'yellow' }, { bubble: false });
  face.append(spr);
  return blk(
    h('div', { class: 'row notif' }, face, h('div', { class: 'grow' }, h('span', { class: 'nm' }, `${sample ? agentName(sample) : 'An agent'} needs you`), h('span', { class: 'sub' }, `${sample ? askOf(sample).q : 'Allow bash?'} · now`))),
    h('div', { class: 'row' },
      h('div', { class: 'field' }, h('span', { class: 'kl' }, 'Tell me'), choice('Notifications', [
        { value: 'off', text: 'Never' }, { value: 'attention', text: 'When one needs me' }, { value: 'finished', text: 'Also when done' },
      ], s.notifications, (v) => p.onPatch({ notifications: v }))),
      h('div', { class: 'field' }, h('span', { class: 'kl' }, 'Sound'), h('div', { class: 'actions' },
        toggle('Play a sound', s.sound, (on, el) => p.onPatch({ sound: on }, el), { disabled: s.notifications === 'off' }),
        h('span', { class: 'sub' }, 'Off while notifications are off.')))));
}

function termBlock(p) {
  const cli = p.settings.cli || {};
  const cliBtn = cli.canChange
    ? btn(cli.installed ? 'Remove' : 'Install', (e) => p.onCli(!cli.installed, e.currentTarget), cli.installed ? '' : 'p')
    : null;
  const termChip = (...kids) => h('span', { class: 'term tchip', 'aria-hidden': 'true' }, ...kids);
  return blk(
    row('The agentctl command', cli.installed ? `Installed${cli.path ? ` at ${cli.path}` : ''}. Type agentctl in any terminal to start and list agents.` : 'Not installed. Install it to start and list agents from any terminal.', [cliBtn],
      { name: true, pic: termChip(h('span', { class: 'p' }, '$ '), h('span', { class: 'w' }, 'agentctl')) }),
    row('The deck in your browser', 'The same app, on this computer only.', [
      p.inApp ? btn('Open in browser', () => p.onOpenBrowser()) : h('a', { class: 'btn sm', href: '/', target: '_blank', rel: 'noreferrer' }, 'Open in a new tab'),
    ], { name: true, pic: termChip('127.0.0.1') }));
}

function petRows(p) {
  const s = p.settings;
  const pets = [];
  if (s.pets !== undefined && PETS_SWITCH) { // an older service has no pets
    const sampleHat = (p.agents || []).find((a) => a.hat)?.hat || { shape: 'top hat', color: 'yellow' };
    const pic = h('span', { class: 'face petpic' }, h('span', { class: 'spr pet' }, petNode({ stage: 'grown', mood: 'fed', ate: 400000, hat: sampleHat }, { hat: sampleHat, still: true }).node));
    pets.push(row('Agent pets', 'Every agent gets a pet in place of its critter. It hatches from an egg, eats the agent\'s tokens and grows a level at a time; left alone it gets hungry, and after a week it hibernates until the agent works again. Pets never use tokens of their own: it is all counted from the agent\'s numbers.',
      [toggle('Agent pets', s.pets, (on, el) => p.onPatch({ pets: on }, el))], { name: true, pic }));
  }
  return pets;
}

export function GeneralPage({ el }) {
  // focus: a control of the page by its data-k, after a redraw.
  const focus = (k) => el.querySelector(`[data-k="${k}"]`)?.focus();
  function build(p) {
    const start = startRows(p);
    const notify = notifyBlock(p);
    const term = termBlock(p);
    const pets = petRows(p);
    return [
      PageHead({ eyebrow: 'General', title: 'How the deck', em: 'starts.' }).el,
      sec('Starting', null, blk(...start)),
      pets.length ? sec('Agent pets', 'on by default', blk(...pets)) : null,
      sec('Notifications', 'a click opens the agent', notify),
      sec('For the terminal and the browser', null, term),
    ];
  }
  function update(props) {
    swap(el, () => build({ ...props, focus }), props.force);
  }
  return { el, update };
}
