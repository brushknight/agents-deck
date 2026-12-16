import 'package:flutter/widgets.dart';

import '../theme.dart';
import '../tokens/page_colors.dart';

/// A share as one row of square segments ([segments] of them), orange from
/// [hotFrom] up. On the agent page it is the context.
class SegmentBar extends StatelessWidget {
  const SegmentBar(
    this.fraction, {
    super.key,
    this.segments = 40,
    this.hotFrom = 0.85,
  });

  final double fraction;
  final int segments;
  final double hotFrom;

  @override
  Widget build(BuildContext context) {
    final n = segments;
    final on = (fraction.clamp(0.0, 1.0) * n).round();
    final hot = fraction >= hotFrom;
    // As tall as the percentage's digits beside it (18 px mono: 13).
    return SizedBox(
      height: 13,
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          for (var i = 0; i < n; i++) ...[
            if (i > 0) const SizedBox(width: 3),
            Expanded(
              child: ColoredBox(
                color: i < on
                    ? (hot ? DeckHud.accent : DeckHud.ink)
                    : PageColors.segmentOff,
              ),
            ),
          ],
        ],
      ),
    );
  }
}
