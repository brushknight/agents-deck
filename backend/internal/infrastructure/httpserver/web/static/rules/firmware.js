// A board's firmware: its status in words, what can go on a new board, and
// where a firmware file picked on this computer goes. Pure, no DOM.

// fwText: the status line in the page's words.
export function fwText(st) {
  switch (st.state) {
    case 'update':
    case 'local': return st.ready ? `${st.text} · ${st.note}` : st.text;
    case 'current': return `Up to date · ${st.latest} is the latest release`;
    case 'nokey': return `Release ${st.latest} is out · this copy installs firmware you build: agentctl firmware add <folder>`;
    case 'error': return 'Couldn\'t check for updates';
    default: return st.text;
  }
}

// A firmware file is at most this big: more than any board's flash.
export const MAX_FILE = 32 * 1048576;

// A firmware file picked on this computer goes to a target: a board of
// yours (the device calls, over USB or Wi-Fi), or in "Set up a new board"
// the board on a USB port that has no agents deck firmware yet (the port
// calls, a full image over USB). key names its state and its elements;
// about is the board's line in the confirmation. The page adds onJob(job)
// when it wants to know the job that installs it.
export function deviceFileTarget(d) {
  return {
    key: d.id, name: d.name, base: `/admin/v1/devices/${encodeURIComponent(d.id)}`,
    about: `${d.name}${d.model ? ` · ${d.model}` : ''} · runs ${d.firmware || 'unknown firmware'}`,
  };
}

export function portFileTarget(p, id) {
  const fs = id.flashSize ? ` · ${Math.round(id.flashSize / 1048576)} MB flash` : '';
  return {
    key: `port-${p.id}`, name: 'the board', base: `/admin/v1/ports/${encodeURIComponent(p.id)}`, port: true,
    about: `${id.chip}${fs} on USB port ${p.id} · no agents deck firmware yet`,
  };
}

// firmwareOffers: what can go on the board in "Set up a new board", one card
// per board: the latest release's (when this copy can install releases) or
// the build made on this computer, whichever is newer.
export function firmwareOffers(id) {
  const out = id.releaseKey ? id.candidates.map((b) => ({ ...b, source: 'release' })) : [];
  for (const b of id.local || []) {
    const i = out.findIndex((x) => x.board === b.board);
    if (i < 0) out.push({ ...b, source: 'local' });
    else if (newerVersion(b.version, out[i].version)) out[i] = { ...b, source: 'local' };
  }
  return out;
}

// newerVersion: a is newer than b by semver precedence (0.2.0-dev.10 > 0.2.0-dev.7 > 0.1.1).
export function newerVersion(a, b) {
  const parse = (v) => {
    const m = /^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+.*)?$/.exec(v || '');
    return m ? { n: [+m[1], +m[2], +m[3]], pre: m[4] ? m[4].split('.') : [] } : null;
  };
  const x = parse(a), y = parse(b);
  if (!x || !y) return false;
  for (let i = 0; i < 3; i++) if (x.n[i] !== y.n[i]) return x.n[i] > y.n[i];
  if (!x.pre.length || !y.pre.length) return !x.pre.length && y.pre.length > 0;
  for (let i = 0; i < Math.min(x.pre.length, y.pre.length); i++) {
    const p = x.pre[i], q = y.pre[i];
    if (p === q) continue;
    const pn = /^\d+$/.test(p), qn = /^\d+$/.test(q);
    if (pn && qn) return +p > +q;
    if (pn !== qn) return qn;
    return p > q;
  }
  return x.pre.length > y.pre.length;
}
