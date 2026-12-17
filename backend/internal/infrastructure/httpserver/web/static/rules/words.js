// The status words: a tile's second line, the status pill and the map
// tooltip's word. Pure functions, no DOM; the clock comes in as nowMs (the
// page passes rules/clock.js now(), the server's clock). The Flutter deck says
// the same words (rules/status_words.dart), and so do the boards
// (firmware/panel-core deck_ui.h); testdata/ui/words.json holds what each
// fixture agent shows, and both stacks' tests check against it.
import { hungry } from './agent.js';

export const plural = (n, one, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;
export const cap = (s) => (s ? s[0].toUpperCase() + s.slice(1) : s);

// How long ago, short: 45s, 12m, 3h, 2d ("" for no time). A day from 24h on.
export function age(iso, nowMs = Date.now()) {
  const t = Date.parse(iso);
  if (!Number.isFinite(t)) return '';
  const s = Math.max(0, Math.round((nowMs - t) / 1000));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h}h`;
  return `${Math.floor(h / 24)}d`;
}

// The share of the context window in use, 0 to 100.
export const ctxPct = (a) => {
  const w = a.context?.window || 0;
  return w ? Math.min(100, Math.round((a.context.used / w) * 100)) : 0;
};

// A tool's short verb: "edit", "web", "agent"; "thinking" with no tool.
export const VERBS = { compact: 'compacting', todowrite: 'plan', webfetch: 'web', websearch: 'search', multiedit: 'edit', notebookedit: 'edit', task: 'agent' };
export const verb = (tool) => { const t = (tool || '').toLowerCase(); return VERBS[t] || t || 'thinking'; };

// Claude's turn is over and only its subagents work: "3 subagents", not the
// main thread at a tool (the service sets this activity line for it).
export function subsOnly(a) {
  const n = (a.subagents || []).length;
  if (!n || !/^\d+ subagents? working$/.test(a.activity?.detail || '')) return '';
  return `${n} subagent${n === 1 ? '' : 's'}`;
}

// The tile's second line: "edit · 41% ctx", "allow run command?", "done · 3h ago".
export function tileMeta(a, nowMs = Date.now()) {
  if (hungry(a)) return 'hungry · feed me';
  const since = age(a.statusSince, nowMs);
  switch (a.status) {
    case 'running': return `${subsOnly(a) || verb(a.activity?.tool)} · ${ctxPct(a)}% ctx`;
    case 'waiting': {
      const w = a.waiting;
      if (!w) return 'needs you';
      if (w.kind === 'permission') {
        // "Run command · make": what comes before the first "·".
        const what = (w.context || '').split('·')[0].trim().toLowerCase();
        return what ? `allow ${what}?` : 'allow?';
      }
      if (w.kind === 'question') return (w.options || []).length ? `pick 1 of ${w.options.length}` : 'question';
      return 'needs input';
    }
    case 'idle': return `done · ${since} ago`;
    case 'error': return a.error?.message || 'error';
    case 'starting': return 'starting';
    case 'exited': return a.lost ? 'lost with tmux' : a.resumable ? 'ended · resumable' : `exited · ${since} ago`;
    default: return a.status || '';
  }
}

// The status pill: "running · 38m", "needs you · 2m", a question's own label.
export function pillText(a, nowMs = Date.now()) {
  const since = age(a.statusSince, nowMs);
  switch (a.status) {
    case 'running': return `running · ${since}`;
    case 'waiting': return a.waiting?.kind === 'question' && a.waiting.context ? a.waiting.context : `needs you · ${since}`;
    case 'idle': return a.unseen ? `hungry · ${since}` : `idle · ${since}`;
    case 'error': return `error · ${since}`;
    case 'starting': return `starting · ${since}`;
    case 'exited': return a.lost ? `lost with tmux · ${since}` : `exited · ${since}`;
    default: return a.status || '';
  }
}

// The map tooltip's state (its glyph and colour) and word. The map keeps its
// own words (working, waiting); a hungry agent says "hungry".
export function mapWord(a) {
  switch (a.status) {
    case 'running': return { state: 'working', word: 'working' };
    case 'waiting': return { state: 'waiting', word: 'waiting' };
    case 'error': return { state: 'error', word: 'error' };
    case 'starting': return { state: 'idle', word: 'starting' };
    default: return hungry(a) ? { state: 'check', word: 'hungry' } : { state: 'idle', word: 'idle' };
  }
}

// say: a small count as a word ("Three"), a larger one as digits.
const WORDS = ['No', 'One', 'Two', 'Three', 'Four', 'Five', 'Six', 'Seven', 'Eight', 'Nine', 'Ten'];
export const say = (n) => WORDS[n] || String(n);
