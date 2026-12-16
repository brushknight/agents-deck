import 'package:flutter/widgets.dart';

import '../data/model/agent.dart';
import '../atoms/text_arrow.dart';
import '../rules/agent_words.dart';
import '../tokens/deck_hud.dart';
import '../tokens/page_colors.dart';

/// An agent's working subagents under what it does now: one "↳ task · type"
/// line each, [maxRows] at most (the count beside "doing now" says how many
/// there are in all).
class SubagentRows extends StatelessWidget {
  const SubagentRows({super.key, required this.subagents, this.maxRows = 2});

  final List<AgentSubagent> subagents;
  final int maxRows;

  @override
  Widget build(BuildContext context) {
    final shown = subagents.take(maxRows).toList();
    return Semantics(
      label:
          '${subagentCount(subagents.length)}: '
          '${subagents.map((s) => s.title).join(', ')}',
      child: Column(
        key: const Key('agent-subagents'),
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          for (final s in shown) ...[
            const SizedBox(height: 8),
            Text.rich(
              TextSpan(
                children: [
                  const WidgetSpan(
                    alignment: PlaceholderAlignment.middle,
                    child: TextArrow(turn: true, color: DeckHud.dim, size: 18),
                  ),
                  const TextSpan(text: ' '),
                  TextSpan(text: s.title.isNotEmpty ? s.title : s.type),
                  if (s.title.isNotEmpty && s.type.isNotEmpty)
                    TextSpan(
                      text: ' · ${s.type.toLowerCase()}',
                      style: const TextStyle(color: DeckHud.dim),
                    ),
                ],
              ),
              key: Key('agent-subagent-${s.id}'),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: DeckHud.rm(18, PageColors.text).copyWith(height: 24 / 18),
            ),
          ],
        ],
      ),
    );
  }
}
