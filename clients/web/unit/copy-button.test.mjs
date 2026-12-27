// Buttons side by side are the same height and padding. CopyButton is sized
// by the same classes as every other button (atoms/CopyButton.js): sm beside
// a Button (always btn sm), md beside a plain btn, xs in a terminal line.
// No caller sizes it through cls, and settings.css gives each size class its
// height and padding, with nothing on the icon that could add to them.
//
// Plain Node, no packages: node --test clients/web/unit/*.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';

class El {
  constructor(tag, text = '') { this.tagName = tag.toUpperCase(); this.children = []; this.attrs = {}; this.on = {}; this.textContent = text; this.className = ''; }
  setAttribute(k, v) { this.attrs[k] = v; } getAttribute(k) { return this.attrs[k] ?? null; }
  addEventListener(k, fn) { this.on[k] = fn; } append(...c) { this.children.push(...c); }
  get lastChild() { return this.children[this.children.length - 1]; }
}
globalThis.Node = El;
globalThis.document = { createElement: (t) => new El(t), createElementNS: (_, t) => new El(t), createTextNode: (s) => new El('#text', s), createDocumentFragment: () => new El('frag') };

const statics = new URL('../../../backend/internal/infrastructure/httpserver/web/static/', import.meta.url);
const { CopyButton, copyClass } = await import(new URL('atoms/CopyButton.js', statics).href);
const { Button } = await import(new URL('atoms/Button.js', statics).href);
const cls = (el) => el.className || el.attrs.class || '';
const sizeOf = (c) => c.split(/\s+/).filter((x) => x === 'xs' || x === 'sm').join(' ') || 'md';

test('CopyButton sm carries the same size class as a Button', () => {
  const copy = CopyButton({ size: 'sm', onCopy: () => {} }).el;
  const button = Button({ text: 'New code', onClick: () => {} }).el;
  assert.equal(sizeOf(cls(copy)), sizeOf(cls(button)));
  assert.equal(cls(copy), 'btn sm');
});

test('CopyButton sizes: xs by default, md is .btn alone, cls only adds', () => {
  assert.equal(copyClass(), 'btn xs');
  assert.equal(copyClass('md'), 'btn');
  assert.equal(copyClass('xs', 'p'), 'btn xs p');
  assert.throws(() => copyClass('14'));
});

// Every CopyButton call in the pages: no size words in cls, a size the atom knows.
const files = (dir) => readdirSync(new URL(dir, statics)).filter((f) => f.endsWith('.js')).map((f) => [dir + f, readFileSync(new URL(dir + f, statics), 'utf8')]);
const calls = [...files('pages/'), ...files('organisms/'), ...files('molecules/')]
  .flatMap(([f, src]) => [...src.matchAll(/CopyButton\(\{([^}]*(?:\{[^}]*\}[^}]*)*)\}\)/g)].map((m) => [f, m[1]]));

test('no page sizes a CopyButton through cls', () => {
  assert.ok(calls.length >= 8, `found ${calls.length} CopyButton calls`);
  for (const [f, args] of calls) {
    const c = /cls:\s*'([^']*)'/.exec(args)?.[1] ?? '';
    assert.doesNotMatch(c, /\b(xs|sm|md)\b/, `${f}: size in cls: ${args}`);
    const s = /size:\s*'([^']*)'/.exec(args)?.[1];
    assert.ok(s === undefined || ['xs', 'sm', 'md'].includes(s), `${f}: size ${s}`);
  }
});

test('the Machines invite row: Copy and New code are the same size', () => {
  const src = readFileSync(new URL('pages/MachinesPage.js', statics), 'utf8');
  const copy = /CopyButton\(\{[^}]*'mn-copy'[^}]*\}[^)]*\)/.exec(src)?.[0] || '';
  assert.match(copy, /size: 'sm'/, 'Copy beside New code (a Button, btn sm) must be sm');
  // its neighbour, New code, is still a Button (btn sm) through the page's btn helper
  assert.match(src, /const btn = \(text, onClick, cls = '', attrs = \{\}\) => Button\(\{ text, onClick, cls, attrs \}\)\.el;/);
  assert.match(src, /'mn-copy'[^\n]*\n\s*btn\('New code', /, 'New code beside Copy is no longer a Button');
});

test('the Telegram pairing row: Copy is md, like Open in Telegram (a plain btn p)', () => {
  const src = readFileSync(new URL('pages/TelegramPage.js', statics), 'utf8');
  assert.match(/CopyButton\(\{[^)]*'tg-copy'/.exec(src)?.[0] || '', /size: 'md'/);
  assert.match(src, /h\('a', \{ class: 'btn p', href: `https:\/\/t\.me/);
});

test('settings.css: each size sets height and padding; nothing pads or sizes a button\'s icon', () => {
  const css = readFileSync(new URL('settings.css', statics), 'utf8');
  const rule = (sel) => new RegExp(`^${sel.replace(/\./g, '\\.')} \\{([^}]*)\\}`, 'm').exec(css)?.[1] || '';
  for (const sel of ['.btn', '.btn.sm', '.btn.xs']) {
    assert.match(rule(sel), /height: \d+px/, `${sel} sets no height`);
    assert.match(rule(sel), /padding: 0 \d+px/, `${sel} sets no padding`);
  }
  assert.doesNotMatch(css, /\.btn[^{,]*\bsvg\b[^{]*\{[^}]*(height|padding|margin)/, 'a rule sizes the icon inside a button');
});
