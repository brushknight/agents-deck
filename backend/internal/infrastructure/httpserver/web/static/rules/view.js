// Viewing another machine of the workspace (docs/protocol.md, "Viewing
// another machine"): which machines the switcher offers and why not, what
// a refused password says, what a view that ended says, and the rules of
// this machine's own view password. Pure functions, no DOM. Every name and
// word that comes from another machine is returned as plain text.

import { hhmm } from './time.js';
import { plural } from './words.js';
import { agentsOn, awayFor } from './machines.js';

// The shortest and longest view password the service takes.
export const MIN_PASSWORD = 12;
export const MAX_PASSWORD = 256;

// A machine's row in the switcher:
//   'self'   this machine
//   'open'   it can be viewed: a click asks for its password
//   'away'   it is out of reach
//   'locked' this machine is locked out of it after wrong passwords
//   'off'    it has no view password, so viewing is off there
//   'old'    its version is from before viewing
// rowsOf gives one per machine, this one first: { kind, name, color, title,
// sub, note (under the name on the button), tag, bad, on (the one on
// screen now), disabled }.
//   ms       GET /admin/v1/machines (this machine's)
//   agents   this machine's deck (counts per machine)
//   o        { viewing: the machine on screen or '', locks: { name: until
//            (ms) }, here: 'Mac' or 'machine', platform (this machine's,
//            in words), viewedPlatform (the viewed machine's), now (ms) }
export function rowsOf(ms, agents, o = {}) {
  const now = o.now ?? Date.now();
  const away = ms?.words?.away || 'out of reach';
  const count = (name) => { const n = agentsOn(ms, agents, name); return n ? plural(n, 'agent') : ''; };
  const words = (...w) => w.filter(Boolean).join(' · ');
  const self = {
    kind: 'self', name: ms?.name || '', color: ms?.color, title: `${ms?.name || ''} · this ${o.here || 'computer'}`,
    sub: words(o.platform, count(ms?.name)), note: `this ${o.here || 'computer'}`, on: !o.viewing, disabled: false,
  };
  const rows = (ms?.machines || []).map((m) => {
    const on = o.viewing === m.name;
    const row = { kind: 'open', name: m.name, color: m.color, title: m.name, sub: words(on ? o.viewedPlatform : '', count(m.name), 'online'), note: (on && o.viewedPlatform) || 'online', on, disabled: false };
    const until = o.locks?.[m.name] || 0;
    if (m.reachable === false) {
      Object.assign(row, { kind: 'away', tag: away, disabled: true, note: away, sub: m.awaySince ? `${away} for ${awayFor(m.awaySince, now)}` : away });
    } else if (until > now) {
      Object.assign(row, { kind: 'locked', tag: `locked until ${hhmm(new Date(until))}`, bad: true, disabled: true, sub: count(m.name) || 'online' });
    } else if (m.view === 'off') {
      Object.assign(row, { kind: 'off', tag: 'viewing off', disabled: true });
    } else if (m.view === 'old') {
      Object.assign(row, { kind: 'old', tag: 'needs an update', disabled: true, sub: `${m.version || 'an older version'} · update it first` });
    }
    return row;
  });
  return [self, ...rows];
}

// offHint: what the switcher says under a machine with viewing off.
export const offHint = (name) => `Viewing is off on ${name}. To turn it on, set a view password there: on its Machines page, or in a terminal on ${name}.`;
export const OFF_COMMAND = 'agentctl machines view-password set';

// SWITCHER_FOOT: the line at the foot of the switcher's menu.
export const SWITCHER_FOOT = 'Pick a machine to see the deck as it has it: its tools, boards, settings and updates. It asks for that machine\'s view password every time. Read-only.';

