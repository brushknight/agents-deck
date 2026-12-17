import 'package:flutter/widgets.dart';

import '../tokens/deck_hud.dart';
import 'pressable.dart';

/// Rounded command button (68 px, 14 radius, 2 px outline). Pressed
/// inverts to [pressedFill]/[pressedInk] — the house press feedback.
class AgentButton extends StatelessWidget {
  const AgentButton({
    super.key,
    required this.label,
    required this.onTap,
    required this.fill,
    required this.ink,
    required this.outline,
    required this.pressedFill,
    required this.pressedInk,
    this.height = 68,
    this.fontSize = 19,
    this.alignLeft = false,
    this.square = false,
  });

  final String label;

  /// The agent page with pets on: square corners and a bold label, in
  /// capitals unless it is a left-aligned answer.
  final bool square;

  /// Null: disabled (no press feedback).
  final VoidCallback? onTap;
  final Color fill;
  final Color ink;
  final Color outline;
  final Color pressedFill;
  final Color pressedInk;
  final double height;
  final double fontSize;
  final bool alignLeft;

  @override
  Widget build(BuildContext context) {
    return Pressable(
      onTap: onTap,
      builder: (context, pressed) => Container(
        height: height,
        alignment: alignLeft ? Alignment.centerLeft : Alignment.center,
        padding: const EdgeInsets.symmetric(horizontal: 22),
        decoration: BoxDecoration(
          color: pressed ? pressedFill : fill,
          borderRadius: square ? null : BorderRadius.circular(14),
          border: Border.all(color: pressed ? pressedFill : outline, width: 2),
        ),
        child: Text(
          square && !alignLeft ? label.toUpperCase() : label,
          maxLines: 1,
          overflow: TextOverflow.ellipsis,
          style: square
              ? DeckHud.rm(
                  fontSize,
                  pressed ? pressedInk : ink,
                  weight: 700,
                  spacing: alignLeft ? 0 : fontSize * 0.12,
                )
              : DeckHud.mono(size: fontSize, color: pressed ? pressedInk : ink),
        ),
      ),
    );
  }
}
