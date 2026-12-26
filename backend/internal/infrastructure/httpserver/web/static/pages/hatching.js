// Hatching you witness: an egg that has eaten enough waits, ready, until you
// open its agent or its pet. Then it bursts (1.4 s) and the service hatches
// it; every screen sees the new pet.
//
// Hatching(ctx):
//   visible()   the page is on screen (an egg hatches only while you look)
//   toast(text, bad)   a note at the bottom: the hatch didn't work
//   after()     read the state again and redraw, once the service answered
// Returns { fx(a), see(a) }: fx is what a pet's drawing takes ({ hatching,
// born }: the egg bursting, the pet popping in); see(a) says you see the
// agent: a ready egg hatches.

import * as commands from '../data/commands.js';

const HATCH_MS = 1400;

export function Hatching(ctx) {
  // id → when the burst ends (0 once asked, until the state shows it hatched)
  const hatching = new Map();
  // id → when the pop-in ends
  const bornUntil = new Map();

  const fx = (a) => ({ hatching: Date.now() < (hatching.get(a.id) || 0), born: Date.now() < (bornUntil.get(a.id) || 0) });

  function see(a) {
    if (!a.pet?.ready && hatching.get(a.id) === 0) hatching.delete(a.id); // it hatched
    if (!a?.pet?.ready || hatching.has(a.id) || !ctx.visible()) return;
    hatching.set(a.id, Date.now() + HATCH_MS);
    setTimeout(async () => {
      hatching.set(a.id, 0);
      try {
        await commands.petHatch(a.id);
        bornUntil.set(a.id, Date.now() + 1500);
      } catch (ex) { if (ex.status !== 409 && ex.status !== 401) ctx.toast(ex.message, true); }
      await ctx.after();
    }, HATCH_MS);
  }

  return { fx, see };
}
