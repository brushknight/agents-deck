// An account's usage limits, as Claude Code and Codex report them (state.limits;
// docs/protocol.md, "Usage limits"). Pure functions, no DOM.

// visibleLimits: the accounts with a window to show.
export const visibleLimits = (limits) => (limits || []).filter((l) => (l.windows || []).some((w) => !w.hidden));
// limitsOf: the limits of an agent's account in its tool.
export const limitsOf = (limits, a) => limits.find((l) => l.tool === a.tool && (l.account || '') === (a.account?.name || ''));
// staleLimits: read more than 30 minutes ago.
export const staleLimits = (l) => Date.now() - new Date(l.asOf).getTime() > 30 * 60000;
