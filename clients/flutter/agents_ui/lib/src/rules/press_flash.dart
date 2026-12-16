import 'package:flutter/painting.dart';

import '../tokens/deck_hud.dart';

/// How a pressed control answers: "sent" inverts it for a moment, an error
/// flashes it orange.
enum PressFlash { sent, error }

/// Which control flashes, and how. One per agent page: the control a
/// command was sent from last.
class FlashState {
  const FlashState({this.key, this.flash});

  /// The control: an answer's key, 'focus', 'interrupt', 'send'...
  final String? key;
  final PressFlash? flash;

  /// [control] shows "sent" (or its own word for it) now.
  bool sent(String control) => key == control && flash == PressFlash.sent;

  /// Fill and ink for [control] while it flashes; null when it does not.
  /// On the orange card an orange flash would vanish, so an error there
  /// inverts to ink on orange instead.
  (Color, Color)? colors(String control, {required bool onAccent}) {
    if (key != control || flash == null) return null;
    return switch (flash!) {
      PressFlash.sent => (DeckHud.ink, DeckHud.bg),
      PressFlash.error =>
        onAccent ? (DeckHud.bg, DeckHud.ink) : (DeckHud.accent, DeckHud.bg),
    };
  }
}
