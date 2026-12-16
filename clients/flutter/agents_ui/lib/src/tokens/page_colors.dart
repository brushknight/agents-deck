import 'deck_tokens.dart';

/// The agent page's own colours, by the names the page uses. Each is a
/// token from DeckTokens (clients/tokens/tokens.json).
abstract final class PageColors {
  /// Outlines of square buttons and chips.
  static const rule = DeckTokens.rule;

  /// Body text: the last prompt, subagent rows.
  static const text = DeckTokens.text;

  /// Labels and quiet text.
  static const muted = DeckTokens.muted;

  /// The "$" before a command, the stage it is at.
  static const orange2 = DeckTokens.orange2;

  /// The pet's level: its bar, "tap to hatch".
  static const level = DeckTokens.level;

  /// The level bar's empty part.
  static const track = DeckTokens.levelTrack;

  /// A context segment that is not used yet.
  static const segmentOff = DeckTokens.ringTrack;

  /// Text and boxes on the orange card.
  static const inkOnOrange = DeckTokens.term;

  /// Shapes still ahead (the next stage), the critter box's dashed edge.
  static const silhouette = DeckTokens.edge;

  /// The pet's tiles: strength, what it ate, its hat, when it hatched.
  static const strength = DeckTokens.petStrength;
  static const ate = DeckTokens.petAte;
  static const hat = DeckTokens.petHat;
  static const hatched = DeckTokens.petHatched;

  /// No fill.
  static const clear = DeckTokens.clear;
}
