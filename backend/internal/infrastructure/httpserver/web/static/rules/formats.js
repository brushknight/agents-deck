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
