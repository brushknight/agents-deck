// Words for an agent, from its state: pure functions, no DOM. (An account's
// colour is art: acctColor is in atoms/swatch.js.)

export const TOOL_NAMES = { claude: 'Claude Code', codex: 'Codex', shell: 'Shell', gemini: 'Gemini CLI', opencode: 'opencode', sim: 'Simulated' };
export const agentName = (a) => a.title || a.folder || 'agent';

// Asks you something: waiting on a prompt, or stopped with an error (the
// orange count). The "Needs you" screen's own rule is onNeedsYouScreen
// in settings.js.
export const asksYou = (a) => a.status === 'waiting' || a.status === 'error';

// Finished a turn nobody has reviewed yet: hungry until its terminal is focused.
export const hungry = (a) => a.status === 'idle' && !!a.unseen;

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
