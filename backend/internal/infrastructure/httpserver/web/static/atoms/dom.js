// The DOM builders every component uses: h (an HTML element), sv (an SVG
// element), put (replace an element's children) and svgNode (an SVG string
// from the deck's own drawings as an element). Plain DOM, no innerHTML.

export function h(tag, attrs, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k === 'class') el.className = v;
    else if (k === 'text') el.textContent = v;
    else if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (v === true) el.setAttribute(k, '');
    else el.setAttribute(k, String(v));
  }
  for (const c of kids.flat()) {
    if (c === undefined || c === null || c === false) continue;
    el.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return el;
}

// put: el's children become kids; null, false and undefined are left out
// (replaceChildren would write them in as text: "null").
export const put = (el, ...kids) => el.replaceChildren(...kids.flat().filter((k) => k !== null && k !== undefined && k !== false));

export const NS = 'http://www.w3.org/2000/svg';
export function sv(tag, attrs, ...kids) {
  const el = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs || {})) if (v !== undefined && v !== null && v !== false) el.setAttribute(k, String(v));
  for (const c of kids.flat()) if (c) el.append(c);
  return el;
}

export function svgNode(str) {
  const doc = new DOMParser().parseFromString(str.replace('<svg ', `<svg xmlns="${NS}" `), 'image/svg+xml');
  return document.importNode(doc.documentElement, true);
}

// swap: el's children become what build() returns, keeping the focus on the
// same control (its data-k) when it is still there. While you type in el it
// leaves el alone, unless force. A page's body redraws this way.
export function swap(el, build, force) {
  const active = document.activeElement;
  if (active && el.contains(active) && (active.tagName === 'INPUT' || active.tagName === 'TEXTAREA' || active.tagName === 'SELECT') && !force) return;
  const key = active && el.contains(active) ? active.getAttribute('data-k') : null;
  const frag = document.createDocumentFragment();
  const out = build();
  frag.append(...[out].flat().filter(Boolean));
  el.replaceChildren(frag);
  el.removeAttribute('aria-busy');
  if (key) {
    const again = el.querySelector(`[data-k="${CSS.escape(key)}"]`);
    if (again) again.focus();
  }
}
