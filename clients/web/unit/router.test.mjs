// The web dashboard's addresses (pages/router.js): what each #address opens,
// as [page, argument], and what the router tells the frame and the menu when
// a page opens.
//
// Plain Node, no packages and no build step: node --test clients/web/unit/*.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';

const statics = new URL('../../../backend/internal/infrastructure/httpserver/web/static/', import.meta.url);
const { parseHash, Router, PAGES } = await import(new URL('pages/router.js', statics).href);

test('every address opens the page it names', () => {
  const cases = {
    '': ['home', ''],
    '#': ['home', ''],
    '#home': ['home', ''],
    '#home/a1': ['home', 'a1'],
    '#agents': ['agents', ''],
    '#agents/cpu': ['agents', 'cpu'],
    '#map': ['map', ''],
    '#map/a1': ['map', 'a1'],
    '#telegram': ['telegram', ''],
    '#telegram/x': ['telegram', ''],
    '#boards': ['boards', ''],
    '#boards/add': ['boards', 'add'],
    '#machines': ['machines', ''],
    '#machines/invite': ['machines', 'invite'],
    '#machines/join': ['machines', 'join'],
    '#machines/x': ['machines', ''],
    '#network': ['network', ''],
    '#general': ['general', ''],
    '#updates': ['updates', ''],
    '#troubleshoot': ['troubleshoot', ''],
    '#help': ['troubleshoot', ''],
    '#help/x': ['troubleshoot', ''],
    '#about': ['about', ''],
    '#agent/a1': ['agent', 'a1'],
    '#agent': ['home', ''],
    '#start': ['start', ''],
    '#start/p1': ['start', 'p1'],
    '#board/d1': ['board', 'd1'],
    '#board': ['home', ''],
    '#new-board/cu.usb1': ['newboard', 'cu.usb1'],
    '#new-board': ['newboard', ''],
    '#flash/j1': ['flash', 'j1'],
    '#kit': ['kit', ''],
    '#kit/x': ['kit', ''],
    '#nothing': ['home', ''],
    '#agent/a%2Fb': ['agent', 'a/b'],
    '#agent/a/b': ['agent', 'a/b'],
  };
  for (const [hash, want] of Object.entries(cases)) assert.deepEqual(parseHash(hash), want, hash);
  assert.deepEqual(PAGES, ['home', 'agents', 'map', 'telegram', 'boards', 'machines', 'network', 'general', 'updates', 'troubleshoot', 'about']);
});

test('opening a page shows its section, lights its menu entry and names the window', () => {
  const calls = [];
  globalThis.document = { title: '' };
  try {
    const router = Router({ frame: { update: (p) => calls.push(['frame', p]) }, sidebar: { update: (p) => calls.push(['sidebar', p]) } });
    router.add('boards', { body: 'boards-body', draw: () => null, needs: ['devices'], extras: ['bt'] });
    router.add('flash', { body: 'newboard-body', draw: () => null, section: 'newboard', nav: 'boards' });
    router.add('board', { body: 'board-body', draw: () => null, nav: (arg) => (arg === 'net' ? 'network' : 'boards') });
    router.add('kit', { body: 'kit-body', draw: () => null, top: false, still: true });

    assert.equal(router.show('flash', 'j1'), 'newboard');
    assert.deepEqual(calls, [['frame', { section: 'newboard' }], ['sidebar', { current: 'boards' }]]);
    assert.equal(document.title, 'agents deck · boards');

    calls.length = 0;
    assert.equal(router.show('board', 'net'), 'board');
    assert.deepEqual(calls, [['frame', { section: 'board' }], ['sidebar', { current: 'network' }]]);
    assert.equal(document.title, 'agents deck · network');

    assert.deepEqual(router.needs('boards'), ['devices']);
    assert.deepEqual(router.extras('boards'), ['bt']);
    assert.deepEqual(router.needs('nothing'), []);
    assert.deepEqual(router.extras('nothing'), []);
    const kit = router.page('kit');
    assert.equal(kit.top, false);
    assert.equal(kit.still, true);
    assert.equal(router.page('boards').top, true);
    assert.equal(router.page('boards').back, '');
    // A page component draws itself: the router keeps it and its props.
    assert.equal(router.page('boards').view, null);
    assert.deepEqual(router.page('boards').props(), {});
    const view = { el: null, update: () => {} };
    router.add('general', { body: 'general-body', view, props: () => ({ settings: 1 }), still: true });
    assert.equal(router.page('general').view, view);
    assert.deepEqual(router.page('general').props(), { settings: 1 });
  } finally {
    delete globalThis.document;
  }
});
