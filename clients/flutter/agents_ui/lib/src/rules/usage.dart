import '../data/model/agent.dart';
import '../data/model/limits.dart';
import '../data/model/state.dart';
import 'formats.dart';

// Usage limits on the deck: how much of each account's week is gone, as
// Claude Code and Codex report it themselves (direct use only). Grey and
// quiet under 80%, orange from 80%, an orange block at 100% ("out").

/// "86%", "out", "–" (reset since the last report).
String limitValue(LimitWindow w) => w.reset
    ? '–'
    : w.out
    ? 'out'
    : '${w.used}%';

/// The week of a set of limits: what the corner and the agent's row show.
LimitWindow? weekOf(AgentLimits l) =>
    l.shown.where((w) => w.model.isEmpty).firstOrNull ?? l.shown.firstOrNull;

/// The two sources the deck's corner shows: the Claude account in use (the
/// one most agents run in, busy ones first), then the other source closest
/// to its limit. Pending Grigorii's answer on which two to show: change it
/// here only.
List<AgentLimits> cornerSources(AgentsState state) {
  if (state.limits.isEmpty) return const [];
  int score(AgentLimits l) {
    var n = 0;
    for (final a in state.agents) {
      if (a.tool != l.tool || (a.account?.name ?? '') != l.account) continue;
      n += a.status == AgentStatus.running || a.needsYou ? 1000 : 1;
    }
    return n;
  }

  final claude = state.limits.where((l) => l.tool == 'claude').toList();
  final pool = claude.isEmpty ? state.limits : claude;
  var inUse = pool.first;
  for (final l in pool) {
    if (score(l) > score(inUse)) inUse = l;
  }
  const rank = {'ok': 0, 'near': 1, 'low': 2, 'out': 3};
  int nearness(AgentLimits l) {
    final w = weekOf(l);
    if (w == null || w.reset) return -1;
    return (rank[w.level] ?? 0) * 1000 + w.used;
  }

  AgentLimits? next;
  for (final l in state.limits) {
    if (identical(l, inUse)) continue;
    if (next == null || nearness(l) > nearness(next)) next = l;
  }
  return [inUse, ?next];
}

/// A source's value in the corner: "86%", "out · thu 06:34", "–".
String cornerValue(LimitWindow w) {
  if (w.out) {
    return w.resetsAt == null ? 'out' : 'out · ${resetText(w.resetsAt!)}';
  }
  return limitValue(w);
}

/// The menu bar's status line part: the account closest to running out,
/// "work week 41%", "work week 86%" (attention), "work out · thu 09:00".
/// Null without limits.
({String text, bool attention})? usageStatus(AgentsState? state) {
  final worst = state?.worstLimit;
  if (worst == null) return null;
  final (l, w) = worst;
  // The line is short: a long account name is cut.
  final name = l.name.length > 14 ? '${l.name.substring(0, 13)}…' : l.name;
  if (w.out) {
    return (
      text:
          '$name out${w.resetsAt == null ? '' : ' · ${resetText(w.resetsAt!)}'}',
      attention: true,
    );
  }
  if (w.reset) return (text: '$name week reset', attention: false);
  return (text: '$name week ${w.used}%', attention: w.hot);
}
