import 'package:flutter/widgets.dart';

import '../atoms/deck_pixels.dart';
import '../tokens/deck_hud.dart';

/// The deck's layout: the pages on top, the row of page bars under them,
/// and optional readouts in that row's corners (the usage on the left, on
/// the panel; the machines on the right, with more than one). The tiles keep their width and get a little shorter so the bar
/// row fits in the same square.
class DeckFrame extends StatelessWidget {
  const DeckFrame({
    super.key,
    required this.pages,
    required this.bars,
    this.corner,
    this.trailing,
  });

  /// The pages, side by side (a page view).
  final Widget pages;

  /// The page bars, across the bottom row.
  final Widget bars;

  /// Bottom left beside the page bars, 14 px from the screen's edge.
  final Widget? corner;

  /// Bottom right beside the page bars, 14 px from the screen's edge.
  final Widget? trailing;

  static const barsHeight = 34.0;

  @override
  Widget build(BuildContext context) {
    final corner = this.corner;
    final trailing = this.trailing;
    return Padding(
      // On whole device pixels when the host scales the deck.
      // With a readout in a corner the grid sits 13 px from the top
      // (where the usage row was: up 21 px), its tiles a little taller.
      padding: EdgeInsets.fromLTRB(
        DeckPixels.snap(context, 8),
        DeckPixels.snap(context, corner != null || trailing != null ? 13 : 8),
        DeckPixels.snap(context, 8),
        0,
      ),
      child: Column(
        children: [
          Expanded(child: pages),
          SizedBox(
            height: barsHeight,
            child: Stack(
              children: [
                Positioned.fill(child: bars),
                if (corner != null)
                  Positioned(
                    left: 14 - DeckPixels.snap(context, 8),
                    top: 0,
                    bottom: 0,
                    child: Center(child: corner),
                  ),
                if (trailing != null)
                  Positioned(
                    right: 14 - DeckPixels.snap(context, 8),
                    top: 0,
                    bottom: 0,
                    child: Center(child: trailing),
                  ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

/// The deck's text, whatever the host app's theme: every style here names
/// its own font and size, and this keeps the rest from inheriting the host's
/// (a Material theme's font, underlines outside a Material, a system text
/// scale). The deck is laid out in design pixels; hosts scale it as a
/// whole.
Widget agentsOwnText(Widget child) => Builder(
  builder: (context) => MediaQuery(
    data: (MediaQuery.maybeOf(context) ?? const MediaQueryData()).copyWith(
      textScaler: TextScaler.noScaling,
    ),
    child: DefaultTextStyle(
      style: DeckHud.rm(
        16,
        DeckHud.ink,
      ).copyWith(decoration: TextDecoration.none),
      child: child,
    ),
  ),
);
