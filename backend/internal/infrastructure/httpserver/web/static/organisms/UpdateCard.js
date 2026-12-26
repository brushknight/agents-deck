// UpdateCard: a newer agents deck, out or downloaded: the versions, what is
// new, and Install and restart (or the download page when this copy can't
// install it), Later.
//
// props: update (GET /admin/v1/update), onInstall(button), onLater().
// update(props) redraws it with new ones.

import { h } from '../atoms/dom.js';
import { Button } from '../atoms/Button.js';
import { Terminal, prompt } from '../molecules/Terminal.js';
import { notesLines } from '../rules/updates.js';

export function UpdateCard(props) {
  const term = Terminal({ cls: 'hot' });
  function update({ update: u, onInstall, onLater }) {
    const notes = notesLines(u.notes);
    const can = u.state === 'ready' || (u.state === 'available' && !u.message);
    term.update({
      cls: 'hot',
      bar: u.state === 'ready' ? 'update · downloaded and checked' : 'update · out',
      lines: [
        prompt('agentctl update'),
        h('div', {}, h('span', { class: 'd' }, u.current), ' → ', h('span', { class: 'w' }, u.version)),
        ...(notes.length ? notes : ['A new version is out.']).map((l) => h('div', {}, h('span', { class: 'p' }, '+ '), l)),
      ],
      foot: [
        can ? Button({ text: 'Install and restart', onClick: (e) => onInstall(e.currentTarget), cls: 'p' }).el
          : u.page ? h('a', { class: 'btn sm p', href: u.page, rel: 'noreferrer' }, 'Download page') : null,
        Button({ text: 'Later', onClick: () => onLater() }).el,
        h('span', { class: 'sub' }, u.message || 'Agents keep running. A few seconds.'),
      ],
    });
  }
  update(props);
  return { el: term.el, update };
}
