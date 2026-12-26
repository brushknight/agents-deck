// McpAccess: Settings, Agents: tokens that let an agent run the deck's
// agents (MCP), where clients connect, and a new token, shown once.
//
// props: what the page read and its commands:
//   mcp         GET /admin/v1/mcp: the tokens and the address
//   draft       the new-token form, then the token made (the page keeps it)
//   setDraft(draft)
//   onCopy(text, what)  copies (the page has the clipboard)
//   onCreate(name, scope)   makes a token; a problem it throws shows in the form
//   onRemove(name, button), onRevoke(name, button)
//   redraw()    draws the page again
// update(props) is not needed: the page draws it again.

import { h } from '../atoms/dom.js';
import { icon, ico } from '../atoms/icon.js';
import { Button } from '../atoms/Button.js';
import { Chip } from '../atoms/Chip.js';
import { CopyButton } from '../atoms/CopyButton.js';
import { ChoiceGroup } from '../molecules/ChoiceGroup.js';
import { SettingRow } from '../molecules/SettingRow.js';
import { Section } from '../molecules/Section.js';
import { Block } from '../molecules/Block.js';
import { scopeWords, scopeLower } from '../rules/scopes.js';
import { plural } from '../rules/words.js';
import { ago } from '../rules/time.js';

const btn = (text, onclick, cls = '', attrs = {}) => Button({ text, onClick: onclick, cls, attrs }).el;
const chip = (text, cls = '', ic = null, attrs = {}) => Chip({ text, cls, icon: ic, attrs }).el;
const seg = (label, options, current, onChange, opts = {}) => ChoiceGroup({ label, options, current, onChange, ...opts }).el;
const sec = (title, meta, more, ...content) => Section({ title, meta, more, content }).el;
const blk = (...rows) => Block({ rows }).el;
const row = (title, meta, right, opts = {}) => SettingRow({ title, meta, right, ...opts }).el;
const $ = (sel) => document.querySelector(sel);

const MCP_SCOPES = [
  { value: 'view', text: 'Look only', title: 'See the agents and what they ask' },
  { value: 'act', text: 'Can answer', title: 'Also send prompts, answer questions and interrupt' },
  { value: 'admin', text: 'Can manage', title: 'Also start new agents and watch other sessions' },
];

// A command with the token cut short on screen; Copy copies it whole.
const shortToken = (cmd, token) => (token ? cmd.split(token).join(`${token.slice(0, 4)}…`) : cmd);

function cmdBlock(p, title, cmd, token, label) {
  return h('div', { class: 'term' }, h('div', { class: 'bar' }, h('i', {}), title),
    h('div', { class: 'ln' }, h('div', { class: 'code' }, h('span', { class: 'p' }, '$ '), shortToken(cmd, token)),
      CopyButton({ label, onCopy: () => p.onCopy(cmd) }).el));
}

