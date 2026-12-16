import 'json.dart';

/// A Claude Code account (its own config folder, e.g. personal and work).
/// Agents carry theirs only while more than one is set up.
class AgentAccount {
  const AgentAccount({
    required this.name,
    required this.color,
    this.isDefault = false,
  });

  final String name;

  /// One of [hatColors].
  final String color;

  /// New agents start in it (`GET /v1/accounts` only).
  final bool isDefault;

  static AgentAccount? fromJson(Object? j) {
    if (j is! Map<String, dynamic>) return null;
    final name = jsonStr(j['name']);
    if (name.isEmpty) return null;
    return AgentAccount(
      name: name,
      color: jsonStr(j['color']),
      isDefault: j['default'] == true,
    );
  }

  @override
  bool operator ==(Object other) =>
      other is AgentAccount &&
      other.name == name &&
      other.color == color &&
      other.isDefault == isDefault;

  @override
  int get hashCode => Object.hash(name, color, isDefault);
}
