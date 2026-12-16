import 'package:flutter/widgets.dart';

import '../widgets.dart';

/// A square "‹" button that closes the card (hosts without an edge swipe),
/// the same height and outline as the [AgentButton]s beside it.
class CardBackButton extends StatelessWidget {
  const CardBackButton({
    super.key,
    required this.onTap,
    required this.ink,
    required this.outline,
    required this.pressedFill,
    required this.pressedInk,
    this.square = false,
    this.size = 68,
  });

  final VoidCallback onTap;
  final Color ink;
  final Color outline;
  final Color pressedFill;
  final Color pressedInk;

  /// Square corners (the agent page).
  final bool square;
  final double size;

  @override
  Widget build(BuildContext context) {
    return Semantics(
      button: true,
      label: 'back',
      child: Pressable(
        key: const Key('agent-back'),
        onTap: onTap,
        builder: (context, pressed) => Container(
          width: size,
          height: size,
          decoration: BoxDecoration(
            color: pressed ? pressedFill : null,
            borderRadius: square ? null : BorderRadius.circular(14),
            border: Border.all(
              color: pressed ? pressedFill : outline,
              width: 2,
            ),
          ),
          child: CustomPaint(
            painter: _ChevronPainter(pressed ? pressedInk : ink),
          ),
        ),
      ),
    );
  }
}

/// The "‹" alone, [size] square, for a back button with a word beside it.
class BackChevron extends StatelessWidget {
  const BackChevron({super.key, required this.color, this.size = 16});

  final Color color;
  final double size;

  @override
  Widget build(BuildContext context) =>
      CustomPaint(size: Size(size, size), painter: _ChevronPainter(color));
}

/// A square-capped "<", the deck's pixel style.
class _ChevronPainter extends CustomPainter {
  _ChevronPainter(this.color);

  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    final c = size.center(Offset.zero);
    canvas.drawPath(
      Path()
        ..moveTo(c.dx + 4, c.dy - 8)
        ..lineTo(c.dx - 4, c.dy)
        ..lineTo(c.dx + 4, c.dy + 8),
      Paint()
        ..color = color
        ..style = PaintingStyle.stroke
        ..strokeWidth = 3
        ..strokeCap = StrokeCap.square
        ..strokeJoin = StrokeJoin.miter,
    );
  }

  @override
  bool shouldRepaint(_ChevronPainter old) => old.color != color;
}
