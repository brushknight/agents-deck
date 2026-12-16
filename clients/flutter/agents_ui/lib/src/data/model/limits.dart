import 'json.dart';

/// One limit of an account's usage: the week, one model's week (known
/// once it is hit), a spend limit or a Codex bucket (docs/protocol.md,
/// "Usage limits").
class LimitWindow {
  const LimitWindow({
    required this.id,
    required this.label,
    this.model = '',
    required this.used,
    this.resetsAt,
    this.level = 'ok',
    this.hit = false,
    this.reset = false,
    this.hidden = false,
  });

  final String id, label, model;

  /// Percent used (a spend limit can pass 100).
  final int used;
  final DateTime? resetsAt;

  /// ok (under 80) | near (from 80) | low (from 95) | out (100, or hit).
  final String level;
  final bool hit;

  /// Reset since the tool's last report: [used] is not known now.
  final bool reset;

  /// Kept for the record, not shown (the 5-hour window).
  final bool hidden;

  bool get out => level == 'out' && !reset;
  bool get hot => !reset && level != 'ok';

  static LimitWindow fromJson(Map<String, dynamic> j) => LimitWindow(
    id: jsonStr(j['id']),
    label: jsonStr(j['label']),
    model: jsonStr(j['model']),
    used: jsonInt(j['used']),
    resetsAt: jsonTime(j['resetsAt']),
    level: j['level'] is String ? j['level'] as String : 'ok',
    hit: j['hit'] == true,
    reset: j['reset'] == true,
    hidden: j['hidden'] == true,
  );
}

/// One account's usage limits in one tool, as Claude Code or Codex last
/// reported them (direct use only).
class AgentLimits {
  const AgentLimits({
    required this.tool,
    this.account = '',
    this.plan = '',
    this.level = 'ok',
    this.asOf,
    this.windows = const [],
  });

  final String tool; // claude | codex
  final String account; // "" with one account, and for Codex
  final String plan;
  final String level;
  final DateTime? asOf;
  final List<LimitWindow> windows;

  /// The windows to show: the week first, a model's week once hit.
  List<LimitWindow> get shown => [
    for (final w in windows)
      if (!w.hidden) w,
  ];

  /// "work", "claude" (one account) or "codex".
  String get name =>
      tool == 'codex' ? 'codex' : (account.isEmpty ? 'claude' : account);

  /// "all models · week", "fable · week", "week".
  String labelOf(LimitWindow w) {
    if (w.model.isNotEmpty) return '${w.model} · week';
    if (tool == 'claude' && w.id == 'seven_day') return 'all models · week';
    return w.label;
  }

  static AgentLimits fromJson(Map<String, dynamic> j) => AgentLimits(
    tool: jsonStr(j['tool']),
    account: jsonStr(j['account']),
    plan: jsonStr(j['plan']),
    level: j['level'] is String ? j['level'] as String : 'ok',
    asOf: jsonTime(j['asOf']),
    windows: [
      if (j['windows'] case final List l)
        for (final w in l)
          if (jsonMap(w) case final m?) LimitWindow.fromJson(m),
    ],
  );
}