// problemOf: what the password prompt says when a view didn't open. e is
// the request's error (data/client.js ApiError: status, message, data with
// the service's reason). It returns { kind, text, until }:
//   'wrong'   a wrong password: text says how many tries are left
//   'locked'  locked out: until (ms) is when it ends
//   'off', 'old', 'away'   the machine can't be viewed now
//   'error'   anything else, in the service's words
export function problemOf(e, name, now = Date.now()) {
  const d = e?.data || {};
  switch (d.reason) {
    case 'wrong': {
      const left = Number.isInteger(d.left) && d.left > 0 ? d.left : 0;
      return { kind: 'wrong', text: left ? `Wrong password. ${left} ${left === 1 ? 'try' : 'tries'} left.` : 'Wrong password.' };
    }
    case 'locked': {
      const at = Date.parse(d.until);
      const until = Number.isFinite(at) && at > now ? at : now + Math.max(1, Number(d.retryAfter) || 60) * 1000;
      // all: every machine is locked out there, not this one alone.
      return { kind: 'locked', until, all: d.all === true, text: lockedText(until, d.all === true) };
    }
    case 'off': return { kind: 'off', text: `Viewing is off on ${name}. Set a view password there first.` };
    case 'old': return { kind: 'old', text: `${name} runs a version from before viewing. Update it first.` };
    case 'away': return { kind: 'away', text: `${name} is out of reach. Try again when it is back.` };
    default: return { kind: 'error', text: String(e?.message || 'The view didn\'t open.') };
  }
}

export const lockedText = (until, all = false) => `Too many wrong passwords${all ? ' from all machines' : ''}. Try again at ${hhmm(new Date(until))}.`;
// lockedNote: the second line. Nothing but time lifts a lock: not a right
// password, not a new one.
export const lockedNote = (name, here, all = false) => (all
  ? `No machine can view ${name} until then. Only time lifts the lock.`
  : `Only this ${here || 'computer'} is locked out of ${name}. Only time lifts the lock.`);

// endedText: the toast when a view ends by itself. why is the service's
// word for how it ended (domain/viewpass: idle, ran out, ended by the
// owner, password changed, machine removed, scope lowered, opened again).
export function endedText(name, why) {
  switch (why) {
    case 'idle': case 'ran out': return `The view of ${name} ran out. Pick ${name} again and enter its password.`;
    case 'ended by the owner': return `${name} ended the view.`;
    case 'password changed': return `${name}'s password changed. The view ended.`;
    case 'scope lowered': return `This machine may no longer view ${name}. The view ended.`;
    case 'machine removed': return `${name} is no longer in this workspace. The view ended.`;
    case 'opened again': return `The view of ${name} was opened again somewhere else. This one ended.`;
    default: return `The view of ${name} ended. Pick ${name} again and enter its password.`;
  }
}

// minutesLeft: how long an open view still has: "14 min left". expires is
// when it ends at the latest (ISO).
export function minutesLeft(expires, now = Date.now()) {
  const ms = Date.parse(expires) - now;
  if (!Number.isFinite(ms)) return '';
  return `${Math.max(1, Math.ceil(ms / 60000))} min left`;
}

// passwordProblem: why the two fields of a new view password can't be
// used yet; '' when they can.
export function passwordProblem(first, again) {
  const n = [...(first || '')].length;
  if (n < MIN_PASSWORD) return `At least ${MIN_PASSWORD} characters.`;
  if (n > MAX_PASSWORD) return `At most ${MAX_PASSWORD} characters.`;
  if (first !== again) return 'The two don\'t match.';
  return '';
}

// PASSWORD_NOTE: under the two fields.
export const PASSWORD_NOTE = `At least ${MIN_PASSWORD} characters. It is never shown again. Use a different one on each machine.`;

// sinceDay: "12 Dec", for "On since 12 Dec".
export function sinceDay(iso) {
  const d = new Date(iso);
  return Number.isFinite(d.getTime()) ? d.toLocaleDateString('en-GB', { day: 'numeric', month: 'short' }) : '';
}

