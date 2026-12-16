import 'package:flutter/foundation.dart';

/// What a command came back with.
enum AgentsResultKind {
  ok,

  /// 409: the prompt was answered/replaced meanwhile.
  conflict,

  /// 400: the key isn't one of the prompt's options.
  rejected,

  /// Network, auth, timeout or server error.
  failed,
}

@immutable
class AgentsResult {
  const AgentsResult(this.kind, [this.message]);

  static const ok = AgentsResult(AgentsResultKind.ok);

  final AgentsResultKind kind;
  final String? message;

  bool get isOk => kind == AgentsResultKind.ok;

  @override
  String toString() => 'AgentsResult($kind, $message)';
}
