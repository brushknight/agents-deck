import 'package:flutter/painting.dart';

import 'deck_tokens.dart';
import 'deck_type.dart';

/// The deck's theme by its first names: near-black surfaces, warm ink, one
/// accent, and the type styles of [DeckType]. The desk panel app and the
/// menu bar build on these names; the values come from DeckTokens
/// (clients/tokens/tokens.json).
abstract final class DeckHud {
  static const bg = DeckTokens.term;
  static const panel = DeckTokens.panel;
  static const ink = DeckTokens.ink;
  static const dim = DeckTokens.dim;
  static const accent = DeckTokens.orange;

  /// [DeckType.fontPackage]: where the font families come from. An app that
  /// registers the same families itself (the desk panel) sets this to null.
  static String? get fontPackage => DeckType.fontPackage;
  static set fontPackage(String? package) => DeckType.fontPackage = package;

  /// [DeckType.rm]: values and headings in Roboto Mono.
  static TextStyle rm(
    double size,
    Color color, {
    double weight = 400,
    double? spacing,
  }) => DeckType.rm(size, color, weight: weight, spacing: spacing);

  /// [DeckType.serif]: names and questions in Instrument Serif.
  static TextStyle serif(double size, Color color) =>
      DeckType.serif(size, color);

  /// [DeckType.mono]: labels and status lines in Share Tech Mono.
  static TextStyle mono({
    double size = DeckTokens.labelSize,
    Color color = ink,
  }) => DeckType.mono(size: size, color: color);
}
