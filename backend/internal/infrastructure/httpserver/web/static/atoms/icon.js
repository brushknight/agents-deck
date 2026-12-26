import { h, sv } from './dom.js';

// The kit's line icons, drawn with the text colour.

const ICONS = {
  usb: [['path', { d: 'M12 3v13M9 6l3-3 3 3M7 10v2.5l5 3 5-3V10' }], ['circle', { cx: 12, cy: 18.5, r: 2 }]],
  wifi: [['path', { d: 'M2.5 9a14 14 0 0 1 19 0M5.5 12.5a9.5 9.5 0 0 1 13 0M8.8 16a4.8 4.8 0 0 1 6.4 0' }], ['circle', { cx: 12, cy: 19.3, r: 0.9 }]],
  bluetooth: [['path', { d: 'M7 7.5l10 9-5 4.5V3l5 4.5-10 9' }]],
  offline: [['path', { d: 'M4 4l16 16' }], ['path', { d: 'M8.8 16a4.8 4.8 0 0 1 6.4 0M5.5 12.5a9.5 9.5 0 0 1 4-2.3' }]],
  plus: [['path', { d: 'M12 5v14M5 12h14' }]],
  x: [['path', { d: 'M6.5 6.5l11 11M17.5 6.5l-11 11' }]],
  check: [['path', { d: 'M5 12.5l4.5 4.5L19 7.5' }]],
  copy: [['rect', { x: 8, y: 8, width: 12, height: 12, rx: 1 }], ['path', { d: 'M16 8V5a1 1 0 0 0-1-1H5a1 1 0 0 0-1 1v10a1 1 0 0 0 1 1h3' }]],
  key: [['circle', { cx: 8, cy: 15, r: 4 }], ['path', { d: 'M11 12l8.5-8.5M16 7l3 3' }]],
  magic: [['path', { d: 'M4 20L15 9M14 4v3M19 9h-3M17.5 5.5l-2 2M9 4.5v1.5M20 14h-1.5' }]],
  lock: [['rect', { x: 5, y: 10.5, width: 14, height: 10, rx: 1 }], ['path', { d: 'M8 10.5V7.5a4 4 0 0 1 8 0v3' }]],
  phone: [['rect', { x: 7, y: 2.5, width: 10, height: 19, rx: 2 }], ['path', { d: 'M11 18.5h2' }]],
  panel: [['rect', { x: 3.5, y: 4.5, width: 17, height: 12, rx: 1.5 }], ['path', { d: 'M9 20h6M12 16.5V20' }]],
  board: [['rect', { x: 6, y: 6, width: 12, height: 12, rx: 2 }], ['path', { d: 'M9.5 2.5V6M14.5 2.5V6M9.5 18v3.5M14.5 18v3.5M2.5 9.5H6M2.5 14.5H6M18 9.5h3.5M18 14.5h3.5' }]],
  back: [['path', { d: 'M14.5 5.5L8 12l6.5 6.5' }]],
  restart: [['path', { d: 'M20 11a8 8 0 1 0-2.3 5.7M20 4v7h-7' }]],
  out: [['path', { d: 'M7 17L17 7M9 7h8v8' }]],
  eye: [['path', { d: 'M2.5 12s3.5-6.5 9.5-6.5S21.5 12 21.5 12s-3.5 6.5-9.5 6.5S2.5 12 2.5 12z' }], ['circle', { cx: 12, cy: 12, r: 2.6 }]],
  reply: [['path', { d: 'M10 7L4.5 12l5.5 5M5 12h9a5.5 5.5 0 0 1 5.5 5.5V19' }]],
  auto: [['path', { d: 'M4 12a8 8 0 0 1 13.7-5.6M20 12a8 8 0 0 1-13.7 5.6M17.5 3v3.6h-3.6M6.5 21v-3.6h3.6' }]],
  power: [['path', { d: 'M12 3v8M6.3 6.3a8 8 0 1 0 11.4 0' }]],
  gauge: [['path', { d: 'M5.6 18.4a9 9 0 1 1 12.8 0' }], ['path', { d: 'M12 14l4.5-5' }], ['circle', { cx: 12, cy: 14, r: 1.6 }]],
  send: [['path', { d: 'M20.5 3.5L3.5 10.5l6.5 2.5 2.5 6.5z' }], ['path', { d: 'M10 13l10.5-9.5' }]],
  link: [['path', { d: 'M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1' }], ['path', { d: 'M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1' }]],
  down: [['path', { d: 'M6 9l6 6 6-6' }]],
  user: [['circle', { cx: 12, cy: 8, r: 3.5 }], ['path', { d: 'M5 20c1-4 4-5.5 7-5.5s6 1.5 7 5.5' }]],
  shield: [['path', { d: 'M12 3l7.5 3v5.5c0 4.6-3.2 8.2-7.5 9.5-4.3-1.3-7.5-4.9-7.5-9.5V6z' }], ['path', { d: 'M12 8.5v4.5M12 16v.3' }]],
  ban: [['circle', { cx: 12, cy: 12, r: 8.5 }], ['path', { d: 'M6 18L18 6' }]],
  warn: [['path', { d: 'M12 3.5l9.5 16.5h-19z' }], ['path', { d: 'M12 10v4.5M12 17.4v.3' }]],
  users: [['circle', { cx: 9, cy: 8.5, r: 3 }], ['circle', { cx: 16.5, cy: 9.5, r: 2.5 }], ['path', { d: 'M3 19.5c.8-3.4 3.3-4.8 6-4.8s5.2 1.4 6 4.8M15.5 14.8c2.6 0 4.6 1.2 5.5 4.2' }]],
};
export function icon(name, size = 14, width = 2) {
  return sv('svg', { width: size, height: size, viewBox: '0 0 24 24', fill: 'none', stroke: 'currentColor', 'stroke-width': width, 'stroke-linecap': 'round', 'stroke-linejoin': 'round', 'aria-hidden': 'true' },
    (ICONS[name] || []).map(([t, a]) => sv(t, a)));
}

// ico: an icon in its square, the picture at the start of a setting's row.
export const ico = (name, cls = '') => h('span', { class: `ico ${cls}`.trim() }, icon(name, 16, 1.8));

// dot: a status dot: on (green), wait (orange), standby (hollow), off (grey).
export const dot = (kind, label) => h('i', { class: `dot ${kind}`, role: 'img', 'aria-label': label, title: label });
