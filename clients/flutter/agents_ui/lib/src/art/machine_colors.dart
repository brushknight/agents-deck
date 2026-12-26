import 'package:flutter/painting.dart';

import '../tokens/deck_tokens.dart';

/// Machine colours, in the service's order: a machine's colour n
/// (`machineColor` on an agent, `color` in /v1/machines; docs/protocol.md,
/// Machines) is entry n. The service picks n, so every screen (the web's
/// art/colors.js, the boards' deck_machine_rgb) draws a machine alike.
const machinePalette = [
  Color(0xFF4FB3A6), // teal
  Color(0xFFE8B94A), // yellow
  Color(0xFF8FA8E8), // blue
  Color(0xFFD97BA6), // pink
  Color(0xFF9BC46B), // green
  Color(0xFFC98B6B), // brown
  Color(0xFFB48FE0), // purple
  Color(0xFFE07A5F), // red
];

/// Colour [n] of [machinePalette]; out of range gives colour 0.
Color machineColorOf(int n) =>
    n >= 0 && n < machinePalette.length ? machinePalette[n] : machinePalette[0];

/// A machine out of reach: its letter on the rule colour, in muted ink.
const machineOffFill = DeckTokens.rule;
const machineOffInk = DeckTokens.muted;
