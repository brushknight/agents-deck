// A pet's stages, levels and moods, as the API gives them: pure functions
// and data, no DOM. The pixel art is art/pets.js.

export const STAGES = ['egg', 'baby', 'kid', 'grown', 'strong', 'mighty', 'legend'];
export const STAGE_NAMES = { egg: 'Egg', baby: 'Baby', kid: 'Kid', grown: 'Grown-up', strong: 'Strong', mighty: 'Mighty', legend: 'Legend' };
export const STAGE_LEVEL = { egg: 0, baby: 1, kid: 5, grown: 10, strong: 20, mighty: 30, legend: 40 };
export const MAX_HEARTS = 4;
export const MOOD_NAMES = { fed: 'fed', hungry: 'hungry', weak: 'weak', asleep: 'hibernating' };

// The food that reaches level n, as the service counts it (internal/pets).
// The levels can be changed in config.json, so they are worked out from the
// pet's own numbers: a hatched pet's levelFrom and nextAt give the step, an
// egg's nextAt the first level (its step is the default, 1.25).
export function levelAt(n, pet) {
  if (n < 1) return 0;
  let first = 50000, step = 1.25;
  const lv = pet?.level || 0;
  if (lv >= 1 && pet.levelFrom > 0 && pet.nextAt > pet.levelFrom) {
    step = pet.nextAt / pet.levelFrom;
    first = pet.levelFrom / step ** (lv - 1);
  } else if (pet?.nextAt > 0 && !lv) first = pet.nextAt;
  return Math.round(first * step ** (n - 1));
}
// What it is: "Egg", "Kid", "Builder", "Strong Builder". Builder is the only
// grown-up shape so far.
export function petKind(pet) {
  const s = pet?.stage || 'egg';
  if (s === 'egg' || s === 'baby' || s === 'kid') return STAGE_NAMES[s];
  return s === 'grown' ? 'Builder' : `${STAGE_NAMES[s]} Builder`;
}
