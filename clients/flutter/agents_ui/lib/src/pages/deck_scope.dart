import 'package:flutter/widgets.dart';

import '../data/deck_commands.dart';
import '../data/deck_queries.dart';

/// Gives the pages under it the deck's queries and commands
/// (docs/frontend.md): a page reads [queries] and passes [commands] down to
/// its organisms. [AgentsApp] puts one above the deck, both from its source.
///
/// It lives with the pages, not in `data/`: it is a widget, and the data
/// layer draws nothing.
class DeckScope extends InheritedWidget {
  const DeckScope({
    super.key,
    required this.queries,
    required this.commands,
    required super.child,
  });

  final DeckQueries queries;
  final DeckCommands commands;

  /// The nearest scope above [context]; asserts there is one.
  static DeckScope of(BuildContext context) {
    final scope = maybeOf(context);
    assert(scope != null, 'no DeckScope above this widget');
    return scope!;
  }

  /// The nearest scope above [context], or null.
  static DeckScope? maybeOf(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<DeckScope>();

  @override
  bool updateShouldNotify(DeckScope old) =>
      queries != old.queries || commands != old.commands;
}
