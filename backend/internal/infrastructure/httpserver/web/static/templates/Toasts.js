// Toasts: the short line at the bottom of the window after an action
// ("Copied", or what went wrong in orange). One at a time: a new one takes
// the old one's place. It goes away by itself, after 4 seconds, or 7 for an
// error.
//
// Its markup is in settings.html: Toasts takes it as `el`.
// update({ message, bad }) shows a message.

export function Toasts({ el }) {
  let timer = 0;

  function update({ message, bad } = {}) {
    el.textContent = message;
    el.classList.toggle('bad', !!bad);
    el.hidden = false;
    clearTimeout(timer);
    timer = setTimeout(() => { el.hidden = true; }, bad ? 7000 : 4000);
  }

  return { el, update };
}
