export function ago(iso) {
  if (!iso) return '';
  const t = new Date(iso).getTime();
  if (!t) return '';
  const s = Math.max(0, (Date.now() - t) / 1000);
  if (s < 60) return 'just now';
  if (s < 3600) return `${Math.round(s / 60)} min ago`;
  if (s < 2 * 3600) return 'an hour ago';
  if (s < 24 * 3600) return `${Math.round(s / 3600)} h ago`;
  if (s < 48 * 3600) return 'yesterday';
  if (s < 14 * 86400) return `${Math.round(s / 86400)} days ago`;
  return `${Math.round(s / (7 * 86400))} weeks ago`;
}

const DAY3 = ['sun', 'mon', 'tue', 'wed', 'thu', 'fri', 'sat'];
// whenText: "16:40" today, "thu 09:00" within the week, "26 nov" later.
export function whenText(iso) {
  const d = new Date(iso);
  if (!+d) return '';
  const hm = `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
  if (d.toDateString() === new Date().toDateString()) return hm;
  if (d - Date.now() < 6.5 * 86400000) return `${DAY3[d.getDay()]} ${hm}`;
  return `${d.getDate()} ${d.toLocaleString('en', { month: 'short' }).toLowerCase()}`;
}

// hhmm: a time of day, 24-hour ("18:00").
export const hhmm = (d) => d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false });
// whenAt: "18:00" today, "Tue 09:00" another day.
export function whenAt(iso) {
  const d = new Date(iso);
  return d.toDateString() === new Date().toDateString() ? hhmm(d) : `${d.toLocaleDateString([], { weekday: 'short' })} ${hhmm(d)}`;
}
// whenShort: "18:00" today, "Tue" another day (the strip's CPU cell is narrow).
export function whenShort(iso) {
  const d = new Date(iso);
  return d.toDateString() === new Date().toDateString() ? hhmm(d) : d.toLocaleDateString([], { weekday: 'short' });
}
