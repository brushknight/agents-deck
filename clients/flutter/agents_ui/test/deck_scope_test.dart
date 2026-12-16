import 'package:flutter/material.dart';
import 'package:agents_deck_ui/agents_deck_ui.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  testWidgets('AgentsApp gives the deck below it its source as queries and '
      'commands', (tester) async {
    tester.view.physicalSize = const Size(720, 720);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);
    final source = FakeAgentsSource.demo();
    addTearDown(source.dispose);
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(body: AgentsApp(source: source, animate: false)),
      ),
    );
    await tester.pump();

    final inside = tester.element(find.byType(CritterScope));
    final scope = DeckScope.of(inside);
    expect(scope.queries, same(source));
    expect(scope.commands, same(source));
  });

  testWidgets('no DeckScope above: maybeOf is null', (tester) async {
    late BuildContext ctx;
    await tester.pumpWidget(
      Builder(
        builder: (c) {
          ctx = c;
          return const SizedBox();
        },
      ),
    );
    expect(DeckScope.maybeOf(ctx), isNull);
  });
}
