// The pixel critter: Claude's block and the Codex onigiri, in every pose,
// as SVG markup. Pure functions and data, no DOM: atoms/sprite.js puts it on
// the page. Mirrors art/critter_art.dart (the panel), panel-core and the t4s3
// panel's critter.c. The hats are art/hats.js.
import { hatSVG } from './hats.js';

// Pixel critter (viewBox 0 -4 18 13; mirrors art/critter_art.dart on the panel): Claude's flat
// 12×6 block with 1×2 arms, on short legs, wearing its working folder's hat. Colours
// come from CSS: .b = var(--body), .c / .cx = var(--cut) (the background behind it).
export const BODY = 'M1 0h12v6h-12z';
export const LEGS_A = [2, 4, 9, 11];
export const LEGS_B = [3, 5, 8, 10];
export const critterLegs = (xs, cls = '') => xs.map((x) => `<rect class="b ${cls}" x="${x}" y="6" width="1" height="1.6"/>`).join('');
// Codex onigiri: a rounded rice triangle wrapped in nori, on two little feet that
// step in turn (legs B lifts the left foot).
export const botFeet = (xs, cls = '') => `<rect class="b ${cls}" x="3.5" y="${xs === LEGS_B ? 6.4 : 7}" width="2" height="1.4"/><rect class="b ${cls}" x="8.5" y="7" width="2" height="1.4"/>`;
export const BOT_BODY = 'M6 -3h2v1h1v1h1v1h1v1h1v2h1v2h1v1h-1v1h-12v-1h-1v-1h1v-2h1v-2h1v-1h1v-1h1v-1h1z';
export const BOT_NORI = '<rect class="c" x="4" y="5.4" width="6" height="1.6"/>';
let legs = critterLegs;
export const eyesOpen = (y) => `<rect class="c" x="4" y="${y}" width="1" height="2"/><rect class="c" x="9" y="${y}" width="1" height="2"/>`;
export const eyesOpenAt = (y, h) => `<rect class="c" x="4" y="${y}" width="1" height="${h}"/><rect class="c" x="9" y="${y}" width="1" height="${h}"/>`;
export const eyesShut = '<rect class="c" x="3.5" y="3.2" width="2" height="0.55"/><rect class="c" x="8.5" y="3.2" width="2" height="0.55"/>';
export const DOTS = '<g class="dots"><rect class="b" x="14.6" y="-2.6" width="0.9" height="0.9"/><rect class="b" x="15.9" y="-2.6" width="0.9" height="0.9"/><rect class="b" x="17.2" y="-2.6" width="0.8" height="0.9"/></g>';
export const pixels = (rows, x0, w, cls, h = 0.9, y0 = -4) => `<g class="${cls}">` + rows.flatMap((row, r) => [...row].map((ch, c) =>
  ch === '#' ? `<rect class="b" x="${x0 + c * w}" y="${y0 + r * h}" width="${w}" height="${h}"/>` : '')).join('') + '</g>';

// The critter's bubble bitmaps ('#' = a pixel), shared with the pets
// (art/petPoses.js), which draw them on whole pixels.
export const GLYPH = {
  mag: ['.##..', '#..#.', '#..#.', '.##..', '....#'],
  prompt: ['#..', '.#.', '#..'],
  globe: ['.###.', '#.#.#', '#####', '#.#.#', '.###.'],
  globe2: ['.###.', '##.##', '#####', '##.##', '.###.'],
  cookie: ['.###.', '##.##', '#####', '#.###', '.###.'],
  ask: ['###', '..#', '.#.', '...', '.#.'],
  bang: ['#', '#', '#', '.', '#'],
};

export const MINI = (x, y, s) => `<g transform="translate(${x} ${y}) scale(${s})"><g class="bob"><path class="b" d="${BODY}"/>` +
  '<rect class="b" x="0" y="2" width="1" height="2"/><rect class="b" x="13" y="2" width="1" height="2"/>' +
  `<rect class="c" x="4" y="1.5" width="1" height="2"/><rect class="c" x="9" y="1.5" width="1" height="2"/></g>${critterLegs(LEGS_A, 'la')}${critterLegs(LEGS_B, 'lb')}</g>`;

