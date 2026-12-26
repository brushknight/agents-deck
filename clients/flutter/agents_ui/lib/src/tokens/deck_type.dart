import 'package:flutter/painting.dart';

import 'deck_tokens.dart';

/// The deck's type styles: two monospace faces (Share Tech Mono for labels,
/// Roboto Mono for values) and a serif for names (Instrument Serif). The
/// faces, sizes and tracking come from DeckTokens
/// (clients/tokens/tokens.json).
abstract final class DeckType {
  /// Where the font families come from. This package bundles both faces; an
  /// app that registers the same families itself (the desk panel) sets this
  /// to null so text resolves to its own fonts.
  static String? fontPackage = 'agents_deck_ui';

  /// Values and headings: Roboto Mono (variable weight).
  static TextStyle rm(
    double size,
    Color color, {
    double weight = 400,
    double? spacing,
  }) => TextStyle(
    fontFamily: DeckTokens.fontMono,
    package: fontPackage,
    fontSize: size,
    color: color,
    height: 1.0,
    letterSpacing: spacing,
    fontVariations: [FontVariation('wght', weight)],
  );

  /// Names and questions on an agent's page: Instrument Serif, always from
  /// this package (hosts that set [fontPackage] to null don't register it).
  static TextStyle serif(double size, Color color) => TextStyle(
    fontFamily: DeckTokens.fontSerif,
    package: 'agents_deck_ui',
    fontSize: size,
    color: color,
    height: 1.0,
    letterSpacing: size * DeckTokens.serifTracking,
  );

  /// Labels and status lines: Share Tech Mono, slightly tracked.
  static TextStyle mono({
    double size = DeckTokens.labelSize,
    Color color = DeckTokens.ink,
  }) => TextStyle(
    fontFamily: DeckTokens.fontLabel,
    package: fontPackage,
    fontSize: size,
    color: color,
    letterSpacing: DeckTokens.labelTracking,
  );
}
