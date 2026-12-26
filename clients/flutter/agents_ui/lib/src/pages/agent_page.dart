import 'package:flutter/widgets.dart';

import '../organisms/agent_details.dart';
import 'deck_scope.dart';

/// An agent's page, opened from its tile: reads the deck from [DeckScope]
/// and hands the agent's details the state, the commands and the two reads
/// it makes.
class AgentPage extends StatelessWidget {
  const AgentPage({
    super.key,
    required this.agentId,
    required this.onClose,
    this.onVisible,
    this.showBack = false,
    this.menuBar = false,
  });

  final String agentId;
  final VoidCallback onClose;

  /// Shown (true) and gone (false): the deck pauses its critters while the
  /// page covers it.
  final ValueChanged<bool>? onVisible;

  /// A back button, for hosts without an edge swipe (the menu bar app).
  final bool showBack;

  /// In the menu bar app: no text under 16 design pixels.
  final bool menuBar;

  @override
  Widget build(BuildContext context) {
    final deck = DeckScope.of(context);
    return AgentDetail.parts(
      snapshot: deck.queries.snapshot,
      commands: deck.commands,
      accounts: deck.queries.accounts,
      refresh: deck.queries.refresh,
      agentId: agentId,
      onClose: onClose,
      onVisible: onVisible,
      showBack: showBack,
      menuBar: menuBar,
    );
  }
}
