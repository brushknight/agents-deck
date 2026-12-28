// AgentsPage: where agents come from: the tools on this computer, projects
// (the folders agents start in), Claude sessions started elsewhere,
// accounts, MCP access and what the deck does when the computer is busy.
//
// It draws into its section's body (el, in settings.html). The page
// (pages/app.js) passes what it read and the commands:
//   agents      GET /admin/v1/agents: tools, accounts, colours
//   settings    GET /admin/v1/settings
//   live, liveError         GET /v1/live, or why it couldn't be read
//   projects, projectsError GET /admin/v1/projects (an older service has none)
//   machines                GET /admin/v1/machines: a project's folders on
//                           the other machines show under it, by machine
//   mcp, mcpError           GET /admin/v1/mcp (an older service has none)
//   deck        the deck's agents
//   cpu, self, machine, platform, readTop   what CpuGuard draws from
//   notProjects             folders you said aren't projects (this browser)
//   onNotProject(cwd)       adds one
//   drawFace(el, agent, pose)   an agent's face (its pet or its critter)
//   busy(button, fn, done)  runs fn with the button busy; a problem is a toast
//   toast(text, bad), reload(...names), redraw(force)
//   copy(text, what)        copies (the page has the clipboard)
//   patch(body, button)     PATCH /admin/v1/settings, then draws again
//   setSettings(settings), setCpu(cpu)   what an answer brought
//   force       redraw even while you type in it
// It keeps its own forms: a project being added or edited, a project's
// day, a new MCP token and the CPU schedule being edited.
// update(props) draws it with new ones; leave() when another page opens;
// editing() while a form is open (the timer leaves the page alone);
// loadToday() reads the open project's day.

import { h, swap } from '../atoms/dom.js';
import { icon } from '../atoms/icon.js';
import { critter, projectFace } from '../atoms/sprite.js';
import { Button } from '../atoms/Button.js';
import { Chip } from '../atoms/Chip.js';
import { Switch } from '../atoms/Switch.js';
import { PageHead } from '../atoms/PageHead.js';
import { Select } from '../atoms/Select.js';
import { ChoiceGroup } from '../molecules/ChoiceGroup.js';
import { SettingRow } from '../molecules/SettingRow.js';
import { Section } from '../molecules/Section.js';
import { Block } from '../molecules/Block.js';
import { McpAccess } from '../organisms/McpAccess.js';
import { CpuGuard } from '../organisms/CpuGuard.js';
import { HAT_COLORS, HAT_COLOR_NAMES, HAT_SHAPES } from '../art/hats.js';
import { TOOL_NAMES } from '../rules/agent.js';
import { plural } from '../rules/words.js';
import { ago } from '../rules/time.js';
import { tilde } from '../rules/formats.js';
import { projFolders, inProject, lastPart } from '../rules/projects.js';
import * as queries from '../data/queries.js';
import { MachineLetter } from '../atoms/MachineLetter.js';
import { machineInfo } from '../rules/machines.js';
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
const pickSel = (label, options, current, onChange, key, opts = {}) => Select({ label, options, current, onChange, key, disabled: opts.disabled, empty: opts.empty }).el;
const $ = (sel) => document.querySelector(sel);

// toolChip: is it connected, found, missing or off.
function toolChip(t) {
  const st = t.state || (t.on ? (t.agents ? 'connected' : t.found ? 'found' : 'missing') : 'off');
  const n = t.id === 'codex' ? plural(t.agents, 'session') : plural(t.agents, 'agent');
  switch (st) {
    case 'connected': return chip(n, 'ok st', 'check');
    case 'found': return chip('Found', 'ok st', 'check');
    case 'off': return chip('Turned off', 'off st');
    default: return chip('Not found', 'off st');
  }
}

function toolLine(t) {
  const st = t.state || '';
  if (st === 'found') return t.id === 'tmux' ? 'for agents you start here' : 'none on the deck';
  if (st === 'missing' || (!st && !t.found)) return 'install it to add it';
  if (st === 'off') return 'turned off in config.json';
  return t.detail || '';
}

