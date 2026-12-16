import 'package:flutter/widgets.dart';

/// The fonts have no arrows: "↳" ([turn]) and "→", drawn in the text's
/// colour, one character cell wide.
class TextArrow extends StatelessWidget {
  const TextArrow({
    super.key,
    this.turn = false,
    required this.color,
    required this.size,
  });

  final bool turn;
  final Color color;
  final double size;

  @override
  Widget build(BuildContext context) => CustomPaint(
    size: Size(size * 0.6, size),
    painter: _ArrowPainter(turn, color),
  );
}

class _ArrowPainter extends CustomPainter {
  _ArrowPainter(this.turn, this.color);

  final bool turn;
  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    final w = size.width, h = size.height;
    final y = turn ? h * 0.68 : h * 0.55;
    final path = Path();
    if (turn) {
      path
        ..moveTo(w * 0.15, h * 0.25)
        ..lineTo(w * 0.15, y)
        ..lineTo(w * 0.95, y);
    } else {
      path
        ..moveTo(w * 0.05, y)
        ..lineTo(w * 0.95, y);
    }
    path
      ..moveTo(w * 0.6, y - h * 0.2)
      ..lineTo(w * 0.95, y)
      ..lineTo(w * 0.6, y + h * 0.2);
    canvas.drawPath(
      path,
      Paint()
        ..color = color
        ..style = PaintingStyle.stroke
        ..strokeWidth = h * 0.09
        ..strokeCap = StrokeCap.square
        ..strokeJoin = StrokeJoin.miter,
    );
  }

  @override
  bool shouldRepaint(_ArrowPainter old) =>
      old.turn != turn || old.color != color;
}
