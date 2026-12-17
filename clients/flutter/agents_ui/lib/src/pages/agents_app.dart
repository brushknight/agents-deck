import 'package:flutter/foundation.dart';
import 'package:flutter/widgets.dart';

import '../data/deck_commands.dart';
import '../organisms/pairing_card.dart';
import '../templates/card_morph.dart';
import 'deck_page.dart';
import 'deck_scope.dart';

/// Agents app: a Stream-Deck-style board of the Mac's coding agents
/// (`agentctl serve`). Chrome-less 4×4 grid, one tile per agent by slot,
/// each tile morphing into that agent's card. The host decides how cards
/// open ([openCard] + [cardHost]); by default the built-in [CardMorph].
///
/// Tiles sit at their slot, so the board can have gaps: arrange it freely.
/// Pages hold 16 slots each (page = slot ~/ 16), with bars underneath.
///
/// One step to the left of the first page is the "Needs you" screen
/// (`AttentionScreen`): only the agents that need you, each in the spot the
/// service gave it (`NeedsYou`). The deck always opens on its first
/// page; swipe right, scroll, press the left arrow or tap the mark at the
/// far left of the bars to get there.
///
/// It puts [source] in a [DeckScope], as its queries and its commands, and
/// the deck's page under it.
class AgentsApp extends StatelessWidget {
  const AgentsApp({
    super.key,
    required this.source,
    this.animate = true,
    this.openCard,
    this.cardHost,
    this.pairingCard,
    this.visible,
    this.backButton = true,
    this.menuBar = false,
  }) : assert(
         (openCard == null) == (cardHost == null),
         'openCard and cardHost come together',
       );

  final AgentsSource source;

  /// Opens an agent's card from its tile; null = [CardMorph.open].
  final AgentCardOpener? openCard;

  /// Wraps the board so [openCard] can find its host; null = [CardMorph].
  final Widget Function(Widget board)? cardHost;

  /// A back button on every screen that isn't the deck (an agent's page, a
  /// prompt, the pet's page, the session picker), edge swipe or not: it shows
  /// how to go back. Off only for a host that draws its own.
  final bool backButton;

  /// In the menu bar app: an agent's page has no clock and no text under
  /// 16 design pixels (the deck is shown at 0.61 there).
  final bool menuBar;

  /// Whether anyone can see the board (a menu bar window that hides): the
  /// critters stop animating while false. Null = always visible.
  final ValueListenable<bool>? visible;

  /// Shown while there are no pairing values (with why saved ones failed);
  /// null = [AgentsPairingCard], the desk panel's setup steps.
  final Widget Function(String? problem)? pairingCard;

  /// False freezes every critter on its first frame (goldens, tests).
  final bool animate;

  @override
  Widget build(BuildContext context) => DeckScope(
    queries: source,
    commands: source,
    child: DeckPage(
      animate: animate,
      openCard: openCard,
      cardHost: cardHost,
      pairingCard: pairingCard,
      visible: visible,
      backButton: backButton,
      menuBar: menuBar,
    ),
  );
}
