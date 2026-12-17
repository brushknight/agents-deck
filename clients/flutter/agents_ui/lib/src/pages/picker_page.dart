import 'package:flutter/widgets.dart';

import '../organisms/live_picker.dart';
import 'deck_scope.dart';

/// "add a session", opened from a free cell of the deck: reads the deck
/// from [DeckScope] and hands the picker the list of sessions and the
/// command that adds one at [slot].
class PickerPage extends StatelessWidget {
  const PickerPage({
    super.key,
    required this.slot,
    required this.onClose,
    this.showBack = false,
  });

  final int slot;
  final VoidCallback onClose;

  /// A back button, for hosts without an edge swipe.
  final bool showBack;

  @override
  Widget build(BuildContext context) {
    final deck = DeckScope.of(context);
    return LivePicker.parts(
      sessions: deck.queries.liveSessions,
      add: deck.commands.addLive,
      slot: slot,
      onClose: onClose,
      showBack: showBack,
    );
  }
}
