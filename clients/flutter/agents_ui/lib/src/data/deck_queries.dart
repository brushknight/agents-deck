import 'package:flutter/foundation.dart';

import 'model/account.dart';
import 'model/live_session.dart';
import 'model/snapshot.dart';

/// What a page reads from the deck: the live fleet state and the lists it
/// asks for (docs/frontend.md, "Queries apart from commands").
abstract interface class DeckQueries {
  ValueListenable<AgentsSnapshot> get snapshot;

  /// `GET /v1/live` — Claude sessions started by hand in other terminals.
  Future<List<LiveSession>> liveSessions();

  /// `GET /v1/accounts` — the Claude accounts set up on the Mac (empty while
  /// there is only one).
  Future<List<AgentAccount>> accounts();

  /// One-off `GET /v1/state` (after a 409, so the new prompt shows at once).
  Future<void> refresh();
}
