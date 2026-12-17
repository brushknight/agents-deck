import 'package:flutter/widgets.dart';

import '../data/model/agent.dart';
import '../data/model/state.dart';
import '../organisms/agent_tile.dart';
import '../organisms/needs_you_grid.dart';
import '../rules/needs_you.dart';

/// The "Needs you" screen, one step left of the deck's first page: the
/// agents that need you, each in its spot, as the deck's own tiles.
class AttentionPage extends StatelessWidget {
  const AttentionPage({
    super.key,
    required this.state,
    required this.needsYou,
    required this.onOpen,
  });

  final AgentsState state;

  /// Who is on the screen, and in which spot.
  final NeedsYou needsYou;

  /// Opens an agent's page from its tile.
  final void Function(BuildContext tileContext, GlobalKey tileKey, Agent a)
  onOpen;

  @override
  Widget build(BuildContext context) => AttentionScreen(
    needsYou: needsYou,
    tile: (a) => AgentTile(
      key: ValueKey('attention-tile-${a.id}'),
      agent: a,
      state: state,
      onOpen: onOpen,
    ),
  );
}
