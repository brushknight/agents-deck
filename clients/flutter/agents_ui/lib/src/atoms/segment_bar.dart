import 'package:flutter/widgets.dart';

import '../theme.dart';
import '../tokens/page_colors.dart';

/// A share as one row of square segments ([segments] of them), orange when
/// hot. The one segmented bar: the context on the agent page, an account's
/// week in the usage row, and (as [SegmentBar.ticks]) the tick meter.
class SegmentBar extends StatelessWidget {
  /// Segments that share the width ([segmentWidth] null), or [segmentWidth]
  /// wide each with the row as wide as they are. Hot from [hotFrom], or as
  /// [hot] says when given.
  const SegmentBar(
    this.fraction, {
    super.key,
    this.segments = 40,
    this.hotFrom = 0.85,
    this.hot,
    this.segmentWidth,
    this.gap = 3,
    this.height = 13,
  }) : _tickColor = null;

  /// Thin ticks every 6 px with a solid bar over the filled part, all in
  /// [color] (context used, a volume, and the like).
  const SegmentBar.ticks(
    this.fraction, {
    super.key,
    required Color color,
    this.height = 14,
  }) : _tickColor = color,
       segments = 0,
       hotFrom = 1,
       hot = null,
       segmentWidth = null,
       gap = 0;

  /// 0..1.
  final double fraction;
  final int segments;
  final double hotFrom;
  final bool? hot;
  final double? segmentWidth;
  final double gap;
  final double height;
  final Color? _tickColor;

  @override
  Widget build(BuildContext context) {
    final tick = _tickColor;
    if (tick != null) {
      return SizedBox(
        height: height,
        child: CustomPaint(
          size: Size.infinite,
          painter: _TicksPainter(fraction.clamp(0.0, 1.0), tick),
        ),
      );
    }
    final n = segments;
    final on = (fraction.clamp(0.0, 1.0) * n).round();
    final color = (hot ?? fraction >= hotFrom) ? DeckHud.accent : DeckHud.ink;
    final w = segmentWidth;
    if (w != null) {
      return Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          for (var i = 0; i < n; i++) ...[
            if (i > 0) SizedBox(width: gap),
            SizedBox(
              width: w,
              height: height,
              child: ColoredBox(
                color: i < on ? color : PageColors.segmentOff,
              ),
            ),
          ],
        ],
      );
    }
    // As tall as the percentage's digits beside it (18 px mono: 13).
    return SizedBox(
      height: height,
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          for (var i = 0; i < n; i++) ...[
            if (i > 0) SizedBox(width: gap),
            Expanded(
              child: ColoredBox(
                color: i < on ? color : PageColors.segmentOff,
              ),
            ),
          ],
        ],
      ),
    );
  }
}

/// The tick meter under its old name, for apps built on it (the desk panel):
/// the same as [SegmentBar.ticks].
class TickBar extends StatelessWidget {
  const TickBar({
    super.key,
    required this.value,
    required this.color,
    this.height = 14,
  });

  /// 0..1.
  final double value;
  final Color color;
  final double height;

  @override
  Widget build(BuildContext context) =>
      SegmentBar.ticks(value, color: color, height: height);
}

class _TicksPainter extends CustomPainter {
  _TicksPainter(this.value, this.color);

  final double value;
  final Color color;

  static const _pitch = 6.0;

  @override
  void paint(Canvas canvas, Size size) {
    final mid = size.height / 2;
    final thin = Paint()
      ..color = color
      ..strokeWidth = 1.6;
    for (var x = 0.0; x < size.width; x += _pitch) {
      canvas.drawLine(Offset(x, mid - 3.5), Offset(x, mid + 3.5), thin);
    }
    if (value <= 0) return;
    canvas.drawLine(
      Offset(0, mid),
      Offset(size.width * value, mid),
      Paint()
        ..color = color
        ..strokeWidth = 7,
    );
  }

  @override
  bool shouldRepaint(_TicksPainter old) =>
      old.value != value || old.color != color;
}
