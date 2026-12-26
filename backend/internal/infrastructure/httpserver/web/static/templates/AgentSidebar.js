// AgentSidebar: an agent beside the deck. A tile on Home opens its agent in
// an orange column on the right (#home/<id>), and so does a tile on the map
// (#map/<id>); the deck (or Panel view) gives it room. AgentDetails, narrow:
// the same answers, prompt box and queue as the agent's page; Full page ↗
// has the rest. Its pet button widens it over the deck to the pet's view
// (organisms/PetView.js); nothing opens that but you.
//
// The column is made the first time it is needed, at the end of the body,
// and stays (it slides out when closed).
//
// AgentSidebar(ctx):
//   details(a)   AgentDetails' props for the agent, narrow
//   fx(a)        its pet's hatching and born
//   see(a)       you see the agent: a ready egg hatches
//   panel()      Panel view is open
//   close()      closes the sidebar (the page has the address)
//   resync()     the page calls sync again with the address's agent
//   fitDeck(open), fitPanel()   Home's deck and Panel view make room
// Returns { el(), sync(agent), openPet(on), petOpen(), askPet(id), id(),
// details(), contains(node) }: sync opens it on the agent (or closes it with
// none) and draws it again for the state; askPet(id) opens that agent's pet
// with the sidebar (the agent's page asked for it).

import { h } from '../atoms/dom.js';
import { AgentDetails } from '../organisms/AgentDetails.js';
import { PetView } from '../organisms/PetView.js';

export function AgentSidebar(ctx) {
  let bar = null; // { el, body, pane, id, details, pet }
  let pendingPet = ''; // the agent's page asked for its pet: open it with the sidebar

  function barEl() {
    if (bar) return bar;
    const body = h('div', { class: 'abbody' });
    const pet = PetView({ onBack: () => openPet(false), onClose: () => ctx.close() });
    const el = h('aside', { class: 'agentbar', id: 'agentbar', 'aria-label': 'Agent', 'aria-hidden': 'true', inert: '' }, h('div', { class: 'abin' }, body, pet.el));
    document.body.append(el);
    bar = { el, body, pane: pet, id: '', details: null, pet: '' };
    return bar;
  }

  // openPet shows the agent's pet in the sidebar, widened over the deck, or
  // goes back to the chat.
  function openPet(on) {
    const b = barEl();
    b.pet = on ? b.id : '';
    b.pane.reset();
    ctx.resync();
    if (on) b.pane.focus();
    else b.details?.focusPet();
  }
  const petOpen = () => !!bar?.pet && bar.pet === bar.id && bar.el.classList.contains('petv');

  // sync opens, fills or closes the sidebar for the agent.
  function sync(a) {
    const b = barEl();
    const open = !!a;
    document.documentElement.classList.toggle('barred', open);
    b.el.setAttribute('aria-hidden', open ? 'false' : 'true');
    b.el.inert = !open;
    ctx.fitDeck(open);
    if (!a) { b.id = ''; b.pet = ''; b.el.classList.remove('petv'); return; } // the last agent stays while it slides out
    if (pendingPet) { if (pendingPet === a.id) b.pet = a.id; pendingPet = ''; }
    if (b.pet && b.pet !== a.id) b.pet = ''; // another agent: its chat
    ctx.see(a); // you see its sidebar: a ready egg hatches
    const props = ctx.details(a);
    if (b.id !== a.id) {
      // another agent, or opened again: drawn afresh, from the top
      const hadFocus = b.body.contains(document.activeElement) && document.activeElement.tagName !== 'INPUT';
      b.id = a.id;
      b.details = AgentDetails(props);
      b.body.replaceWith(b.details.el);
      b.body = b.details.el;
      b.el.querySelector('.abin').scrollTop = 0;
      if (hadFocus) b.details.focus();
    } else b.details.update(props);
    const pet = !!b.pet && !!a.pet; // pets turned off: back to the chat
    b.el.classList.toggle('petv', pet);
    b.body.hidden = pet;
    b.pane.el.hidden = !pet;
    if (pet) b.pane.update({ agent: a, ...ctx.fx(a), panel: ctx.panel() });
    ctx.fitPanel();
    ctx.fitDeck(open); // again, now that it is the chat or the pet: back to the chat scales the deck back at once
  }

  return {
    el: () => barEl().el,
    sync, openPet, petOpen,
    askPet: (id) => { pendingPet = id; },
    id: () => bar?.id || '',
    details: () => bar?.details || null,
    contains: (node) => !!bar?.el.contains(node),
  };
}
