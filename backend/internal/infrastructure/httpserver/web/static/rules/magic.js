// The magic trick: a knock on the receiver (a board with a motion sensor)
// takes the agents the giver shows, the next knock gives them back. Who has
// which part, and handing a part over. Pure, no DOM.

export const CORNERS = [
  { value: 'top-left', text: 'Top left' }, { value: 'top-right', text: 'Top right' },
  { value: 'bottom-left', text: 'Bottom left' }, { value: 'bottom-right', text: 'Bottom right' },
];

// roleOf: a device's part in the magic trick (settings.magic): giver,
// receiver or ''.
export function roleOf(m, d) {
  if (!m) return '';
  if (m.giver === d.id) return 'giver';
  if (m.receiver === d.id) return 'receiver';
  return '';
}

// withRole: the trick's settings with d in a part (or none). One giver and
// one receiver: picking a part for d takes it from the device that had it.
export function withRole(m, d, role) {
  const next = { ...m };
  if (next.giver === d.id) next.giver = '';
  if (next.receiver === d.id) next.receiver = '';
  if (role === 'giver') next.giver = d.id;
  if (role === 'receiver') next.receiver = d.id;
  if (!next.giver || !next.receiver) next.on = false; // it needs both
  return next;
}