function build(p) {
  const n = p.draft;
  const tokens = p.mcp.tokens || [];
  const content = [];
  content.push(h('div', { class: 'intro' },
    h('p', { class: 'txt' }, 'Let one agent see the others, give them tasks and answer their questions. A token works on this computer only, and what it does is logged under its name.'),
    n ? null : h('button', { type: 'button', class: 'btn p', 'data-k': 'mcp-new', onclick: () => { p.setDraft({ name: 'claude', scope: 'act' }); p.redraw(); $('#mcp-name')?.focus(); } }, icon('plus', 14, 2.2), 'New token')));
  content.push(h('div', { class: 'term' }, h('div', { class: 'ln' }, h('span', { class: 'kl' }, 'Clients connect to'), h('span', { class: 'w' }, p.mcp.url),
    CopyButton({ label: 'Copy the address', onCopy: () => p.onCopy(p.mcp.url) }).el)));
  if (n && n.token) {
    const stdio = n.commands?.stdio || '';
    const user = stdio.replace(/^claude mcp add /, 'claude mcp add -s user ');
    content.push(h('div', { class: 'blk pad' },
      h('span', { class: 'eyebrow acc2' }, 'Token made · shown only once'),
      h('p', { class: 'txt' }, `This token lets ${n.name} see and steer your agents (${scopeLower(n.scope)}). Copy it now: it is shown only once.`),
      h('div', { class: 'term hot' }, h('div', { class: 'bar' }, h('i', {}), `token · ${n.name} · ${scopeLower(n.scope)}`),
        h('div', { class: 'ln' }, h('span', { class: 'w', 'aria-label': 'The new token' }, n.token),
          CopyButton({ cls: 'xs p', text: 'Copy token', onCopy: () => p.onCopy(n.token, 'Copied the token') }).el)),
      h('span', { class: 'kl' }, 'Add it to Claude Code'),
      user ? cmdBlock(p, 'For all your projects', user, n.token, 'Copy the command for all your projects') : null,
      stdio ? cmdBlock(p, 'For one folder · run it inside that folder', stdio, n.token, 'Copy the command for one folder') : null,
      h('span', { class: 'kl' }, 'Other clients, over HTTP'),
      h('div', { class: 'term' },
        h('div', { class: 'ln' }, h('span', { class: 'k' }, 'address'), h('span', { class: 'w' }, n.url || p.mcp.url),
          CopyButton({ label: 'Copy the address', onCopy: () => p.onCopy(n.url || p.mcp.url) }).el),
        h('div', { class: 'ln' }, h('span', { class: 'k' }, 'header'), h('span', { class: 'w' }, `Authorization: Bearer ${n.token.slice(0, 4)}…`),
          CopyButton({ label: 'Copy the header', onCopy: () => p.onCopy(`Authorization: Bearer ${n.token}`) }).el),
        n.commands?.http ? h('div', { class: 'ln' }, h('span', { class: 'k' }, 'claude'), h('span', { class: 'code' }, shortToken(n.commands.http, n.token)),
          CopyButton({ label: 'Copy the command for HTTP', onCopy: () => p.onCopy(n.commands.http) }).el) : null),
      h('div', { class: 'actions' }, btn('Done', () => { p.setDraft(null); p.redraw(); }, 'p', { 'data-k': 'mcp-done' }))));
  } else if (n) {
    const err = h('p', { class: 'sub err', role: 'alert' });
    content.push(h('div', { class: 'blk pad' },
      h('span', { class: 'eyebrow acc2' }, 'New token'),
      h('div', { class: 'fields' },
        h('div', { class: 'field' }, h('label', { for: 'mcp-name' }, 'A name for it'), h('input', { id: 'mcp-name', type: 'text', autocomplete: 'off', value: n.name || 'claude', 'data-k': 'mcp-name', maxlength: '64' })),
        h('div', { class: 'field' }, h('span', { class: 'kl' }, 'It may'),
          seg('What the token may do', MCP_SCOPES, n.scope, (v) => { n.scope = v; n.name = $('#mcp-name').value; p.redraw(); }, { key: 'mcp-scope' }),
          h('span', { class: 'sub' }, n.scope === 'admin' ? 'Also starts new agents and watches other sessions.' : n.scope === 'act' ? 'Answers, prompts and interrupts. Starting agents needs Can manage.' : 'Reads only.'))),
      err,
      h('div', { class: 'actions' },
        btn('Make the token', async (e) => {
          err.textContent = '';
          const b = e.currentTarget;
          b.disabled = true;
          try {
            await p.onCreate($('#mcp-name').value.trim(), n.scope);
          } catch (ex) {
            err.textContent = ex.message;
          } finally {
            if (b.isConnected) b.disabled = false;
          }
        }, 'p'),
        btn('Cancel', () => { p.setDraft(null); p.redraw(); }))));
  }
  if (tokens.length) {
    content.push(blk(...tokens.map((t) => {
      const used = t.lastUsed ? `used ${ago(t.lastUsed)}` : 'never used';
      const meta = t.revoked ? `last ${used}` : `made ${ago(t.created)} · ${used}`;
      return row(t.name, meta, [
        t.revoked ? chip('Revoked', 'off st') : chip(scopeWords(t.scope), 'acc st'),
        t.revoked
          ? btn('Remove', (e) => p.onRemove(t.name, e.currentTarget), '', { 'aria-label': `Remove ${t.name}` })
          : btn('Revoke', (e) => p.onRevoke(t.name, e.currentTarget), 'd', { 'aria-label': `Revoke ${t.name}` }),
      ], { name: true, off: t.revoked, pic: ico('key') });
    })));
  }
  return sec('MCP access', tokens.length ? plural(tokens.length, 'token') : null, null, ...content);
}

export function McpAccess(props) {
  return { el: build(props), update: () => {} };
}
