// StartPage: start an agent in a project: the project, its folder, what it
// runs, the Claude account, a first prompt, and where it lands on the deck;
// or put a Claude session running elsewhere on the deck.
//
// It draws into its section's body (el, in settings.html). The page
// (pages/app.js) passes what it read and the commands:
//   arg         the address's argument: <slot>/<project>, both optional
//   projects    GET /admin/v1/projects
//   accounts    the Claude accounts (GET /admin/v1/agents)
//   live        GET /v1/live: sessions not on the deck
//   spots       spots on a page of the deck
//   deckNow()   the deck's agents as read last
//   miniDeck(page, current, landing)   the deck in small
//   busy(button, fn, done), toast(text, bad), reload(...names), redraw(force)
//   go(hash)    opens another address (the page has the address)
//   force       redraw even while you type in it
// It keeps the form while it is open. update(props) draws it with new
// ones; leave() when another page opens.

import { h, swap } from '../atoms/dom.js';
import { icon } from '../atoms/icon.js';
import { projectFace } from '../atoms/sprite.js';
import { Button } from '../atoms/Button.js';
import { Note } from '../atoms/Note.js';
import { ChoiceGroup } from '../molecules/ChoiceGroup.js';
import { SettingRow } from '../molecules/SettingRow.js';
import { Section } from '../molecules/Section.js';
import { Block } from '../molecules/Block.js';
import { TOOL_NAMES } from '../rules/agent.js';
import { plural } from '../rules/words.js';
import { ago } from '../rules/time.js';
import { lastPart } from '../rules/projects.js';
import * as commands from '../data/commands.js';

const btn = (text, onclick, cls = '', attrs = {}) => Button({ text, onClick: onclick, cls, attrs }).el;
const link = (text, href, cls = '', attrs = {}) => Button({ text, href, cls, attrs }).el;
const seg = (label, options, current, onChange, opts = {}) => ChoiceGroup({ label, options, current, onChange, ...opts }).el;
const sec = (title, meta, more, ...content) => Section({ title, meta, more, content }).el;
const blk = (...rows) => Block({ rows }).el;
const row = (title, meta, right, opts = {}) => SettingRow({ title, meta, right, ...opts }).el;
const note = (text, cls = '') => Note({ text, cls }).el;
const $ = (sel) => document.querySelector(sel);

