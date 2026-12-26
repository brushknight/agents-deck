// The app's own updates (GET /admin/v1/update). Pure functions, no DOM.

// appUpdate: a newer agents deck is out, or downloaded and ready.
export const appUpdate = (u) => !!u && ['ready', 'available'].includes(u.state);

// notesLines: the release notes as at most six plain lines (list marks and
// headings taken off).
export function notesLines(notes) {
  return (notes || '').split('\n').map((l) => l.replace(/^\s*(?:[-*]|#+)\s*/, '').trim()).filter(Boolean).slice(0, 6);
}
