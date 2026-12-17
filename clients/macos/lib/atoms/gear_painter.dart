import 'dart:math' as math;

import 'package:flutter/widgets.dart';

/// A small gear: a ring with eight square teeth and a hole.
class GearPainter extends CustomPainter {
  const GearPainter(this.color);

  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    final c = size.center(Offset.zero);
    final r = size.shortestSide / 2;
    final paint = Paint()..color = color;
    final path = Path()
      ..addOval(Rect.fromCircle(center: c, radius: r * 0.68))
      ..fillType = PathFillType.evenOdd;
    for (var i = 0; i < 8; i++) {
      final a = i * math.pi / 4;
      canvas.save();
      canvas.translate(c.dx, c.dy);
      canvas.rotate(a);
      canvas.drawRect(Rect.fromLTWH(-r * 0.17, -r, r * 0.34, r * 0.4), paint);
      canvas.restore();
    }
    path.addOval(Rect.fromCircle(center: c, radius: r * 0.28));
    canvas.drawPath(path, paint);
  }

  @override
  bool shouldRepaint(GearPainter old) => old.color != color;
}
