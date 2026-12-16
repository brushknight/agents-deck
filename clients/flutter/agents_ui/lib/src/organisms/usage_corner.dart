import 'package:flutter/widgets.dart';

import '../art/critter_art.dart';
import '../data/model/limits.dart';
import '../data/model/state.dart';
import '../molecules/agent_mascot.dart';
import '../rules/agent_look.dart';
import '../rules/usage.dart';
import '../tokens/deck_hud.dart';

/// The colour that marks an account: its hat colour (from an agent that
/// runs in it), Codex's tool colour, else ink.
Color limitColor(AgentsState state, AgentLimits l) {
  if (l.tool != 'claude' || l.account.isEmpty) return agentToolColor(l.tool);
  for (final a in state.agents) {
    if (a.account?.name == l.account) return hatColor(a.account!.color).$1;
  }
  return agentToolColor(l.tool);
}

/// The deck's bottom-left corner: the account in use as a tiny critter in
/// its colour and its week, then the second source as a dot and its week.
/// Orange past 80% and when out. Nothing without limits.
class UsageCorner extends StatelessWidget {
  const UsageCorner({super.key, required this.state, this.size = 15});

  final AgentsState state;
  final double size;

  @override
  Widget build(BuildContext context) {
    final sources = cornerSources(state);
    if (sources.isEmpty) return const SizedBox.shrink();
    Widget value(AgentLimits l, String key) {
      final w = weekOf(l);
      return Text(
        w == null ? '–' : cornerValue(w),
        key: Key('usage-corner-$key'),
        maxLines: 1,
        softWrap: false,
        style: DeckHud.rm(
          size,
          w == null || w.reset
              ? DeckHud.dim
              : (w.hot ? DeckHud.accent : DeckHud.ink),
          weight: 700,
          spacing: size * 0.02,
        ),
      );
    }

    final gap = size * 7 / 15;
    return Row(
      key: const Key('usage-corner'),
      mainAxisSize: MainAxisSize.min,
      children: [
        CritterIcon(
          size: Size(size * 14 / 15, size * 8 / 15),
          color: limitColor(state, sources.first),
        ),
        SizedBox(width: gap),
        value(sources.first, 'first'),
        if (sources.length > 1) ...[
          SizedBox(width: gap + size * 6 / 15),
          Container(
            width: size * 8 / 15,
            height: size * 8 / 15,
            decoration: BoxDecoration(
              color: limitColor(state, sources[1]),
              shape: BoxShape.circle,
            ),
          ),
          SizedBox(width: gap),
          value(sources[1], 'second'),
        ],
      ],
    );
  }
}
