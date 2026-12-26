// Words for an agent, from its state: pure functions, no DOM. (An account's
// colour is art: acctColor is in atoms/swatch.js.)

export const TOOL_NAMES = { claude: 'Claude Code', codex: 'Codex', shell: 'Shell', gemini: 'Gemini CLI', opencode: 'opencode', sim: 'Simulated' };
export const agentName = (a) => a.title || a.folder || 'agent';

// Asks you something: waiting on a prompt, or stopped with an error (the
// orange count). The "Needs you" screen's own rule is onNeedsYouScreen.
// An agent whose machine is out of reach (reachable false) asks nothing:
// nothing can reach it until its machine is back, and its tile stays grey
// with what it last showed.
export const asksYou = (a) => (a.status === 'waiting' || a.status === 'error') && a.reachable !== false;

// Finished a turn nobody has reviewed yet: hungry until its terminal is focused.
export const hungry = (a) => a.status === 'idle' && !!a.unseen;

// On the "Needs you" screen (Panel view): the agents at work, asking or
// hungry.
export const onNeedsYouScreen = (a) => a.reachable !== false && (['starting', 'running', 'waiting'].includes(a.status) || hungry(a));

// The question an agent asks, short: "Allow bash?", "Pick 1 of 3"; with no
// options to pick from, "Question".
export function askOf(a) {
  if (a.status === 'error') return { q: 'Stopped with an error', dt: a.error?.message || '' };
  const w = a.waiting || {};
  if (w.kind === 'permission') {
    const what = (w.context || '').split('·')[0].trim();
    return { q: what ? `Allow ${what.toLowerCase()}?` : 'Allow this?', dt: w.detail ? `$ ${w.detail}` : (w.title || '') };
  }
  if (w.kind === 'question') {
    const n = (w.options || []).length;
    return { q: n ? `Pick 1 of ${n}` : 'Question', dt: w.title || w.context || '' };
  }
  return { q: 'Needs input', dt: w.title || w.detail || '' };
}

// The label over a question: "Question · 1 of 1", "Question · size · pick
// any"; "Question" with no context and no options. A context that already
// says "question" ("question · 1 of 1", "size · question 2 of 3", "review ·
// 2 questions") goes in as it is.
export function askLabel(w) {
  if (w.kind === 'permission') return 'Permission';
  if (w.kind !== 'question') return 'Input';
  const c = (w.context || '').trim();
  if (!c) {
    const n = (w.options || []).length;
    return n ? `Question · pick 1 of ${n}` : 'Question';
  }
  return /\bquestions?\b/i.test(c) ? c : `Question · ${c}`;
}

// The last block of an agent's page: once it has finished (idle) or ended
// (exited), its last answer, when it has one; else (and while it works) its
// last prompt. at is when, for "· 3m ago".
export const lastShown = (a) => (a.status === 'idle' || a.status === 'exited') && a.lastAnswer
  ? { label: 'Last answer', text: a.lastAnswer, at: a.lastAnswerAt || '' }
  : { label: 'Last prompt', text: a.lastPrompt || '–', at: a.lastActive || '' };

// External agents: Codex app threads, and Claude sessions started by hand in
// another terminal that you added to the deck ("watched").
export const codexThread = (a) => a.external && a.tool === 'codex' && !a.app;
export const watched = (a) => a.external && a.tool === 'claude' && !a.app;
export const inApp = (a) => !!a.app; // runs in another app (Orca, herdr): answer, interrupt and focus work there
// The one label for raising an agent's terminal, the same on every deck (the
// desk panel, the menu bar and the boards say it in lower case).
export const openLabel = (a) => (codexThread(a) ? 'Open in Codex' : inApp(a) ? `Open in ${a.app}` : 'Open in terminal');

// outUntil: when an agent whose account (or model) is out of usage can run
// again; '' when it can run now.
export const outUntil = (a) => (a.outUntil && new Date(a.outUntil) > Date.now() ? a.outUntil : '');

// restartOf: whether Restart shows for an agent, and how (the same rule as
// agentctl restart, domain/agent CanRestart): a Claude agent the deck
// started, not ended. 'idle': one click; 'busy': it works or asks, so it
// needs a second click (force); 'wait': it is starting; '' no Restart.
export function restartOf(a) {
  if (a.tool !== 'claude' || a.external || a.app || a.status === 'exited') return '';
  if (a.status === 'running' || a.status === 'waiting') return 'busy';
  return a.status === 'starting' ? 'wait' : 'idle';
}

// restartSaid: a restart's result (/admin/v1/agents/<id>/restart) in words,
// and whether it went wrong.
export function restartSaid(r) {
  switch (r?.result) {
    case 'restarting': return { text: 'Restarting on its own conversation…', bad: false };
    case 'restarted': return { text: 'Restarted on its own conversation: its connectors and tools loaded again.', bad: false };
    case 'skipped': return { text: `Not restarted: ${r.reason || 'it is busy'}`, bad: true };
    default: return { text: `Restart didn't work${r?.reason ? `: ${r.reason}` : ''}`, bad: true };
  }
}