// mins: "45 min", "2 h 5 min".
const mins = (m) => (m < 60 ? `${m} min` : `${Math.floor(m / 60)} h${m % 60 ? ` ${m % 60} min` : ''}`);
const DAY_ST = { running: ['working', 'acc'], waiting: ['needs you', 'fill'], error: ['error', 'bad'], idle: ['idle', 'off'], starting: ['starting', 'off'], exited: ['ended', 'off'] };

export function AgentsPage({ el }) {
  // The page's own forms (see above).
  const ui = { projForm: null, openProject: '', today: null, mcpNew: null, sched: null };
  let p = {};

  function projectForm(accs) {
    const f = ui.projForm;
    const editing = f.orig;
    const err = h('p', { class: 'sub err', role: 'alert' });
    if (!f.folders?.length) f.folders = [f.folder || ''];
    const keep = () => { f.name = $('#pj-name')?.value ?? f.name; f.folders = f.folders.map((x, i) => $(`#pj-folder-${i}`)?.value ?? x); };
    const hat = f.hat || null;
    const shapeOpts = [{ value: '', text: 'The folder\'s own' }, ...HAT_SHAPES.map((x) => ({ value: x, text: x }))];
    const colors = HAT_COLOR_NAMES.map((color) => {
      const b = h('button', { type: 'button', class: 'colsw', role: 'radio', 'aria-checked': hat && hat.color === color ? 'true' : 'false', 'aria-label': `Colour: ${color}`, title: color, disabled: !hat,
        onclick: () => { keep(); f.hat = { shape: hat.shape, color }; p.redraw(true); } });
      b.style.background = HAT_COLORS[color][0];
      return b;
    });
    const save = async (e) => {
      keep();
      err.textContent = '';
      const b = e.currentTarget;
      b.disabled = true;
      const body = { name: f.name, folders: f.folders.map((x) => x.trim()).filter(Boolean), tool: f.tool || '', account: f.tool && f.tool !== 'claude' ? '' : (f.account || ''), hat: f.hat || null };
      try {
        const r = editing ? await commands.projectUpdate(editing, body) : await commands.projectCreate(body);
        // Agents in a project wear its hat: it is each of its folders' hat.
        if (r?.hat) for (const folder of projFolders(r)) await commands.folderHat(folder, r.hat).catch(() => null);
        ui.projForm = null; ui.openProject = '';
        await p.reload('projects');
        p.toast(editing ? 'Saved' : `Added ${r.name}`);
        p.redraw(true);
      } catch (ex) { err.textContent = ex.message; } finally { if (b.isConnected) b.disabled = false; }
    };
    return h('div', { class: 'blk pad' },
      h('span', { class: 'eyebrow acc2' }, editing ? `Edit ${editing}` : 'New project'),
      h('div', { class: 'fields' },
        h('div', { class: 'field' }, h('label', { for: 'pj-name' }, 'Name'), h('input', { id: 'pj-name', type: 'text', value: f.name || '', maxlength: '40', autocomplete: 'off', 'data-k': 'pj-name' }))),
      h('div', { class: 'field' }, h('span', { class: 'kl' }, f.folders.length > 1 ? 'Folders · new agents start in the first' : 'Folder'),
        h('div', { class: 'folders' }, ...f.folders.map((x, i) => h('div', { class: 'folderrow' },
          h('label', { for: `pj-folder-${i}`, class: 'sr' }, `Folder ${i + 1}`),
          h('input', { id: `pj-folder-${i}`, type: 'text', value: x || '', placeholder: i ? '~/dev/my-app-server' : '~/dev/my-app', autocomplete: 'off', spellcheck: 'false', 'data-k': `pj-folder-${i}` }),
          f.folders.length > 1 ? h('button', { type: 'button', class: 'btn sm icon', title: 'Remove this folder', 'aria-label': `Remove folder ${i + 1}`, onclick: () => { keep(); f.folders.splice(i, 1); p.redraw(true); } }, icon('x', 14)) : null)),
        f.folders.length < 20 ? h('button', { type: 'button', class: 'btn sm link', 'data-k': 'pj-folder-add', onclick: () => { keep(); f.folders.push(''); p.redraw(true); $(`#pj-folder-${f.folders.length - 1}`)?.focus(); } }, icon('plus', 12, 2.2), 'Add a folder') : null)),
      h('div', { class: 'fields' },
        h('div', { class: 'field' }, h('span', { class: 'kl' }, 'Runs'), seg('Runs', [{ value: '', text: 'Claude Code' }, { value: 'codex', text: 'Codex' }, { value: 'shell', text: 'Shell' }], f.tool === 'claude' ? '' : (f.tool || ''), (v) => { keep(); f.tool = v; p.redraw(true); }, { key: 'pj-tool' })),
        (!f.tool || f.tool === 'claude') && accs.length ? h('div', { class: 'field' }, h('span', { class: 'kl' }, 'Claude account'),
          seg('Claude account', [{ value: '', text: 'Default' }, ...accs.map((x) => ({ value: x.name, text: x.name }))], f.account || '', (v) => { keep(); f.account = v; p.redraw(true); }, { key: 'pj-acc' })) : null),
      h('div', { class: 'fields' },
        h('div', { class: 'field' }, h('span', { class: 'kl' }, 'Hat'), h('div', { class: 'actions' },
          pickSel('Hat', shapeOpts, hat ? hat.shape : '', (v) => { keep(); f.hat = v ? { shape: v, color: (hat && hat.color) || 'blue' } : null; p.redraw(true); }, 'pj-hat'),
          h('span', { class: 'hatprev dk' }, critter({ pose: 'hi', bot: f.tool === 'codex', hat, body: '#FF4D00', cut: '#222220', centre: true })))),
        h('div', { class: 'field' }, h('span', { class: 'kl' }, 'Colour'), h('div', { class: 'hatrow', role: 'radiogroup', 'aria-label': 'Hat colour' }, colors))),
      err,
      h('div', { class: 'actions' }, btn(editing ? 'Save' : 'Add the project', save, 'p', { 'data-k': 'pj-save' }),
        btn('Cancel', () => { ui.projForm = null; ui.openProject = ''; p.redraw(true); }),
        editing ? h('span', { class: 'sp' }) : null,
        editing ? btn('Remove', (e) => p.busy(e.currentTarget, async () => {
          await commands.projectRemove(editing);
          ui.projForm = null; ui.openProject = '';
          await p.reload('projects'); p.redraw(true);
        }, `Removed ${editing}`), 'd') : null));
  }

  // ---- a project's day: its folders, the agents in each now, and the time they worked today

  async function loadToday() {
    const id = ui.today?.id;
    if (!id) return;
    try {
      const day = await queries.projectToday(id);
      if (ui.today?.id === id) ui.today = { id, day };
    } catch (e) {
      if (ui.today?.id === id && e.status !== queries.STALE_VIEW) ui.today = { id, day: ui.today.day, err: e.message };
    }
  }

  function projectDay(pr) {
    const t = ui.today;
    if (!t.day) return t.err ? h('p', { class: 'pday sub err', role: 'alert' }, t.err) : h('p', { class: 'pday sub' }, 'Loading today…');
    const fs = t.day.folders || [];
    const top = Math.max(...fs.map((f) => f.activeMin), 1);
    const total = fs.reduce((n, f) => n + f.activeMin, 0);
    return h('div', { class: 'pday', role: 'region', 'aria-label': `${pr.name} today` },
      h('p', { class: 'sub' }, `Today since midnight: ${mins(total)} at work. Time counts while an agent is working; waiting for you and idle don't.`),
      ...fs.map((f) => {
        const bar = h('div', { class: 'bar', role: 'img', 'aria-label': `${mins(f.activeMin)} today` }, h('div', {}));
        bar.firstChild.style.width = `${Math.round((f.activeMin / top) * 100)}%`;
        return h('div', { class: 'pdrow' },
          h('span', { class: 'pdf', title: f.path }, lastPart(f.folder)),
          h('div', { class: 'pda' }, f.agents.length ? f.agents.map((a) => {
            const [word, cls] = DAY_ST[a.status] || [a.status, 'off'];
            return h('a', { class: 'pdag', href: `#agent/${encodeURIComponent(a.id)}` },
              h('span', { class: 'pdn' }, h('span', { class: 'nm', title: a.name }, a.name),
                a.worktree ? h('span', { class: 'sub', title: a.worktree }, `worktree ${a.worktree.split('/').pop()}`) : null),
              chip(word, cls, 'dot'));
          }) : h('span', { class: 'sub' }, f.activeMin ? 'no agents now' : 'no agents today')),
          h('div', { class: 'pdt' }, bar, h('span', { class: 'sub' }, mins(f.activeMin))));
      }));
  }

  // elsewhere: a project's folders on the other machines of the workspace,
  // a line per machine with its letter: "H home-1: web, api".
  function elsewhere(pr) {
    const by = new Map();
    for (const f of pr.elsewhere || []) by.set(f.machine, [...(by.get(f.machine) || []), f.folder]);
    if (!by.size) return null;
    return h('span', { class: 'pjel' }, [...by].map(([m, folders]) => {
      const info = machineInfo(p.machines, p.deck, m);
      return h('span', { class: 'sub pjelm', title: folders.join('\n') }, MachineLetter({ name: m, color: info.color, off: !info.reachable, size: 'sm' }).el, ` ${m}: ${folders.map(lastPart).join(', ')}`);
    }));
  }

  function projectsSection(accs) {
    if (p.projectsError || !p.projects) return null; // an older service has no projects
    const list = p.projects.projects || [];
    const agents = p.deck;
    const content = [h('div', { class: 'intro' }, h('p', { class: 'txt' }, 'What your agents work on: one or more folders each (an app, its website, its server). Start agents in one from Home; agents in a project share its hat.'),
      ui.projForm ? null : h('button', { type: 'button', class: 'btn p', 'data-k': 'pj-add', onclick: () => { ui.projForm = { tool: '', account: '' }; ui.openProject = 'new'; p.redraw(true); $('#pj-name')?.focus(); } }, icon('plus', 14, 2.2), 'Add a project'))];
    if (ui.projForm) content.push(projectForm(accs));
    const rows = list.map((pr) => {
      const n = agents.filter((a) => inProject(a, pr)).length;
      const fs = (pr.folders?.length ? pr.folders : [pr.folder]).filter(Boolean);
      const acc = accs.find((x) => x.name === pr.account);
      const accChip = pr.account ? h('span', { class: 'chip st' }, h('i', { 'aria-hidden': 'true' }), pr.account) : h('span', { class: 'chip st off' }, 'Default account');
      if (acc) accChip.firstChild.style.background = (HAT_COLORS[acc.color] || HAT_COLORS.ink)[0];
      const open = ui.today?.id === pr.id;
      const here = fs.length > 1 ? fs.map(lastPart).join(', ') : fs.length ? pr.folder : (pr.elsewhere || []).length ? 'no folder on this machine' : '';
      return row(pr.name, `${here ? `${here} · ` : ''}${n ? plural(n, 'agent') : 'no agents'}`, [
        chip(TOOL_NAMES[pr.tool || 'claude'], 'st'), !pr.tool || pr.tool === 'claude' ? accChip : null,
        btn('Today', async () => { ui.today = open ? null : { id: pr.id }; p.redraw(true); if (!open) { await loadToday(); p.redraw(true); } }, `pjb${open ? ' on' : ''}`,
          { 'aria-expanded': open ? 'true' : 'false', 'aria-label': `${pr.name} today`, 'data-k': `pj-today-${pr.id}` }),
        link('Start agent', `#start//${encodeURIComponent(pr.name)}`, 'pjb', { 'aria-label': `Start an agent in ${pr.name}` }),
        btn('Edit', () => { ui.projForm = { ...pr, folders: [...fs], orig: pr.name, hat: pr.hat ? { ...pr.hat } : null }; ui.openProject = pr.name; p.redraw(true); $('#pj-name')?.focus(); }, 'pjb', { 'aria-label': `Edit ${pr.name}` }),
      ], { name: true, cls: 'proj', pic: projectFace(pr), below: elsewhere(pr), extra: open ? projectDay(pr) : null });
    });
    // Folders agents work in that aren't projects yet.
    const seen = [...new Set(agents.filter((a) => !list.some((pr) => inProject(a, pr))).map((a) => a.cwd).filter(Boolean))]
      .filter((cwd) => !p.notProjects.includes(cwd)).slice(0, 3);
    for (const cwd of seen) {
      const name = cwd.split('/').filter(Boolean).pop() || cwd;
      rows.push(row(name, `${tilde(cwd)} · seen on the deck`, [
        btn('Keep it', (e) => p.busy(e.currentTarget, async () => {
          await commands.projectCreate({ name: name.slice(0, 40), folder: cwd });
          await p.reload('projects'); p.redraw(true);
        }, `Added ${name}`), '', { 'aria-label': `Keep ${name} as a project` }),
        list.length ? pickSel(`Add ${name} to a project`, list.map((pr) => ({ value: pr.name, text: pr.name })), '', async (v) => {
          const pr = list.find((x) => x.name === v);
          if (!pr) return;
          try {
            await commands.projectUpdate(pr.name, { ...pr, folders: [...(pr.folders?.length ? pr.folders : [pr.folder]), cwd], path: undefined, paths: undefined });
            if (pr.hat) await commands.folderHat(cwd, pr.hat).catch(() => null);
            p.toast(`Added to ${pr.name}`);
          } catch (ex) { p.toast(ex.message); }
          await p.reload('projects'); p.redraw(true);
        }, `pj-to-${name}`, { empty: 'Add to…' }) : null,
        btn('Not a project', () => p.onNotProject(cwd)),
      ], { name: true, off: true, cls: 'tint proj', pic: h('span', { class: 'face' }, critter({ pose: 'idle', body: '#7A776F', cut: '#141412', centre: true })) }));
    }
    if (rows.length) content.push(blk(...rows));
    const s = sec('Projects', list.length ? plural(list.length, 'project') : null, null, ...content);
    s.id = 'projects';
    return s;
  }

  function build() {
    const a = p.agents;
    const out = [head('Agents', 'Where agents come', 'from.')];
    const grid = h('div', { class: 'blk tools' });
    for (const t of a.tools) {
      const off = t.state === 'off' || t.state === 'missing' || (!t.state && (!t.found || !t.on));
      grid.append(h('div', { class: 'tool' },
        h('span', { class: `nm${off ? ' off' : ''}` }, t.name),
        h('span', { class: 'sub dt', title: t.detail || null }, toolLine(t)),
        h('span', {}, toolChip(t)),
        t.note ? h('span', { class: 'sub' }, t.note) : null));
    }
    out.push(sec('Tools on this computer', 'found by themselves', null, grid));
    out.push(projectsSection(a.accounts));

    const live = (p.live?.sessions || []).filter((s) => !s.onBoard);
    const rows = [];
    if (p.settings?.sessions) { // an older service has no such setting
      rows.push(row('Put them on the deck', 'From a terminal or the Claude app. Automatically: each one joins by itself. One you take off stays off.', [
        seg('Put sessions on the deck', [{ value: 'auto', text: 'Automatically' }, { value: 'pick', text: 'I choose' }], p.settings.sessions, (v) => p.patch({ sessions: v })),
      ], { cls: 'tint' }));
    }
    if (p.settings?.usageEverySession !== undefined) { // an older service has no such setting
      rows.push(row('Report usage from every Claude session', 'Adds the deck\'s status line to each Claude account\'s settings, so sessions you start yourself show the weekly usage too. Your own status line still shows. Turning it off puts your settings back.', [
        toggle('Report usage from every Claude session', p.settings.usageEverySession, (on, el) => p.patch({ usageEverySession: on }, el)),
      ], { cls: 'tint' }));
    }
    if (p.liveError) rows.push(row(`Couldn't list them: ${p.liveError.message}`, null, [], { cls: 'thin' }));
    else if (!live.length) rows.push(h('div', { class: 'row thin' }, h('span', { class: 'txt dim' }, 'Nothing: every Claude session on this computer is on the deck.')));
    for (const s of live) {
      const where = s.background ? 'in the background' : 'in a terminal';
      rows.push(row(s.title || s.folder || 'Claude session', `Claude Code · started ${ago(s.started)} · ${where}`, [
        btn('Add to deck', (e) => p.busy(e.currentTarget, async () => {
          await commands.liveAdd(s.sessionId);
          await p.reload('live'); p.redraw(true);
        }, 'Added to the deck'), '', { 'aria-label': `Add ${s.title || s.folder || 'this session'} to the deck` }),
      ], { name: true, pic: h('span', { class: 'face' }, critter({ pose: 'idle', body: '#7A776F', cut: '#141412', centre: true })) }));
    }
    out.push(sec('Claude sessions started elsewhere', live.length ? `${live.length} not on the deck` : null, null, blk(...rows)));

    const acc = [];
    for (const ac of a.accounts) {
      const next = a.colors[(a.colors.indexOf(ac.color) + 1) % a.colors.length];
      const sw = h('span', { class: 'swatch', 'aria-hidden': 'true' });
      sw.style.background = (HAT_COLORS[ac.color] || HAT_COLORS.ink)[0];
      acc.push(row(ac.name, `${plural(ac.agents, 'agent')} · $${ac.costUsd.toFixed(2)} on the deck`, [
        ac.default ? chip('New agents start here') : btn('Start here', (e) => p.busy(e.currentTarget, async () => {
          await commands.accountDefault(ac.name);
          await p.reload('agents'); p.redraw(true);
        }, `New agents start in ${ac.name}`), '', { 'aria-label': `Start new agents in ${ac.name}` }),
        btn('Colour', (e) => p.busy(e.currentTarget, async () => {
          await commands.accountColor(ac.name, next);
          await p.reload('agents'); p.redraw(true);
        }), '', { 'aria-label': `Colour of ${ac.name}: ${ac.color}. Change to ${next}` }),
      ], { name: true, pic: sw }));
    }
    acc.push(h('div', { class: 'row thin' }, h('span', { class: 'sub' }, a.accounts.length ? 'Add another account in a terminal:' : 'One Claude account. To run agents in another, add it in a terminal:'),
      h('span', { class: 'mono w' }, h('span', { class: 'p' }, '$'), ' agentctl accounts add')));
    out.push(sec('Accounts', a.accounts.length ? plural(a.accounts.length, 'Claude account') : null, null, blk(...acc)));
    if (!p.mcpError && p.mcp) { // an older service has no MCP
      out.push(McpAccess({
        mcp: p.mcp, draft: ui.mcpNew,
        setDraft: (d) => { ui.mcpNew = d; },
        onCopy: (text, what) => p.copy(text, what),
        onCreate: async (name, scope) => {
          const r = await commands.mcpTokenCreate(name, scope);
          ui.mcpNew = r;
          await p.reload('mcp');
          p.redraw(true);
        },
        onRemove: (name, b) => p.busy(b, async () => {
          await commands.mcpTokenRemove(name);
          await p.reload('mcp'); p.redraw(true);
        }, 'Removed'),
        onRevoke: (name, b) => p.busy(b, async () => {
          await commands.mcpTokenRevoke(name);
          await p.reload('mcp'); p.redraw(true);
        }, 'Revoked: it stops working now'),
        redraw: () => p.redraw(true),
      }).el);
    }
    out.push(CpuGuard({
      guard: p.settings?.cpuGuard, cpu: p.cpu, self: p.self, machine: p.machine, platform: p.platform, agents: p.deck,
      readTop: p.readTop, drawFace: p.drawFace,
      getDraft: () => ui.sched, setDraft: (d) => { ui.sched = d; },
      onPatch: p.patch,
      onBack: async (b) => { await p.patch({ cpuGuard: { override: null } }, b); await p.reload('system'); p.redraw(true); },
      onSave: async (b) => {
        const s = ui.sched;
        b.disabled = true;
        b.setAttribute('aria-busy', 'true');
        try {
          const r = await commands.settingsPatch({ cpuGuard: { schedule: { on: true, blocks: s.blocks } } });
          p.setSettings(r.settings);
          ui.sched = null;
          p.toast('Saved');
          await p.reload('system');
        } catch (e) {
          if (e.status === 401) return;
          s.err = e.message;
        }
        p.redraw(true);
      },
      onAgent: (path, id, b, done) => p.busy(b, async () => {
        p.setCpu(await commands.cpuAgent(path, id));
        p.redraw(true);
      }, done),
      redraw: () => p.redraw(true),
    }).el);
    return out;
  }

  function update(props) {
    p = props;
    swap(el, build, props.force);
  }
  const leave = () => { ui.openProject = ''; ui.today = null; };
  const editing = () => !!ui.openProject || !!(ui.mcpNew && !ui.mcpNew.token);
  return { el, update, leave, editing, loadToday };
}
