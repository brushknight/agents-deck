// AboutPage: which agents deck this is and how it was installed, where its
// source, documentation and web flasher are, and what agentctl says in a
// terminal.
//
// It draws into its section's body (el, in settings.html). The page
// (pages/app.js) passes what it read:
//   system      GET /admin/v1/system
//   update      GET /admin/v1/update
//   agents      the deck's agents
//   connected   the service answers
//   force       redraw even while you type in it
// update(props) draws it with new ones.

import { h, swap } from '../atoms/dom.js';
import { icon } from '../atoms/icon.js';
import { critter } from '../atoms/sprite.js';
import { Chip } from '../atoms/Chip.js';
import { Terminal, prompt } from '../molecules/Terminal.js';
import { appUpdate } from '../rules/updates.js';
import { plural } from '../rules/words.js';

// How each install kind reads, and each platform.
const KINDS = { app: 'the app', windows: 'the Windows installer', deb: 'a .deb package', zip: 'agentctl.exe from the .zip', archive: 'install.sh', source: 'built from source' };
const OS = { darwin: 'macOS', linux: 'Linux', windows: 'Windows' };

const lk = (href, title, sub) => h('a', { class: 'lk', href, rel: 'noreferrer', target: '_blank' }, h('span', { class: 'lki' }, icon('out', 16)), h('span', { class: 'serif' }, title), h('span', { class: 'sub' }, sub));

function build(p) {
  const sys = p.system || {};
  const u = p.update || {};
  const os = OS[(sys.platform || '').split('/')[0]] || sys.platform || '';
  const newer = u.version && u.version !== sys.version && appUpdate(u);
  const agents = (p.agents || []).filter((a) => a.status !== 'exited').length;
  return [
    h('header', { class: 'abouthd' }, h('span', { class: 'aboutspr' }, critter({ hat: { shape: 'propeller', color: 'blue' }, spin: true, cut: '#1A1A18', centre: true })),
      h('div', { class: 'hd' }, h('span', { class: 'eyebrow acc' }, 'About'), h('h1', {}, 'Your agents, on a ', h('em', {}, 'deck.')),
        h('div', { class: 'actions' }, h('span', { class: 'nm' }, `agents deck ${sys.version || ''}`), h('span', { class: 'sub' }, `${os} · installed with ${KINDS[sys.install] || sys.install || 'unknown'}`),
          newer ? Chip({ text: `${u.version} is the latest`, cls: 'acc' }).el : null, newer ? h('a', { class: 'btn link small', href: '#updates' }, 'See the update →') : null))),
    h('div', { class: 'lks' },
      lk('https://github.com/brushknight/agents-deck', 'Source and issues', 'github.com/brushknight/agents-deck · the licence'),
      lk('https://github.com/brushknight/agents-deck/tree/main/docs', 'Documentation', 'How the deck, boards and API work.'),
      lk('https://agents-deck.sh/#boards', 'The web flasher', 'Firmware on a board from Chrome or Edge.')),
    Terminal({
      bar: 'In a terminal',
      lines: [
        prompt('agentctl version'),
        h('div', { class: 'd' }, `agentctl ${sys.version || ''}`),
        prompt('agentctl status'),
        h('div', { class: 'd' }, p.connected ? h('span', { class: 'okc' }, 'running') : h('span', { class: 'badc' }, 'not answering'), ` · ${plural(agents, 'agent')} · ${sys.boards?.online ?? 0} of ${sys.boards?.total ?? 0} boards`),
      ],
    }).el,
  ];
}

export function AboutPage({ el }) {
  function update(props) {
    swap(el, () => build(props), props.force);
  }
  return { el, update };
}
