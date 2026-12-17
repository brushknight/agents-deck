// SessionEnded: "Your session ended", over the whole page, when the service
// no longer knows this browser (it answered 401). In the app's window it
// says to open Settings again from the menu bar icon.
//
// Its markup is in settings.html: SessionEnded takes it as `el`.
// update({ open, inApp }) shows it.

export function SessionEnded({ el }) {
  function update({ open, inApp } = {}) {
    if (inApp) el.querySelector('p').textContent = 'Close this window and open Settings again from the agents deck icon.';
    if (open) el.hidden = false;
  }

  return { el, update };
}