export function StartPage({ el }) {
  let form = null; // the form while it is open: { slot, project, tool, account, prompt, folder }
  let p = {};

  function build() {
    const [slotStr, nameArg] = p.arg.split('/');
    const slot = slotStr === '' || slotStr === undefined ? null : Number(slotStr);
    const projects = p.projects?.projects || [];
    const accs = p.accounts || [];
    const st = form && form.slot === slot ? form : (form = { slot, project: decodeURIComponent(nameArg || '') || projects[0]?.name || '', tool: '', account: '', prompt: '', folder: '' });
    const pr = projects.find((x) => x.name === st.project) || null;
    const pfs = pr ? (pr.folders?.length ? pr.folders : [pr.folder]) : [];
    const folder = pfs.includes(st.folder) ? st.folder : pfs[0] || '';
    const tool = st.tool || pr?.tool || 'claude';
    const account = st.account || pr?.account || (accs.find((x) => x.default) || {}).name || '';
    const back = h('div', { class: 'crumbs' }, h('a', { class: 'btn link', href: '#home' }, icon('back', 14), 'Deck'), h('span', { class: 'kl' }, '/ Start an agent'));
    const main = h('div', { class: 'agentmain' }, h('h1', { class: 'sm' }, 'Start an ', h('em', {}, 'agent.')));
    if (!projects.length) {
      main.append(h('p', { class: 'txt' }, 'Agents start in a project: a folder of yours, with the tool and account they use. Add one in Agents first.'),
        h('div', { class: 'actions' }, link('Add a project', '#agents/projects', 'p'), link('Cancel', '#home')));
    } else {
      const radios = h('div', { class: 'qlist', role: 'radiogroup', 'aria-label': 'Project' }, projects.map((x) => {
        const on = x.name === st.project;
        return h('button', { type: 'button', class: `rrow pick2${on ? ' on' : ''}`, role: 'radio', 'aria-checked': on ? 'true' : 'false', 'data-k': `sp-${x.name}`,
          onclick: () => { st.project = x.name; st.tool = ''; st.account = ''; st.folder = ''; st.prompt = $('#fp')?.value || st.prompt; p.redraw(true); } },
        projectFace(x), h('span', { class: 'grow' }, h('span', { class: 'nm' }, x.name), h('span', { class: 'sub' }, `${x.folders?.length > 1 ? plural(x.folders.length, 'folder') : x.folder}${x.tool ? ` · ${TOOL_NAMES[x.tool]}` : ''}`)));
      }));
      const err = h('p', { class: 'sub err', role: 'alert' });
      const keep = () => { st.prompt = $('#fp')?.value ?? st.prompt; };
      main.append(sec('Project', null, ['Manage projects', '#agents/projects'], radios),
        pfs.length > 1 ? h('div', { class: 'field' }, h('span', { class: 'kl' }, 'Folder'),
          seg('Folder', pfs.map((x) => ({ value: x, text: lastPart(x) })), folder, (v) => { keep(); st.folder = v; p.redraw(true); }, { key: 'st-folder' })) : '',
        h('div', { class: 'fields' },
          h('div', { class: 'field' }, h('span', { class: 'kl' }, 'Runs'), seg('Runs', [{ value: 'claude', text: 'Claude Code' }, { value: 'codex', text: 'Codex' }, { value: 'shell', text: 'Shell' }], tool, (v) => { keep(); st.tool = v; p.redraw(true); }, { key: 'st-tool' })),
          tool === 'claude' && accs.length ? h('div', { class: 'field' }, h('span', { class: 'kl' }, 'Claude account'), seg('Claude account', accs.map((x) => ({ value: x.name, text: x.name })), account, (v) => { keep(); st.account = v; p.redraw(true); }, { key: 'st-acc' })) : null),
        h('div', { class: 'field' }, h('label', { for: 'fp' }, 'First prompt, if you like'), h('textarea', { id: 'fp', class: 'ta', maxlength: '4000', 'data-k': 'fp', oninput: (e) => { st.prompt = e.currentTarget.value; } }, st.prompt)),
        err,
        h('div', { class: 'actions' },
          btn('Start', async (e) => {
            err.textContent = '';
            keep();
            const b = e.currentTarget;
            b.disabled = true;
            try {
              const r = await commands.projectStart(pr.name, { prompt: st.prompt, tool, account: tool === 'claude' ? account : '', folder });
              form = null;
              if (slot != null && r?.id) {
                for (let i = 0; i < 20 && !p.deckNow().some((x) => x.id === r.id); i++) { await new Promise((res) => setTimeout(res, 250)); await p.reload('state'); }
                await commands.agentMove(r.id, slot).catch(() => null);
              }
              p.toast(`Started in ${pr.name}`);
              p.go(r?.id ? `#agent/${encodeURIComponent(r.id)}` : '#home');
            } catch (ex) {
              err.textContent = ex.message;
            } finally {
              if (b.isConnected) b.disabled = false;
            }
          }, 'p', { disabled: !pr || p.projects?.canStart === false, 'data-k': 'st-go' }),
          link('Cancel', '#home'),
          pr ? h('span', { class: 'term cmd' }, h('span', { class: 'p' }, '$ '), `agentctl new ${folder}`) : null),
        p.projects?.canStart === false ? note('This service can\'t start agents (demo mode).') : '');
    }
    const live = (p.live?.sessions || []).filter((x) => !x.onBoard);
    if (live.length) {
      main.append(sec('Or add a Claude session', `${live.length} running elsewhere`, null, blk(...live.map((x) => row(x.title || x.folder || 'Claude session', `${x.background ? 'in the background' : 'in a terminal'} · started ${ago(x.started)}`, [
        btn('Add', (e) => p.busy(e.currentTarget, async () => {
          await commands.liveAdd(x.sessionId, slot);
          await p.reload('state');
          p.go('#home');
        }, 'Added to the deck'), '', { 'aria-label': `Add ${x.title || x.folder || 'this session'} to the deck` }),
      ], { name: true })))));
    }
    const page = slot != null ? Math.floor(slot / p.spots) : 0;
    const side = h('div', { class: 'agentside' }, h('span', { class: 'kl' }, 'It lands here'), p.miniDeck(page, null, slot ?? -1),
      h('span', { class: 'sub' }, slot != null ? `Page ${page + 1}, spot ${slot % p.spots + 1}. The free spot you clicked.` : 'The first free spot.'));
    return [back, h('div', { class: 'deckrow' }, main, side)];
  }

  function update(props) {
    p = props;
    swap(el, build, props.force);
  }
  const leave = () => { form = null; };
  return { el, update, leave };
}
