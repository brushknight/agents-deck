// The deck's pages: 16 spots each (the wall panel's 4 x 4), and the "Needs
// you" screen one step left of the first. Pure functions on the agents of
// /v1/state, no DOM.

import { onNeedsYouScreen } from './agent.js';

export const SPOTS = 16;
// NEEDS: the "Needs you" screen's page number, in Panel view.
export const NEEDS = -1;

// bySlot: the agents in the deck's order.
export const bySlot = (agents) => [...agents].sort((x, y) => (x.slot ?? 999) - (y.slot ?? 999));
// pageCount: how many pages the deck has: up to its last agent, one at least.
export const pageCount = (agents) => {
  const last = agents.length ? Math.max(...agents.map((a) => a.slot ?? 0)) : 0;
  return Math.floor(last / SPOTS) + 1;
};
// pageOf: the page an agent is on.
export const pageOf = (a) => Math.floor((a.slot ?? 0) / SPOTS);

// needsYouSpots: the "Needs you" screen, as on the wall panel and in the
// menu bar app: the agents at work, asking or hungry, each in the spot the
// service gave it (attentionSlot), or in deck order from a service that
// gives none. count: how many are on it.
export function needsYouSpots(agents) {
  const spots = Array(SPOTS).fill(null);
  let placed = 0;
  for (const a of agents) {
    const s = a.attentionSlot || 0;
    if (s >= 1 && s <= SPOTS && !spots[s - 1]) { spots[s - 1] = a; placed++; }
  }
  const wanting = bySlot(agents).filter(onNeedsYouScreen);
  if (!placed && wanting.length) {
    wanting.slice(0, SPOTS).forEach((a, i) => { spots[i] = a; });
    return { spots, count: wanting.length };
  }
  return { spots, count: placed + wanting.filter((a) => !a.attentionSlot).length };
}
