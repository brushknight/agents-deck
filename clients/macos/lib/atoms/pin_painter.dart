import 'package:flutter/widgets.dart';

/// A small pushpin: a head, a collar and a needle.
class PinPainter extends CustomPainter {
  const PinPainter(this.color);

  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    final u = size.shortestSide / 11;
    final paint = Paint()..color = color;
    canvas.drawRect(Rect.fromLTWH(3 * u, 0, 5 * u, 5 * u), paint); // head
    canvas.drawRect(
      Rect.fromLTWH(1 * u, 5 * u, 9 * u, 1.5 * u),
      paint,
    ); // collar
    canvas.drawRect(
      Rect.fromLTWH(5 * u, 6.5 * u, 1 * u, 4.5 * u),
      paint,
    ); // needle
  }

  @override
  bool shouldRepaint(PinPainter old) => old.color != color;
}
