// HatPicker: the hat every agent in a folder wears: a shape, a colour, or
// back to automatic.
//
// props: agent; onPick(body) resolves once the hat is set ({ shape, color }
// or { auto: true }), then onDone() closes the picker. update(props) draws
// it again, for another agent or hat.

import { h, put } from '../atoms/dom.js';
import { setSprite } from '../atoms/sprite.js';
import { HAT_COLORS, HAT_SHAPES, HAT_COLOR_NAMES } from '../art/hats.js';
import { tilde } from '../rules/formats.js';

export function HatPicker(props) {
  const el = h('div', { class: 'blk pad hatpick' });
  function update({ agent: a, onPick, onDone }) {
    const hat = a.hat || { shape: '', color: 'ink', auto: true };
    const note = h('span', { class: 'sub' });
    const pick = async (body) => {
      try { await onPick(body); onDone(); } catch (ex) { note.textContent = `Hat: ${ex.message}`; note.classList.add('err'); }
    };
    const shapes = HAT_SHAPES.map((shape) => {
      const b = h('button', { type: 'button', class: 'hatsw dk', role: 'radio', 'aria-checked': shape === hat.shape && !hat.auto ? 'true' : 'false', title: shape, 'aria-label': `Hat: ${shape}`, onclick: () => pick({ shape, color: hat.color || 'ink' }) });
      const spr = h('span', { class: 'spr c' });
      setSprite(spr, 'wait', a.tool, { shape, color: hat.color || 'ink' }, { bubble: false });
      b.append(spr);
      return b;
    });
    const colors = HAT_COLOR_NAMES.map((color) => {
      const b = h('button', { type: 'button', class: 'colsw', role: 'radio', 'aria-checked': color === hat.color && !hat.auto ? 'true' : 'false', title: color, 'aria-label': `Colour: ${color}`, onclick: () => pick({ shape: hat.shape || 'cap', color }) });
      b.style.background = HAT_COLORS[color][0];
      return b;
    });
    put(el,
      h('span', { class: 'sub' }, `For ${tilde(a.cwd || '')}. Every agent working there wears it.`),
      h('div', { class: 'hatrow', role: 'radiogroup', 'aria-label': 'Hat' }, shapes),
      h('div', { class: 'hatrow', role: 'radiogroup', 'aria-label': 'Colour' }, colors),
      h('div', { class: 'actions' }, h('button', { type: 'button', class: 'btn sm', disabled: hat.auto, onclick: () => pick({ auto: true }) }, hat.auto ? 'Automatic' : 'Back to automatic'), note));
  }
  update(props);
  return { el, update };
}
