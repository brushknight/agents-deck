// Boards: which board a device is, for its real screen picture
// (static/boards/<board>.png). Pure functions, no DOM.

// boardOf: the board a name, type or model names; '' when the page has no
// picture of it.
export function boardOf(s) {
  s = (s || '').toLowerCase();
  if (/t4s3|t4-s3/.test(s)) return 'lilygo-t4-s3';
  if (/1\.47|lcd-147|strip/.test(s)) return 'waveshare-lcd-147';
  if (/amoled|1\.8/.test(s)) return 'waveshare-touch-amoled-18';
  if (/2\.1|lcd-21|round-21/.test(s)) return 'waveshare-touch-lcd-21';
  if (/2\.8|lcd-28c|round/.test(s)) return 'waveshare-touch-lcd-28c';
  if (/lcd-4\b|4[″"]|square/.test(s)) return 'waveshare-touch-lcd-4';
  return '';
}

// devBoard: a paired device's board; a device on the network has none.
export const devBoard = (d) => (d.kind === 'network' ? '' : boardOf(`${d.board || ''} ${d.type || ''} ${d.model || ''}`));

// hasUpdate: the board's line offers an update or a build made on this
// computer, and it can take it now.
export const hasUpdate = (d) => d.status && (d.status.state === 'update' || d.status.state === 'local') && d.status.ready;

// portWords: what a USB port looks like, in words.
export function portWords(p) {
  if (p.likely === 'esp32-usb') return 'looks like an ESP32-S3';
  if (p.likelyName) return `looks like an ESP32 board (${p.likelyName})`;
  return p.product || 'a USB serial port';
}
