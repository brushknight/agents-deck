// The server's clock, and how long ago on it. The page sets the skew from
// each state it gets (setSkew). No DOM.
import { age } from './words.js';

// The server's clock minus this computer's (ms), so "2m ago" matches the deck.
let skew = 0;
export const setSkew = (ms) => { skew = Number.isFinite(ms) ? ms : 0; };
export const now = () => Date.now() + skew;
// "3m", "2d": how long ago, on the server's clock (rules/words.js age).
export const rel = (iso) => age(iso, now());
// "last active 3h ago", or "" while the deck doesn't know.
export const lastActive = (a) => {
  const r = a.lastActive ? rel(a.lastActive) : '';
  if (!r) return '';
  return ageMin(a.lastActive) < 1 ? 'last active just now' : `last active ${r} ago`;
};
export const ageMin = (iso) => (now() - Date.parse(iso)) / 60000;
