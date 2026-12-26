// SetupSteps: the steps of setting up a new board (confirm, which board is
// it?, install, done) over the page, with the one you are at marked. Its
// markup is in settings.html (#nb-steps); this keeps it current, from the
// first update on.
//
// props: el (the list). update({ at, show }): at is the step (1 to 4, 0 for
// none); show false hides the list (a flash that didn't start from setting
// up a board).

export function SetupSteps({ el }) {
  function update({ at, show }) {
    el.hidden = !show;
    el.querySelectorAll('li').forEach((li) => {
      const s = Number(li.dataset.step);
      li.classList.toggle('past', s < at);
      if (s === at) li.setAttribute('aria-current', 'step'); else li.removeAttribute('aria-current');
    });
  }
  return { el, update };
}
