// What a paired device may do (its scope), and how the page says it. Pure,
// no DOM.

export const SCOPES = [
  { value: 'view', text: 'Look only', icon: 'eye', title: 'Sees the deck, nothing more' },
  { value: 'act', text: 'Can answer', icon: 'reply', title: 'Sees the deck and answers agents' },
  { value: 'admin', text: 'Can manage', icon: 'key', title: 'Also starts and stops agents' },
];
export const scopeWords = (s) => (SCOPES.find((x) => x.value === s) || { text: s }).text;
export const scopeLower = (s) => scopeWords(s).toLowerCase();