// PASSWORD_NOTES: under the fields, for each thing the card can ask.
export const PASSWORD_NOTES = {
  set: PASSWORD_NOTE,
  change: `The new one needs at least ${MIN_PASSWORD} characters. Every open view ends.`,
  off: 'Enter the current password to turn viewing off. Every open view ends.',
  reset: 'For a password you forgot. Every open view ends, locked-out machines stay locked out, and this machine says for a day that the password was reset.',
};

// passwordFormProblem: why the card's fields can't be sent ('' when they
// can). mode is set, change, off or reset.
export function passwordFormProblem(mode, { current = '', first = '', again = '' } = {}) {
  if ((mode === 'change' || mode === 'off') && !current) return 'Enter the current password.';
  return mode === 'off' ? '' : passwordProblem(first, again);
}

// marksText: what the card says for a day after the password changed in
// a way its owner should know of: a first password turned viewing on
// (viewPassword.first, firstBy), or it was reset without the old one
// (reset, resetBy). '' when neither. The marks stay when viewing was
// turned off again since, so they don't depend on "set".
export function marksText(status) {
  const by = (who) => (who ? ` (${who})` : '');
  const out = [];
  const first = status?.first ? sinceDay(status.first) : '';
  if (first) out.push(`A first password turned viewing on on ${first}${by(status.firstBy)}.`);
  const reset = status?.reset ? sinceDay(status.reset) : '';
  if (reset) out.push(`It was reset without the old one on ${reset}${by(status.resetBy)}.`);
  return out.join(' ');
}

// viewersOf: who views this machine now and who is locked out, from GET
// /admin/v1/machines/views, as rows: { kind: 'all', 'viewing' or 'locked',
// name, title, sub }. 'all' is first: viewing is locked for every machine
// (20 wrong passwords within an hour), or the count can't be read. here is
// "Mac" or "machine".
export function viewersOf(views, here = 'machine', now = Date.now()) {
  const rows = [];
  const all = views?.all || {};
  const until = Date.parse(all.lockedUntil);
  if (all.unreadable) {
    rows.push({ kind: 'all', name: '', title: 'No machine can view this one', sub: `The count of wrong passwords can't be read: ${all.unreadable}` });
  } else if (Number.isFinite(until) && until > now) {
    // 20 wrong passwords in an hour lock viewing for every machine, and so do 50 in a day.
    const count = (k, span) => (Number.isInteger(all[k]) && all[k] > 0 ? `${all[k]} in the last ${span}` : '');
    const counts = [count('wrong', 'hour'), count('wrongDay', 'day')].filter(Boolean).join(', ');
    const n = counts ? `Wrong passwords: ${counts}. ` : '';
    rows.push({ kind: 'all', name: '', title: `Viewing is locked for every machine until ${hhmm(new Date(until))}`, sub: `${n}Only time lifts the lock.` });
  }
  for (const v of views?.views || []) {
    rows.push({
      kind: 'viewing', name: v.viewer, title: `${v.viewer} is viewing this ${here}`,
      sub: `since ${hhmm(new Date(v.opened))} · read-only · it ends by itself after 15 min without use`,
    });
  }
  for (const l of views?.locked || []) {
    rows.push({ kind: 'locked', name: l.viewer, title: `${l.viewer} is locked out until ${hhmm(new Date(l.until))}`, sub: `Wrong passwords from ${l.viewer}. Only time lifts the lock.` });
  }
  return rows;
}

// platformWord: a machine's platform as the switcher says it ("macOS",
// "Linux"), from the system's "darwin/arm64"; '' when it isn't known.
export function platformWord(platform) {
  const os = String(platform || '').split('/')[0];
  return { darwin: 'macOS', linux: 'Linux', windows: 'Windows' }[os] || '';
}

// hereWord: what this computer is called in a sentence: "Mac" or "machine".
export const hereWord = (platform) => (String(platform || '').startsWith('darwin') ? 'Mac' : 'machine');
