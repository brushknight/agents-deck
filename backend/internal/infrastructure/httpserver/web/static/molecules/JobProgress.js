// JobProgress: a board's update or install as it runs: what it is doing,
// how far it got, and a link to its progress page. With no job yet (the
// page hasn't heard of it), a line that one runs.
//
// props: device ({ name, job }), job (the job, or null). update(props)
// redraws it with new ones.

import { h, put } from '../atoms/dom.js';
import { Button } from '../atoms/Button.js';

// The stages an update over Wi-Fi reports, in words.
const OTA_WORDS = { offered: 'offered, waiting for the board', downloading: 'downloading', verifying: 'checking the firmware', restarting: 'restarting into it' };
// The stages of an install over USB.
const USB_WORDS = { download: 'downloading', connect: 'waiting for the board', erase: 'erasing', write: 'writing', verify: 'checking', reset: 'restarting' };

const show = (id) => Button({ text: 'Show progress', href: `#flash/${id}` }).el;

export function JobProgress(props) {
  const el = h('div', { class: 'fwline' });
  function update({ device: d, job: j }) {
    if (!j) {
      put(el, h('span', { class: 'fw-t', role: 'status' }, 'An update is running'), show(d.job));
      return;
    }
    const what = j.port ? (USB_WORDS[j.stage] || 'installing') : (OTA_WORDS[j.stage] || 'updating');
    const bar = h('div', {});
    bar.style.width = `${j.percent}%`;
    put(el,
      h('span', { class: 'fw-t', role: 'status' }, `${j.file ? `Installing ${j.file}` : `Updating to ${j.version}`} · ${what} · ${j.percent}%`),
      h('div', { class: 'bar mini', role: 'progressbar', 'aria-label': `${d.name}: ${what}`, 'aria-valuenow': j.percent, 'aria-valuemin': '0', 'aria-valuemax': '100' }, bar),
      show(j.id));
  }
  update(props);
  return { el, update };
}
