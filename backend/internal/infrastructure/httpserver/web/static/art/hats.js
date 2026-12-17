// The deck's hats: their pixel art, colours and SVG. Pure functions and data,
// no DOM. firmware/devices/t4s3-panel/tools/gen_hats.mjs reads HAT_ART from
// this file.

// Hats: bitmap rows placed at (x, top); a = the hat's colour, b = its shade,
// c = highlight, d = near-black; extras are single cells (x, y, key). Every hat
// has a still version and the frames it cycles through while its agent works,
// for the critter and for the onigiri (narrower, sitting over its tip). The
// bandana's knot and tails sit on the left. Mirrors art/hats.dart; generated
// from the approved design, so edit both together.
export const HAT_ART = {
  "hard hat": {
  ms: 400,
  critterStill: { x: 0, top: -4, rows: ["....aaaaa.....", "...acaaaaa....", "..aaaaaaaaa...", ".bbbbbbbbbbbb."], extras: [] },
  critter: [
    { x: 0, top: -4, rows: ["....aaaaa.....", "...acaaaaa....", "..aaaaccaaa...", ".bbbbbbbbbbbb."], extras: [] },
    { x: 0, top: -4, rows: ["....aaaaa.....", "...acaaaaa....", "..aaaabbaaa...", ".bbbbbbbbbbbb."], extras: [] },
  ],
  onigiriStill: { x: 0, top: -3, rows: [".....aaaa.....", "....acaaaa....", "...bbbbbbbb..."], extras: [] },
  onigiri: [
    { x: 0, top: -3, rows: [".....aaaa.....", "....acccaa....", "...bbbbbbbb..."], extras: [] },
    { x: 0, top: -3, rows: [".....aaaa.....", "....acbbaa....", "...bbbbbbbb..."], extras: [] },
  ],
  },
  cap: {
  ms: 300,
  critterStill: { x: -3, top: -3, rows: ["........aaaaaa", ".......aaaaacaa", "bbbbbbbbbbbbbbb"], extras: [] },
  critter: [
    { x: -3, top: -3, rows: ["........aaaaaa", ".......aaaaacaa", "bbbbbbbbbbbbbbb"], extras: [] },
    { x: -3, top: -3, rows: ["........aaaaaa", ".......aaaaacaa", "bbbbbbbbbbbbbbb"], extras: [] },
    { x: -3, top: -3, rows: ["........aaaaaa", ".......aaaaacaa", "...bbbbbbbbbbbb"], extras: [[-3, 0, "b"], [-2, 0, "b"]] },
    { x: -3, top: -3, rows: ["........aaaaaa", ".......aaaaacaa", "bbbbbbbbbbbbbbb"], extras: [] },
  ],
  onigiriStill: { x: -1, top: -3, rows: ["......aaaa", ".....aaacaa", "bbbbbbbbbbbb"], extras: [] },
  onigiri: [
    { x: -1, top: -3, rows: ["......aaaa", ".....aaacaa", "bbbbbbbbbbbb"], extras: [] },
    { x: -1, top: -3, rows: ["......aaaa", ".....aaacaa", "bbbbbbbbbbbb"], extras: [] },
    { x: -1, top: -3, rows: ["......aaaa", ".....aaacaa", "..bbbbbbbbbb"], extras: [[-1, 0, "b"]] },
    { x: -1, top: -3, rows: ["......aaaa", ".....aaacaa", "bbbbbbbbbbbb"], extras: [] },
  ],
  },
  beanie: {
  ms: 350,
  critterStill: { x: 0, top: -4, rows: [".....cc.......", "....aaaaaa....", "...aaaaaaaa...", "..babababab..."], extras: [] },
  critter: [
    { x: 0, top: -4, rows: [".....cc.......", "....aaaaaa....", "...aaaaaaaa...", "..babababab..."], extras: [] },
    { x: 0, top: -3, rows: ["....aaaaaa....", "...aaaaaaaa...", "..babababab..."], extras: [[5, -5, "c"], [6, -5, "c"]] },
  ],
  onigiriStill: { x: 0, top: -4, rows: ["......cc......", ".....aaaa.....", "....aaaaaa....", "...babababa..."], extras: [] },
  onigiri: [
    { x: 0, top: -4, rows: ["......cc......", ".....aaaa.....", "....aaaaaa....", "...babababa..."], extras: [] },
    { x: 0, top: -3, rows: [".....aaaa.....", "....aaaaaa....", "...babababa..."], extras: [[6, -5, "c"], [7, -5, "c"]] },
  ],
  },
  helmet: {
  ms: 280,
  critterStill: { x: 0, top: -4, rows: ["....aaaaaa....", "...aaaaaaaa...", "..aaaacaaaaa..", "..bbbbbbbbbb.."], extras: [] },
  critter: [
    { x: 0, top: -4, rows: ["....aaaaaa....", "...aaaaaaaa...", "..acaaaaaaaa..", "..bbbbbbbbbb.."], extras: [] },
    { x: 0, top: -4, rows: ["....aaaaaa....", "...aaaaaaaa...", "..aaaaacaaaa..", "..bbbbbbbbbb.."], extras: [] },
    { x: 0, top: -4, rows: ["....aaaaaa....", "...aaaaaaaa...", "..aaaaaaaaca..", "..bbbbbbbbbb.."], extras: [] },
    { x: 0, top: -4, rows: ["....aaaaaa....", "...aaaaaaaa...", "..aaaaaaaaaa..", "..bbbbbbbbbb.."], extras: [] },
  ],
  onigiriStill: { x: 0, top: -3, rows: [".....aaaa.....", "....aacaaa....", "...bbbbbbbb..."], extras: [] },
  onigiri: [
    { x: 0, top: -3, rows: [".....aaaa.....", "....acaaaa....", "...bbbbbbbb..."], extras: [] },
    { x: 0, top: -3, rows: [".....aaaa.....", "....aaacaa....", "...bbbbbbbb..."], extras: [] },
    { x: 0, top: -3, rows: [".....aaaa.....", "....aaaaca....", "...bbbbbbbb..."], extras: [] },
    { x: 0, top: -3, rows: [".....aaaa.....", "....aaaaaa....", "...bbbbbbbb..."], extras: [] },
  ],
  },
  wizard: {
  ms: 300,
  critterStill: { x: 0, top: -5, rows: ["........a.....", ".......aa.....", "......aaca....", ".....aaaaaa...", "..bbbbbbbbbb.."], extras: [] },
  critter: [
    { x: 0, top: -5, rows: ["........a.....", ".......aa.....", "......aaca....", ".....aaaaaa...", "..bbbbbbbbbb.."], extras: [] },
    { x: 0, top: -5, rows: [".........a....", ".......aa.....", "......aaca....", ".....aaaaaa...", "..bbbbbbbbbb.."], extras: [[11, -6, "c"]] },
    { x: 0, top: -5, rows: ["........a.....", ".......aa.....", "......aaca....", ".....aaaaaa...", "..bbbbbbbbbb.."], extras: [] },
    { x: 0, top: -5, rows: [".......a......", ".......aa.....", "......aaca....", ".....aaaaaa...", "..bbbbbbbbbb.."], extras: [] },
  ],
  onigiriStill: { x: 0, top: -5, rows: ["......aa......", "......aa......", ".....acaa.....", "....aaaaaa....", "...bbbbbbbb..."], extras: [] },
  onigiri: [
    { x: 0, top: -5, rows: ["......a.......", "......aa......", ".....acaa.....", "....aaaaaa....", "...bbbbbbbb..."], extras: [] },
    { x: 0, top: -5, rows: [".......a......", "......aa......", ".....acaa.....", "....aaaaaa....", "...bbbbbbbb..."], extras: [[9, -6, "c"]] },
    { x: 0, top: -5, rows: ["......a.......", "......aa......", ".....acaa.....", "....aaaaaa....", "...bbbbbbbb..."], extras: [] },
    { x: 0, top: -5, rows: [".....a........", "......aa......", ".....acaa.....", "....aaaaaa....", "...bbbbbbbb..."], extras: [] },
  ],
  },
  beret: {
  ms: 300,
  critterStill: { x: 0, top: -4, rows: ["......b.......", "...aaaaaaaa...", "..aaaaaaaaaaa.", "...bbbbbbbb..."], extras: [] },
  critter: [
    { x: 0, top: -4, rows: ["......b.......", "...aaaaaaaa...", "..aaaaaaaaaaa.", "...bbbbbbbb..."], extras: [] },
    { x: 0, top: -4, rows: [".......b......", "...aaaaaaaa...", "..aaaaaaaaaaa.", "...bbbbbbbb..."], extras: [] },
    { x: 0, top: -4, rows: ["......b.......", "...aaaaaaaa...", "..aaaaaaaaaaa.", "...bbbbbbbb..."], extras: [] },
    { x: 0, top: -4, rows: [".....b........", "...aaaaaaaa...", "..aaaaaaaaaaa.", "...bbbbbbbb..."], extras: [] },
  ],
  onigiriStill: { x: 0, top: -4, rows: ["......bb......", "....aaaaaa....", "..aaaaaaaaaa..", "....bbbbbb...."], extras: [] },
  onigiri: [
    { x: 0, top: -4, rows: ["......b.......", "....aaaaaa....", "..aaaaaaaaaa..", "....bbbbbb...."], extras: [] },
    { x: 0, top: -4, rows: [".......b......", "....aaaaaa....", "..aaaaaaaaaa..", "....bbbbbb...."], extras: [] },
    { x: 0, top: -4, rows: ["......b.......", "....aaaaaa....", "..aaaaaaaaaa..", "....bbbbbb...."], extras: [] },
    { x: 0, top: -4, rows: [".....b........", "....aaaaaa....", "..aaaaaaaaaa..", "....bbbbbb...."], extras: [] },
  ],
  },
  chef: {
  ms: 450,
  critterStill: { x: 0, top: -4, rows: ["...cc.cc.cc...", "..cccccccccc..", "...cccccccc...", "...aaaaaaaa..."], extras: [] },
  critter: [
    { x: 0, top: -4, rows: ["...cc.cc.cc...", "..cccccccccc..", "...cccccccc...", "...aaaaaaaa..."], extras: [] },
    { x: 0, top: -5, rows: ["....cccccc....", "..cccccccccc..", "..cccccccccc..", "...cccccccc...", "...aaaaaaaa..."], extras: [] },
  ],
  onigiriStill: { x: 0, top: -4, rows: ["....cccccc....", "....cccccc....", ".....cccc.....", "....aaaaaa...."], extras: [] },
  onigiri: [
    { x: 0, top: -4, rows: ["....cccccc....", "....cccccc....", ".....cccc.....", "....aaaaaa...."], extras: [] },
    { x: 0, top: -5, rows: [".....cccc.....", "....cccccc....", "....cccccc....", ".....cccc.....", "....aaaaaa...."], extras: [] },
  ],
  },
  crown: {
  ms: 280,
  critterStill: { x: 0, top: -4, rows: ["...a..aa..a...", "...aa.aa.aa...", "...aaaaaaaa...", "...acaacaaca.."], extras: [] },
  critter: [
    { x: 0, top: -4, rows: ["...c..aa..a...", "...aa.aa.aa...", "...aaaaaaaa...", "...acaacaaca.."], extras: [] },
    { x: 0, top: -4, rows: ["...a..ca..a...", "...aa.aa.aa...", "...aaaaaaaa...", "...acaacaaca.."], extras: [] },
    { x: 0, top: -4, rows: ["...a..ac..a...", "...aa.aa.aa...", "...aaaaaaaa...", "...acaacaaca.."], extras: [] },
    { x: 0, top: -4, rows: ["...a..aa..a...", "...aa.aa.aa...", "...aaaaaaaa...", "...acaacaaca.."], extras: [] },
  ],
  onigiriStill: { x: 0, top: -3, rows: ["....a.aa.a....", "....aaaaaa....", "....acaaca...."], extras: [] },
  onigiri: [
    { x: 0, top: -3, rows: ["....c.aa.a....", "....aaaaaa....", "....acaaca...."], extras: [] },
    { x: 0, top: -3, rows: ["....a.ca.a....", "....aaaaaa....", "....acaaca...."], extras: [] },
    { x: 0, top: -3, rows: ["....a.ac.a....", "....aaaaaa....", "....acaaca...."], extras: [] },
    { x: 0, top: -3, rows: ["....a.aa.a....", "....aaaaaa....", "....acaaca...."], extras: [] },
  ],
  },
  headphones: {
  ms: 320,
  critterStill: { x: 0, top: -3, rows: ["....aaaaaa....", "...a......a...", "..a........a.."], extras: [] },
  critter: [
    { x: 0, top: -3, rows: ["....aaaaaa....", "...a......a...", "..a........a.."], extras: [[-2, -1, "c"], [-1, -2, "c"]] },
    { x: 0, top: -3, rows: ["....aaaaaa....", "...a......a...", "..a........a.."], extras: [[-2, -2, "c"], [-1, -3, "c"]] },
    { x: 0, top: -3, rows: ["....aaaaaa....", "...a......a...", "..a........a.."], extras: [[-3, -3, "c"], [-2, -4, "c"], [-1, -1, "c"]] },
    { x: 0, top: -3, rows: ["....aaaaaa....", "...a......a...", "..a........a.."], extras: [[-2, -2, "c"]] },
  ],
  onigiriStill: { x: 0, top: -3, rows: [".....aaaa.....", "....a....a....", "...a......a..."], extras: [] },
  onigiri: [
    { x: 0, top: -3, rows: [".....aaaa.....", "....a....a....", "...a......a..."], extras: [[-1, -1, "c"], [0, -2, "c"]] },
    { x: 0, top: -3, rows: [".....aaaa.....", "....a....a....", "...a......a..."], extras: [[-1, -2, "c"], [0, -3, "c"]] },
    { x: 0, top: -3, rows: [".....aaaa.....", "....a....a....", "...a......a..."], extras: [[-2, -3, "c"], [-1, -4, "c"], [0, -1, "c"]] },
    { x: 0, top: -3, rows: [".....aaaa.....", "....a....a....", "...a......a..."], extras: [[-1, -2, "c"]] },
  ],
  },
  propeller: {
  ms: 120,
  critterStill: { x: 0, top: -4, rows: ["..cccc.aaaa...", ".......d......", "....ababab....", "...aaaaaaaa..."], extras: [] },
  critter: [
    { x: 0, top: -4, rows: ["..cccc.aaaa...", ".......d......", "....ababab....", "...aaaaaaaa..."], extras: [] },
    { x: 0, top: -4, rows: ["....cc.aa.....", ".......d......", "....ababab....", "...aaaaaaaa..."], extras: [] },
    { x: 0, top: -4, rows: ["..aaaa.cccc...", ".......d......", "....ababab....", "...aaaaaaaa..."], extras: [] },
    { x: 0, top: -4, rows: ["....aa.cc.....", ".......d......", "....ababab....", "...aaaaaaaa..."], extras: [] },
  ],
  onigiriStill: { x: 0, top: -4, rows: ["...ccc..aaa...", "......dd......", ".....abab.....", "....aaaaaa...."], extras: [] },
  onigiri: [
    { x: 0, top: -4, rows: ["...ccc..aaa...", "......dd......", ".....abab.....", "....aaaaaa...."], extras: [] },
    { x: 0, top: -4, rows: [".....cc.aa....", "......dd......", ".....abab.....", "....aaaaaa...."], extras: [] },
    { x: 0, top: -4, rows: ["...aaa..ccc...", "......dd......", ".....abab.....", "....aaaaaa...."], extras: [] },
    { x: 0, top: -4, rows: [".....aa.cc....", "......dd......", ".....abab.....", "....aaaaaa...."], extras: [] },
  ],
  },
  "top hat": {
  ms: 450,
  critterStill: { x: 0, top: -5, rows: ["...aaaaaaaa...", "...aaaaaaaa...", "...aaaaaaaa...", "...bbbbbbbb...", ".aaaaaaaaaaaa."], extras: [] },
  critter: [
    { x: 0, top: -5, rows: ["...aaaaaaaa...", "...aaaaaaaa...", "...aaaaaaaa...", "...bbbbbbbb...", ".aaaaaaaaaaaa."], extras: [] },
    { x: 0, top: -5, rows: ["...aaaaaaaa...", "...aaaaaaaa...", "...aaaaaaaa...", "...bbbbbbbb...", ".aaaaaaaaaaaa."], extras: [] },
    { x: 0, top: -6, rows: ["...aaaaaaaa...", "...aaaaaaaa...", "...aaaaaaaa...", "...bbbbbbbb...", ".aaaaaaaaaaaa."], extras: [] },
    { x: 0, top: -5, rows: ["...aaaaaaaa...", "...aaaaaaaa...", "...aaaaaaaa...", "...bbbbbbbb...", ".aaaaaaaaaaaa."], extras: [] },
  ],
  onigiriStill: { x: 0, top: -4, rows: [".....aaaa.....", ".....aaaa.....", ".....bbbb.....", "...aaaaaaaa..."], extras: [] },
  onigiri: [
    { x: 0, top: -4, rows: [".....aaaa.....", ".....aaaa.....", ".....bbbb.....", "...aaaaaaaa..."], extras: [] },
    { x: 0, top: -4, rows: [".....aaaa.....", ".....aaaa.....", ".....bbbb.....", "...aaaaaaaa..."], extras: [] },
    { x: 0, top: -5, rows: [".....aaaa.....", ".....aaaa.....", ".....bbbb.....", "...aaaaaaaa..."], extras: [] },
    { x: 0, top: -4, rows: [".....aaaa.....", ".....aaaa.....", ".....bbbb.....", "...aaaaaaaa..."], extras: [] },
  ],
  },
  cowboy: {
  ms: 350,
  critterStill: { x: 0, top: -4, rows: [".....aaaa.....", "....aabbaa....", "b...aaaaaa...b", "bbbbbbbbbbbbbb"], extras: [] },
  critter: [
    { x: 0, top: -4, rows: [".....aaaa.....", "....aabbaa....", "b...aaaaaa...b", "bbbbbbbbbbbbbb"], extras: [] },
    { x: 0, top: -4, rows: [".....aaaa.....", "b...aabbaa....", "b...aaaaaa....", ".bbbbbbbbbbbbb"], extras: [] },
    { x: 0, top: -4, rows: [".....aaaa.....", "....aabbaa....", "b...aaaaaa...b", "bbbbbbbbbbbbbb"], extras: [] },
    { x: 0, top: -4, rows: [".....aaaa.....", "....aabbaa...b", "....aaaaaa...b", "bbbbbbbbbbbbb."], extras: [] },
  ],
  onigiriStill: { x: 0, top: -4, rows: ["......aa......", ".....abba.....", ".b..aaaaaa..b.", ".bbbbbbbbbbbb."], extras: [] },
  onigiri: [
    { x: 0, top: -4, rows: ["......aa......", ".....abba.....", ".b..aaaaaa..b.", ".bbbbbbbbbbbb."], extras: [] },
    { x: 0, top: -4, rows: ["......aa......", ".b...abba.....", ".b..aaaaaa....", "..bbbbbbbbbbb."], extras: [] },
    { x: 0, top: -4, rows: ["......aa......", ".....abba.....", ".b..aaaaaa..b.", ".bbbbbbbbbbbb."], extras: [] },
    { x: 0, top: -4, rows: ["......aa......", ".....abba...b.", "....aaaaaa..b.", ".bbbbbbbbbbb.."], extras: [] },
  ],
  },
  bandana: {
  ms: 200,
  critterStill: { x: 0, top: -1, rows: ["..aaaaaaaaaa..", "..acacacacac.."], extras: [[1, -1, "b"], [0, -2, "b"], [0, 0, "b"], [-1, 0, "b"]] },
  critter: [
    { x: 0, top: -1, rows: ["..aaaaaaaaaa..", "..acacacacac.."], extras: [[1, -1, "b"], [0, -2, "b"], [0, 0, "b"], [-1, 0, "b"]] },
    { x: 0, top: -1, rows: ["..aaaaaaaaaa..", "..acacacacac.."], extras: [[1, -1, "b"], [0, -1, "b"], [-1, -2, "b"], [0, 0, "b"], [-1, 1, "b"]] },
    { x: 0, top: -1, rows: ["..aaaaaaaaaa..", "..acacacacac.."], extras: [[1, -1, "b"], [0, -2, "b"], [-1, -2, "b"], [0, 0, "b"], [-1, 0, "b"]] },
  ],
  onigiriStill: { x: 0, top: 0, rows: ["...aaaaaaaa...", "..acacacacac.."], extras: [[2, 0, "b"], [1, -1, "b"], [1, 1, "b"], [0, 1, "b"]] },
  onigiri: [
    { x: 0, top: 0, rows: ["...aaaaaaaa...", "..acacacacac.."], extras: [[2, 0, "b"], [1, -1, "b"], [1, 1, "b"], [0, 1, "b"]] },
    { x: 0, top: 0, rows: ["...aaaaaaaa...", "..acacacacac.."], extras: [[2, 0, "b"], [1, 0, "b"], [0, -1, "b"], [1, 1, "b"], [0, 2, "b"]] },
    { x: 0, top: 0, rows: ["...aaaaaaaa...", "..acacacacac.."], extras: [[2, 0, "b"], [1, -1, "b"], [0, -1, "b"], [1, 1, "b"], [0, 1, "b"]] },
  ],
  },
};
export const HAT_COLORS = {
  teal: ['#4FB3A6', '#2F7F75'], blue: ['#6F8FD8', '#4A63A3'], yellow: ['#E8B94A', '#B08429'], green: ['#6DBE6A', '#468A44'],
  purple: ['#A68BD8', '#7660A6'], pink: ['#E58BB0', '#B05E80'], sky: ['#5EC4D6', '#3A8E9C'], ink: ['#E8E4DC', '#A8A39A'],
};
export const HAT_SHAPES = Object.keys(HAT_ART);
export const HAT_COLOR_NAMES = Object.keys(HAT_COLORS);

