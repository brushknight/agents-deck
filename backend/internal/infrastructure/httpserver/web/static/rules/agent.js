// Words and colours for an agent, from its state: pure functions, no DOM.

import { HAT_COLORS } from '../deck-core.js';

export const TOOL_NAMES = { claude: 'Claude Code', codex: 'Codex', shell: 'Shell', gemini: 'Gemini CLI', opencode: 'opencode', sim: 'Simulated' };
export const acctColor = (acc) => (HAT_COLORS[acc?.color] || HAT_COLORS.ink)[0];
export const agentName = (a) => a.title || a.folder || 'agent';

// The question an agent asks, short: "Allow bash?", "Pick 1 of 3".
export function askOf(a) {
  if (a.status === 'error') return { q: 'Stopped with an error', dt: a.error?.message || '' };
  const w = a.waiting || {};
  if (w.kind === 'permission') {
    const what = (w.context || '').split('·')[0].trim();
    return { q: what ? `Allow ${what.toLowerCase()}?` : 'Allow this?', dt: w.detail ? `$ ${w.detail}` : (w.title || '') };
  }
  if (w.kind === 'question') return { q: `Pick 1 of ${(w.options || []).length}`, dt: w.title || w.context || '' };
  return { q: 'Needs input', dt: w.title || w.detail || '' };
}

// The label over a question: "Question · 1 of 1", "Question · size · pick
// any". A context that already says "question" ("question · 1 of 1", "size ·
// question 2 of 3", "review · 2 questions") goes in as it is.
export function askLabel(w) {
  if (w.kind === 'permission') return 'Permission';
  if (w.kind !== 'question') return 'Input';
  const c = (w.context || '').trim();
  if (!c) return `Question · pick 1 of ${(w.options || []).length}`;
  return /\bquestions?\b/i.test(c) ? c : `Question · ${c}`;
}
