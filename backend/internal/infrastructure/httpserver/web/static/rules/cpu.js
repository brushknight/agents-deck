// The CPU guard, as words (system.cpu from GET /admin/v1/system,
// docs/protocol.md): what the computer is called, the guard's numbers while
// it is on, and where the limit in use comes from. Pure, no DOM.

import { plural } from './words.js';
import { whenAt, whenShort } from './time.js';

// machineOf: 'Mac' on macOS, else 'computer'.
export const machineOf = (system) => ((system?.platform || '').startsWith('darwin') ? 'Mac' : 'computer');
// cpuOf: system.cpu, or null while the guard is off.
export const cpuOf = (system) => (system?.cpu?.available ? system.cpu : null);
// minutesSince: "3 minutes" since an ISO time, at least one.
export const minutesSince = (iso) => plural(Math.max(1, Math.round((Date.now() - Date.parse(iso)) / 60000)), 'minute');

// limitSays: the banner's words for the limit in use (c is system.cpu):
// where it comes from and until when.
export function limitSays(c) {
  const until = c.until ? ` until ${whenAt(c.until)}` : '';
  if (c.limitFrom === 'schedule') return `Your limit is ${c.limit}%${until}, from the schedule.`;
  if (c.limitFrom === 'override') return `Your limit is ${c.limit}%${until}, set by ${c.by || 'hand'}.`;
  return `Your limit is ${c.limit}%${c.scheduled ? until : ''}.`;
}

// cpuSecond: the strip's CPU cell, its second line; machine is machineOf's.
export function cpuSecond(c, machine) {
  if (c.busy) return machine === 'Mac' ? 'Mac busy' : 'busy';
  if (c.limitFrom === 'override') return c.until ? `${c.limit}% till ${whenShort(c.until)}` : `limit ${c.limit}%`;
  return c.scheduled ? `limit ${c.limit}%` : 'calm';
}