// One hat frame as pixel rects.
export function hatFrame(f, fill) {
  let out = '';
  f.rows.forEach((row, r) => [...row].forEach((ch, c) => {
    if (fill[ch]) out += `<rect x="${f.x + c}" y="${f.top + r}" width="1" height="1" fill="${fill[ch]}"/>`;
  }));
  for (const [x, y, ch] of f.extras) out += `<rect x="${x}" y="${y}" width="1" height="1" fill="${fill[ch]}"/>`;
  return out;
}

// The hat: still, or (while working) its frames stacked, each shown in its
// time slot by a CSS frame class (app.css .hf-<frames>-<ms>-<slot>).
export function hatSVG(hat, oni, faded, animate = false) {
  const art = HAT_ART[hat?.shape];
  if (!art) return '';
  const [main, shade] = HAT_COLORS[hat.color] || HAT_COLORS.ink;
  const fill = { a: main, b: shade, c: '#F7F4EC', d: '#0A0A0A' };
  const frames = oni ? art.onigiri : art.critter;
  let out = animate
    ? frames.map((f, i) => `<g class="hf-${frames.length}-${art.ms}-${i}${i ? ' hfo' : ''}">${hatFrame(f, fill)}</g>`).join('')
    : hatFrame(oni ? art.onigiriStill : art.critterStill, fill);
  if (hat.shape === 'headphones') {
    out += oni ? `<rect x="2" y="-0.5" width="1" height="2" fill="${shade}"/><rect x="11" y="-0.5" width="1" height="2" fill="${shade}"/>`
      : `<rect x="0" y="0" width="1" height="2" fill="${shade}"/><rect x="13" y="0" width="1" height="2" fill="${shade}"/>`;
  }
  return `<g class="hat"${faded ? ' opacity="0.45"' : ''}>${out}</g>`;
}