// Poses of a working agent: its hat animates; every other pose keeps it still.
export const WORKING_POSES = new Set(['run', 'think', 'read', 'write', 'bash', 'web', 'plan', 'delegate', 'compact']);

export function spriteSVG(pose, species = 'claude', hat = null, opts = {}) {
  const bot = species === 'codex';
  const working = WORKING_POSES.has(pose);
  if (pose === 'write') pose = 'bash'; // writing looks like bash for now
  legs = bot ? botFeet : critterLegs;
  let body = bot ? `<path class="b" d="${BOT_BODY}"/>${pose === 'exit' ? '' : BOT_NORI}` : `<path class="b" d="${BODY}"/>`, eyes, feet = legs(LEGS_A), bubble = '', grp = '';
  // Arms: 1×2 beside the body, at their top row (2 = hanging down).
  const arm = (l, r, cls = '') => bot
    ? `<rect class="b ${cls}" x="1" y="${l - 1}" width="1" height="2"/><rect class="b ${cls}" x="12" y="${r - 1}" width="1" height="2"/>`
    : `<rect class="b ${cls}" x="0" y="${l}" width="1" height="2"/><rect class="b ${cls}" x="13" y="${r}" width="1" height="2"/>`;
  let arms = arm(2, 2), held = '';
  switch (pose) {
    case 'think':
      eyes = `<g class="glance">${eyesOpenAt(1, 1.5)}</g>`; arms = arm(2, 1);
      bubble = '<rect class="b t1" x="14.3" y="-0.9" width="0.6" height="0.6"/><rect class="b t2" x="15.3" y="-2.1" width="0.9" height="0.9"/><rect class="b t3" x="16.5" y="-3.8" width="1.3" height="1.3"/>';
      break;
    case 'read':
      eyes = `<g class="scan">${eyesOpen(2)}</g>`;
      bubble = pixels(GLYPH.mag, 14.6, 0.75, '', 0.75);
      break;
    case 'bash':
      eyes = eyesOpen(2); feet = legs(LEGS_A, 'la fast') + legs(LEGS_B, 'lb fast'); grp = 'bob fast';
      bubble = pixels(GLYPH.prompt, 14.5, 0.7, '', 0.8, -3.7) + '<rect class="b cursor" x="16.5" y="-1.7" width="1.2" height="0.5"/>';
      break;
    case 'web':
      eyes = '<rect class="c" x="4.4" y="1" width="1" height="2"/><rect class="c" x="9.4" y="1" width="1" height="2"/>';
      bubble = pixels(GLYPH.globe, 14.4, 0.72, 'la slow', 0.72, -4.2) +
        pixels(GLYPH.globe2, 14.4, 0.72, 'lb slow', 0.72, -4.2);
      break;
    case 'plan':
      eyes = eyesOpen(2);
      bubble = [0, 1, 2].map((i) => { const y = -3.9 + i * 1.25;
        return `<rect class="b" x="14.4" y="${y}" width="0.9" height="0.9"/><rect class="c tick${i}" x="14.6" y="${y + 0.2}" width="0.5" height="0.5"/><rect class="b" x="15.6" y="${y + 0.25}" width="2.2" height="0.45"/>`; }).join('');
      break;
    case 'delegate':
      eyes = eyesOpen(2); feet = legs(LEGS_A, 'la') + legs(LEGS_B, 'lb'); grp = 'bob'; arms = arm(2, 1, 'la') + arm(1, 2, 'lb');
      bubble = MINI(14.4, 3.2, 0.26);
      break;
    case 'hungry':
      // Eyes up at a bobbing cookie; the mouth chomps open and shut.
      eyes = '<rect class="c" x="4.6" y="1" width="1" height="2"/><rect class="c" x="9.6" y="1" width="1" height="2"/>' +
        (bot ? '<rect class="c la slow" x="6.2" y="3.4" width="1.6" height="1.4"/><rect class="c lb slow" x="6.2" y="4" width="1.6" height="0.5"/>'
          : '<rect class="c la slow" x="6.2" y="4.2" width="2.2" height="1.6"/><rect class="c lb slow" x="6.2" y="4.8" width="2.2" height="0.5"/>');
      bubble = `<g class="bobc">${pixels(GLYPH.cookie, 14.3, 0.75, '', 0.75, -4.2)}</g>`;
      break;
    case 'celebrate': {
      eyes = [4.5, 9.5].map((x) => `<path class="cx" stroke-width="0.55" d="M${x - 1} 3.3 L${x} 2.2 L${x + 1} 3.3"/>`).join('');
      grp = 'hop'; feet = `<g class="hop">${legs(LEGS_A)}</g>`; arms = arm(0, 0);
      // The finish flag in the raised hand: a pole and a 3×2 checker that waves
      // by swapping its squares.
      const checker = (phase, cls) => `<g class="${cls}">` + [0, 1, 2].flatMap((cx) => [0, 1].map((cy) =>
        `<rect class="${(cx + cy + phase) % 2 ? 'c' : 'fl'}" x="${15 + cx}" y="${-4 + cy}" width="1" height="1"/>`)).join('') + '</g>';
      held = `<rect class="fl" x="14" y="-4" width="1" height="6"/>${checker(0, 'la')}${checker(1, 'lb')}`;
      const plus = (x, y, i) => `<g class="spark s${i}"><rect class="b" x="${x - 0.5}" y="${y}" width="1.5" height="0.5"/><rect class="b" x="${x}" y="${y - 0.5}" width="0.5" height="1.5"/></g>`;
      bubble = plus(16.4, -6.2, 0) + plus(18.2, -4.4, 1);
      break;
    }
    case 'run':
      eyes = eyesOpen(2); feet = legs(LEGS_A, 'la') + legs(LEGS_B, 'lb'); bubble = DOTS; grp = 'bob'; arms = arm(2, 1, 'la') + arm(1, 2, 'lb'); break;
    case 'wait':
      eyes = eyesOpen(1); bubble = pixels(GLYPH.ask, 14.5, 1.1, 'blink'); break;
    case 'err':
      eyes = [3.8, 8.8].map((x) => `<path class="cx" stroke-width="0.55" d="M${x - 0.4} 1.8 l1.8 2.2 M${x + 1.4} 1.8 l-1.8 2.2"/>`).join('');
      arms = arm(0, 0); // both up in alarm
      bubble = pixels(GLYPH.bang, 15.6, 1.2, 'bang'); break;
    case 'start':
      eyes = eyesOpen(2); bubble = DOTS; break;
    case 'compact': {
      // Compacting the conversation: squeezed flat and springing back, eyes
      // strained "> <", while a stack of pages presses into one.
      eyes = '<path class="cx" stroke-width="0.55" d="M3.6 1.9 L4.8 2.7 L3.6 3.5 M10.4 1.9 L9.2 2.7 L10.4 3.5"/>';
      grp = 'squash';
      const bar = (y, cls) => `<rect class="b ${cls}" x="14.6" y="${y}" width="3.2" height="0.6"/>`;
      bubble = bar(-3.8, 'press2') + bar(-2.7, 'press1') + bar(-1.6, '');
      break;
    }
    case 'exit':
      body += bot ? '<path class="c" d="M6 -1h2v1h1v1h1v2h1v2h1v1h-10v-1h1v-2h1v-2h1v-1h1z"/>' : '<path class="c" d="M2 1h10v4h-10z"/>';
      arms = ''; if (!bot) feet = '';
      eyes = '<rect class="b" x="4" y="3" width="1" height="1"/><rect class="b" x="9" y="3" width="1" height="1"/>'; break;
    default: // idle: asleep
      eyes = eyesShut;
      bubble = '<text class="zt zz" x="14.8" y="-0.6" font-size="3.2">z</text><text class="zt zz" x="16.6" y="-2.4" font-size="2.3">z</text>';
  }
  // The block's face sits half a row higher than the onigiri's.
  const face = bot ? eyes : `<g transform="translate(0 -0.5)">${eyes}</g>`;
  const hatG = hat ? hatSVG(hat, bot, pose === 'exit', working) : '';
  if (opts.bubble === false) bubble = '';
  return `<svg viewBox="0 -4 18 13" shape-rendering="crispEdges" aria-hidden="true" focusable="false"><g class="${grp}">${body}${arms}${face}${hatG}${held}</g>${feet}${bubble}</svg>`;
}
