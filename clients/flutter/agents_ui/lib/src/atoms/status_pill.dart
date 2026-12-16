import 'package:flutter/widgets.dart';

import '../tokens/deck_hud.dart';

/// A square chip in capitals: the agent's status on its page ("WORKING ·
/// 38M"), "READY TO HATCH", "HAT".
class StatusPill extends StatelessWidget {
  const StatusPill(
    this.text, {
    super.key,
    required this.fill,
    required this.ink,
    this.outline,
    this.size = 15,
  });

  final String text;
  final Color fill;
  final Color ink;
  final Color? outline;
  final double size;

  @override
  Widget build(BuildContext context) => Container(
    height: 30,
    padding: const EdgeInsets.symmetric(horizontal: 12),
    decoration: BoxDecoration(
      color: fill,
      border: outline == null ? null : Border.all(color: outline!, width: 2),
    ),
    child: Center(
      widthFactor: 1,
      child: Text(
        text.toUpperCase(),
        maxLines: 1,
        style: DeckHud.rm(size, ink, weight: 700, spacing: size * 0.12),
      ),
    ),
  );
}
