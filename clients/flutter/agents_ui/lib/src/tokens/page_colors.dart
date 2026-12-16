import 'package:flutter/painting.dart';

/// The agent page's own colours, with the values the page has today. The
/// one token source (clients/tokens) takes them over when it lands.
abstract final class PageColors {
  /// Outlines of square buttons and chips.
  static const rule = Color(0xFF3B3A36);

  /// Body text: the last prompt, subagent rows.
  static const text = Color(0xFFC9C5BC);

  /// Labels and quiet text.
  static const muted = Color(0xFF9A968C);

  /// The "$" before a command, the stage it is at.
  static const orange2 = Color(0xFFFF6A2E);

  /// The pet's level: its bar, "tap to hatch".
  static const level = Color(0xFFFF8A4C);

  /// The level bar's empty part.
  static const track = Color(0xFF2E2D2A);

  /// A context segment that is not used yet.
  static const segmentOff = Color(0xFF2A2925);

  /// Text and boxes on the orange card.
  static const inkOnOrange = Color(0xFF0A0A0A);

  /// Shapes still ahead (the next stage), the critter box's dashed edge.
  static const silhouette = Color(0xFF55524B);

  /// The pet's tiles: strength, what it ate, its hat, when it hatched.
  static const strength = Color(0xFFE8452B);
  static const ate = Color(0xFF5EC4D6);
  static const hat = Color(0xFFB48CE0);
  static const hatched = Color(0xFF8FCB6B);

  /// No fill.
  static const clear = Color(0x00000000);
}
