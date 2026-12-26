// How an agent shows on the map: its look (vivid, half or gone), the filters, the tag above its
// tile, and what its hover tooltip says. Pure functions on /v1/state's agents.

import { mapWord } from './words.js';

/**
 * An agent from /v1/state, as the service sends it (docs/protocol.md).
 * @typedef {Object<string, any>} DeckAgent
 */

// lookOf: how an agent is drawn on the map. "half" (idle: finished and checked), "gone" (exited:
// the deck's own grey look, for now) or "vivid" (working, waiting, error, and finished but not
// checked yet, which stays vivid because it is unread). Filters make agents outside them half.
/** @param {DeckAgent} a @returns {string} */
export function lookOf(a) {
  if (a.status === 'exited') return 'gone';
  if (a.status === 'idle' && !a.unseen) return 'half';
  return 'vivid';
}

// FILTERS: the problems a view can show alone. Agents outside every filter that is on are drawn
// half (lookOf's half chroma), not hidden: the map keeps its shape.
/** @type {Object<string, (a?: DeckAgent) => boolean>} */
export const FILTERS = {
  stuck: (a) => !!a?.stuck,
  error: (a) => a?.status === 'error',
};

// tagOf: the tag above an agent's tile: its project's name. With no project: nothing, or, on a
// deck with no projects set up at all, its folder's name. The colour comes from the name (tagColor).
/** @param {DeckAgent} [a] @param {boolean} [projects] the deck has projects @param {string[]} [colors]
 * the tags' colours (art/mapArt.js TAG_COLORS) @returns {string[]} the name, then its colour */
export function tagOf(a, projects = false, colors = []) {
  if (!a) return ['', ''];
  if (a.project?.name) return [a.project.name, tagColor(a.project.name, colors)];
  const name = projects ? '' : a.folder || String(a.cwd || '').replace(/[/\\]+$/, '').split(/[/\\]/).pop() || '';
  return name ? [name, tagColor(name, colors)] : ['', ''];
}

/** tagColor: a name's tag colour, one of colors, the same for the same name everywhere (so one
 * project's tags match). @param {string} name @param {string[]} colors */
export function tagColor(name, colors) {
  let h = 0;
  for (const ch of name.toLowerCase()) h = (h * 31 + ch.codePointAt(0)) >>> 0;
  return colors[h % colors.length];
}

/**
 * What the tooltip says for an agent now.
 * @typedef {Object} TipLook
 * @property {'working' | 'waiting' | 'check' | 'idle' | 'error'} state  the design's state: its glyph and colour
 * @property {string} word  the state as written in the corner
 * @property {'term' | 'ask' | 'answer' | 'prompt'} icon  the line's icon
 * @property {string} line  the line ("" leaves it out)
 * @property {string} cls  the line's look: "tp-cmd" a command, "tp-ask" a question, "tp-bad" an error
 */

/** tipLook: the design's state and line for an agent, from GET /v1/state. @param {DeckAgent} a @returns {TipLook} */
export function tipLook(a) {
  const first = (s) => String(s || '').split('\n')[0].trim();
  const { state, word } = mapWord(a);
  if (a.status === 'running') {
    const act = a.activity || {};
    return { state, word, icon: 'term', line: first(act.detail) || String(act.tool || 'thinking').toLowerCase(), cls: 'tp-cmd' };
  }
  if (a.status === 'waiting') {
    const w = a.waiting || {};
    // A permission: its question, then what it asks about ("Run this command? make deploy").
    const q = w.kind === 'permission' ? [first(w.title), first(w.detail)].filter(Boolean).join(' ')
      : w.kind === 'question' ? first(w.detail) || first(w.title) : first(w.title) || first(w.detail);
    return { state, word, icon: 'ask', line: q.charAt(0).toUpperCase() + q.slice(1), cls: 'tp-ask' };
  }
  if (a.status === 'error') return { state, word, icon: 'term', line: first(a.error?.message), cls: 'tp-bad' };
  if (state === 'check') return { state, word, icon: 'answer', line: first(a.lastAnswer), cls: '' };
  return { state, word, icon: 'prompt', line: first(a.lastPrompt), cls: '' };
}

// tipShown: whether an agent gets a tooltip at all. Exited agents get none: the design draws no
// exited state.
/** @param {DeckAgent} [a] */
export const tipShown = (a) => !!a && a.status !== 'exited';
