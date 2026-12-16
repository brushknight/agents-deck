import 'package:flutter/widgets.dart';

/// How many device pixels one design pixel of the deck takes, when a host
/// scales the deck (the menu bar app shows the 720 deck at 0.61): the grid
/// then puts every tile edge and gap on whole device pixels, so tiles are
/// all one size, gaps even and borders crisp.
class DeckPixels extends InheritedWidget {
  const DeckPixels({
    super.key,
    required this.devicePerDesign,
    required super.child,
  });

  final double devicePerDesign;

  static double? of(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<DeckPixels>()?.devicePerDesign;

  /// [v] design pixels, to the nearest whole device pixel (unchanged
  /// without a [DeckPixels] above).
  static double snap(BuildContext context, double v) {
    final s = of(context);
    if (s == null || s <= 0) return v;
    return (v * s).roundToDouble() / s;
  }

  @override
  bool updateShouldNotify(DeckPixels old) =>
      old.devicePerDesign != devicePerDesign;
}
