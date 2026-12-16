import 'agent.dart';
import 'clock.dart';
import 'json.dart';
import 'limits.dart';
import 'server.dart';

/// One full `state` event. The daemon sends the whole fleet every time
/// (no deltas), so this is also the unit of UI updates.
class AgentsState {
  AgentsState({
    required this.server,
    required List<Agent> agents,
    this.magic,
    this.limits = const [],
    DateTime? receivedAt,
  }) : agents = List.unmodifiable(
         [...agents]..sort((a, b) => a.slot.compareTo(b.slot)),
       ),
       receivedAt = receivedAt ?? deckNow();

  /// Each account's usage limits (empty: nothing reported yet, or an older
  /// service). Only the sets with something to show.
  final List<AgentLimits> limits;

  /// The limits of [a]'s account in its tool, if any were reported.
  AgentLimits? limitsOf(Agent a) {
    final name = a.account?.name ?? '';
    for (final l in limits) {
      if (l.tool == a.tool && l.account == name) return l;
    }
    return null;
  }

  /// Whether [account]'s usage in [tool] is out (its whole week or 5 hours;
  /// a model's week alone doesn't count: the other models still work).
  bool accountOut(String tool, String account) {
    for (final l in limits) {
      if (l.tool != tool || l.account != account) continue;
      for (final w in l.windows) {
        if (w.model.isEmpty && !w.reset && w.out) return true;
      }
    }
    return false;
  }

  /// The account and window closest to running out (its week; a model's
  /// week counts less, the other models still work); null without limits.
  (AgentLimits, LimitWindow)? get worstLimit {
    const rank = {'ok': 0, 'near': 1, 'low': 2, 'out': 3};
    (AgentLimits, LimitWindow)? best;
    for (final l in limits) {
      for (final w in l.shown) {
        if (w.model.isNotEmpty) continue;
        final r = w.reset ? 0 : rank[w.level] ?? 0;
        final b = best == null
            ? -1
            : (best.$2.reset ? 0 : rank[best.$2.level] ?? 0);
        if (best == null || r > b || (r == b && w.used > best.$2.used)) {
          best = (l, w);
        }
      }
    }
    return best;
  }

  /// When [a] can run again, while its account or model is out of usage.
  DateTime? outUntil(Agent a, [DateTime? localNow]) {
    final t = a.outUntil;
    if (t == null || !t.isAfter(serverNow(localNow))) return null;
    return t;
  }

  final AgentsServer server;

  /// This screen's part in the magic trick; null: none, or it is off.
  final AgentsMagic? magic;

  /// Ordered by slot.
  final List<Agent> agents;

  /// Local clock when this state arrived; with [AgentsServer.time] it maps
  /// the daemon's timestamps onto the panel clock (the two may disagree).
  final DateTime receivedAt;

  /// Throws [FormatException] when the payload isn't a state object at all.
  static AgentsState fromJson(Object? json, {DateTime? receivedAt}) {
    final j = jsonMap(json);
    if (j == null || j['agents'] is! List) {
      throw const FormatException('not an agents state');
    }
    final s = jsonMap(j['server']) ?? const {};
    final m = jsonMap(j['magic']);
    return AgentsState(
      limits: [
        if (j['limits'] case final List l)
          for (final x in l)
            if (jsonMap(x) case final lm?)
              if (AgentLimits.fromJson(lm) case final lim
                  when lim.shown.isNotEmpty)
                lim,
      ],
      magic: m == null
          ? null
          : AgentsMagic(
              role: jsonStr(m['role']),
              taken: m['taken'] == true,
              arrive: jsonStr(m['arrive']),
              leave: jsonStr(m['leave']),
            ),
      server: AgentsServer(
        name: jsonStr(s['name']),
        version: jsonStr(s['version']),
        time: jsonTime(s['time']),
      ),
      agents: [
        for (final a in j['agents'] as List)
          if (jsonMap(a) case final m?) Agent.fromJson(m),
      ],
      receivedAt: receivedAt,
    );
  }

  Agent? byId(String id) {
    for (final a in agents) {
      if (a.id == id) return a;
    }
    return null;
  }

  int get waitingCount => agents.where((a) => a.needsYou).length;

  /// "Now" on the daemon's clock: its timestamp at send time plus however
  /// long ago that was here. Falls back to the local clock.
  DateTime serverNow([DateTime? localNow]) {
    final now = localNow ?? deckNow();
    final t = server.time;
    if (t == null) return now;
    return t.add(now.difference(receivedAt));
  }

  /// "just now", "12m ago", "3h ago", "2d ago" for [at]; "" for null.
  String agoText(DateTime? at, [DateTime? localNow]) {
    if (at == null) return '';
    final d = serverNow(localNow).difference(at);
    if (d.inMinutes < 1) return 'just now';
    if (d.inHours < 1) return '${d.inMinutes}m ago';
    if (d.inHours < 48) return '${d.inHours}h ago';
    return '${d.inDays}d ago';
  }

  /// How long [a] has been in its current status (zero when unknown).
  Duration inStatus(Agent a, [DateTime? localNow]) {
    final since = a.statusSince;
    if (since == null) return Duration.zero;
    final d = serverNow(localNow).difference(since);
    return d.isNegative ? Duration.zero : d;
  }
}
