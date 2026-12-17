// Numbers, money and paths, short: pure functions, no DOM.

export const fmtN = (n) => {
  n = Number(n) || 0;
  const unit = (v, s) => {
    const r = v >= 100 ? Math.round(v) : Math.round(v * 10) / 10;
    return (r >= 1000 && s === 'k') ? '1M' : `${r}${s}`;
  };
  if (n >= 1e6) return unit(n / 1e6, 'M');
  if (n >= 1e3) return unit(n / 1e3, 'k');
  return String(Math.round(n));
};
export const fmtCost = (usd) => `$${(Number(usd) || 0).toFixed(2)}`;
export const tilde = (p) => (p || '').replace(/^\/(Users|home)\/[^/]+(?=\/|$)/, '~');
export const pct = (n) => `${Math.round(n)}%`;

// say: a small count as a word (No, One... Ten), a number after that.
const WORDS = ['No', 'One', 'Two', 'Three', 'Four', 'Five', 'Six', 'Seven', 'Eight', 'Nine', 'Ten'];
export const say = (n) => WORDS[n] || String(n);

// mb: megabytes with one decimal; anything started shows as at least 0.1.
export const mb = (n) => (n > 0 && n < 104858 ? '0.1' : (n / 1048576).toFixed(1));
