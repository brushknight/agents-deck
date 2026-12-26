import 'package:flutter/foundation.dart';

/// The pages of the Settings window (`<dashboard>/settings#<page>`).
const settingsPages = [
  'general',
  'agents',
  'boards',
  'machines',
  'network',
  'updates',
  'troubleshoot',
  'about',
];

/// What the service says about itself: `GET /admin/v1/system` on its socket.
@immutable
class DeckSystem {
  const DeckSystem({
    this.version = '',
    this.platform = '',
    this.install = '',
    this.boardsOnline = 0,
    this.boardsTotal = 0,
    this.boardsPending = 0,
    this.newPorts = 0,
    this.updateState = 'none',
    this.updateVersion = '',
    this.firmwareUpdates = 0,
    this.cpuBusy = false,
    this.cpuPercent = 0,
  });

  factory DeckSystem.fromJson(Map<String, dynamic> j) {
    Map<String, dynamic> obj(String k) =>
        j[k] is Map<String, dynamic> ? j[k] as Map<String, dynamic> : const {};
    int n(Map<String, dynamic> m, String k) =>
        m[k] is num ? (m[k] as num).toInt() : 0;
    String s(Map<String, dynamic> m, String k) =>
        m[k] is String ? m[k] as String : '';
    final boards = obj('boards');
    final update = obj('update');
    final cpu = obj('cpu');
    return DeckSystem(
      version: s(j, 'version'),
      platform: s(j, 'platform'),
      install: s(j, 'install'),
      boardsOnline: n(boards, 'online'),
      boardsTotal: n(boards, 'total'),
      boardsPending: n(boards, 'pending'),
      newPorts: n(obj('ports'), 'new'),
      updateState: s(update, 'state').isEmpty ? 'none' : s(update, 'state'),
      updateVersion: s(update, 'version'),
      firmwareUpdates: n(j, 'firmware_updates'),
      cpuBusy: cpu['busy'] == true,
      cpuPercent: cpu['percent'] is num ? (cpu['percent'] as num).round() : 0,
    );
  }

  final String version;
  final String platform;

  /// How the app was installed: app, windows, deb, archive, source.
  final String install;
  final int boardsOnline;
  final int boardsTotal;

  /// Boards waiting for you to approve them.
  final int boardsPending;

  /// Boards plugged in over USB that the deck doesn't know yet.
  final int newPorts;

  /// none, available, ready, installing or disabled.
  final String updateState;
  final String updateVersion;
  final int firmwareUpdates;

  /// The CPU guard: the whole computer has been over its CPU limit for a
  /// while (`cpu.busy`), and how busy it is (`cpu.percent`, every core: 100).
  final bool cpuBusy;
  final int cpuPercent;
}

enum ServiceState {
  /// Not asked yet.
  checking,

  /// The socket answers.
  running,

  /// No socket, or nothing answers on it.
  notRunning,
}

@immutable
class ServiceStatus {
  const ServiceStatus(
    this.state, {
    this.system,
    this.canStart = false,
    this.starting = false,
    this.problem,
  });

  final ServiceState state;

  /// Null while not running, and on an older service without
  /// `/admin/v1/system` (it answers 404): then only "running" is known.
  final DeckSystem? system;

  /// An `agentctl` came with the app, so Start can install the service.
  final bool canStart;

  /// `agentctl install` is running, or the app waits for the socket after it.
  final bool starting;

  /// Why the last Start failed.
  final String? problem;

  ServiceStatus copyWith({
    ServiceState? state,
    DeckSystem? system,
    bool clearSystem = false,
    bool? canStart,
    bool? starting,
    String? problem,
    bool clearProblem = false,
  }) => ServiceStatus(
    state ?? this.state,
    system: clearSystem ? null : (system ?? this.system),
    canStart: canStart ?? this.canStart,
    starting: starting ?? this.starting,
    problem: clearProblem ? null : (problem ?? this.problem),
  );
}
