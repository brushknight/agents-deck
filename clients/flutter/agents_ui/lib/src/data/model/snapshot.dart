import 'package:flutter/foundation.dart';

import 'state.dart';

/// Where the link to the agents daemon stands.
enum AgentsLink {
  /// No pairing values on this panel yet.
  unconfigured,

  /// First connect in flight (nothing received yet).
  connecting,

  /// Event stream up; [AgentsSnapshot.state] is live.
  connected,

  /// Lost or refused; retrying with backoff. The last state (if any) is
  /// kept so the grid can show it dimmed.
  offline,
}

/// What the UI renders from: the link, the latest fleet state, and a short
/// reason when something is wrong ("certificate mismatch", "not paired",
/// "connection refused").
@immutable
class AgentsSnapshot {
  const AgentsSnapshot({required this.link, this.state, this.problem});

  final AgentsLink link;
  final AgentsState? state;
  final String? problem;

  AgentsSnapshot copyWith({
    AgentsLink? link,
    AgentsState? state,
    String? problem,
  }) => AgentsSnapshot(
    link: link ?? this.link,
    state: state ?? this.state,
    problem: problem,
  );
}
