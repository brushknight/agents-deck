import 'package:flutter/widgets.dart';

import '../tokens/deck_hud.dart';

/// A name in the serif: as big as [size] when it fits on one line, else
/// the largest size down to [smallest] that does, else two lines at
/// [smallest]. It is measured in the font it is drawn in, so it never cuts
/// a name short.
class FitName extends StatelessWidget {
  const FitName(
    this.text, {
    super.key,
    required this.color,
    required this.size,
    required this.smallest,
  });

  final String text;
  final Color color;
  final double size;
  final double smallest;

  TextStyle _style(double s) =>
      DeckHud.serif(s, color).copyWith(height: s * 1.04 / s);

  @override
  Widget build(BuildContext context) => LayoutBuilder(
    builder: (context, box) {
      for (var s = size; s >= smallest; s -= 2) {
        final tp = TextPainter(
          text: TextSpan(text: text, style: _style(s)),
          textDirection: TextDirection.ltr,
          maxLines: 1,
        )..layout();
        final fits = tp.width <= box.maxWidth;
        tp.dispose();
        if (fits) {
          return Text(text, maxLines: 1, softWrap: false, style: _style(s));
        }
      }
      return Text(
        text,
        maxLines: 2,
        overflow: TextOverflow.ellipsis,
        style: _style(smallest),
      );
    },
  );
}
