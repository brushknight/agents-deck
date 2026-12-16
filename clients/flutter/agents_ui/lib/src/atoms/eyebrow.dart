import 'package:flutter/widgets.dart';

import '../tokens/deck_hud.dart';

/// A small capitalised label ("DOING NOW"), with an optional dimmer tail
/// (" · BASH").
class Eyebrow extends StatelessWidget {
  const Eyebrow(
    this.text,
    this.color, {
    super.key,
    this.tail = '',
    this.tailColor,
    this.size = 16,
  });

  final String text;
  final Color color;
  final String tail;
  final Color? tailColor;
  final double size;

  @override
  Widget build(BuildContext context) => Text.rich(
    TextSpan(
      children: [
        TextSpan(text: text.toUpperCase()),
        if (tail.isNotEmpty)
          TextSpan(
            text: ' · ${tail.toUpperCase()}',
            style: TextStyle(color: tailColor ?? DeckHud.dim),
          ),
      ],
    ),
    maxLines: 1,
    overflow: TextOverflow.ellipsis,
    style: DeckHud.rm(
      size,
      color,
      weight: 700,
      spacing: size * 0.12,
    ).copyWith(height: 1.25),
  );
}
