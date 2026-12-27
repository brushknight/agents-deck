// Machines on the deck (multi-machine): what a tile shows of its machine
// for every agent in testdata/ui/agents.json that runs on one, against
// testdata/ui/machines.json (the web and the boards check the same file),
// and how the panel draws them: letters only with more than one machine,
// grey dashed tiles for a machine out of reach that stay in "Needs you", the
// machines in the bottom-right corner. Machine names are made up.
import 'dart:convert';
import 'dart:io';

import 'package:agents_deck_ui/agents_deck_ui.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

const _dir = '../../../testdata/ui';

FakeAgentsSource source0() => FakeAgentsSource.twoMachines();

void main() {
  test(
    'what tiles show of their machine matches testdata/ui/machines.json',
    () {
      final fixture =
          jsonDecode(File('$_dir/agents.json').readAsStringSync())
              as Map<String, dynamic>;
      final now = DateTime.parse(
        (fixture['server'] as Map<String, dynamic>)['time'] as String,
      );
      final s = AgentsState.fromJson(fixture, receivedAt: now);
      final want =
          jsonDecode(File('$_dir/machines.json').readAsStringSync())
              as Map<String, dynamic>;
      final agents = <String, Object?>{};
      for (final a in s.agents) {
        final m = s.machineOf(a);
        if (m == null) continue;
        agents[a.id] = {
          'letter': m.letter,
          'color': m.color,
          'away': machineAway(a),
          'tile': machineAway(a) ? machineAwayWord : agentMetaLine(a, s, now),
        };
      }
      expect({
        'away': machineAwayWord,
        'multiMachine': s.multiMachine,
        'agents': agents,
      }, want);
      // Away, it still asks you: in the count and on the "Needs you" screen.
      final away = s.byId('waiting-machine-away')!;
      expect(onNeedsYou(away), isTrue);
    },
  );

  test('the machines, from the agents: by name, away while they say so', () {
    final s = FakeAgentsSource.twoMachines(away: true).snapshot.value.state!;
    expect(s.multiMachine, isTrue);
    expect(
      [for (final m in s.machines) (m.letter, m.color, m.reachable)],
      [('H', 0, false), ('M', 1, true)],
    );
    expect(s.awayMachines, ['home-1']);
    final one = FakeAgentsSource.demo().snapshot.value.state!;
    expect(one.multiMachine, isFalse);
    expect(one.machines, isEmpty);
    expect(one.machineOf(one.agents.first), isNull);
  });

  group('the panel', () {
    Future<void> pump(WidgetTester tester, FakeAgentsSource source) async {
      tester.view.physicalSize = const Size(720, 720);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(body: AgentsApp(source: source, animate: false)),
        ),
      );
      await tester.pump();
    }

    testWidgets('a deck of one machine shows nothing about machines', (
      tester,
    ) async {
      await pump(tester, FakeAgentsSource.demo());
      expect(find.byKey(const Key('agent-tile-machine')), findsNothing);
      expect(find.byKey(const Key('machine-row')), findsNothing);
    });

    testWidgets('two machines: a letter on every tile, both in the corner', (
      tester,
    ) async {
      await pump(tester, source0());
      final n = source0().snapshot.value.state!.agents.length;
      expect(find.byKey(const Key('agent-tile-machine')), findsNWidgets(n));
      expect(find.byKey(const Key('machine-row-home-1')), findsOneWidget);
      expect(find.byKey(const Key('machine-row-mac')), findsOneWidget);
      expect(find.text(machineAwayWord), findsNothing);
      // The corner's letters sit right of the page bars, 14 px from the edge.
      final row = tester.getRect(find.byKey(const Key('machine-row')));
      expect(row.right, closeTo(720 - 14, 0.5));
      expect(
        tester.getTopLeft(find.byKey(const Key('machine-row-home-1'))).dx,
        lessThan(
          tester.getTopLeft(find.byKey(const Key('machine-row-mac'))).dx,
        ),
      );
    });

    testWidgets('a machine out of reach: its tiles say so, Needs you keeps '
        'its waiting agents', (tester) async {
      final source = FakeAgentsSource.twoMachines(away: true);
      final s = source.snapshot.value.state!;
      await pump(tester, source);
      final awayTiles = s.agents.where((a) => !a.reachable && a.slot < 16);
      expect(find.text(machineAwayWord), findsNWidgets(awayTiles.length));
      final asking = s.agents.where((a) => !a.reachable && a.needsYou);
      expect(asking, isNotEmpty, reason: 'the demo has one asking on home-1');
      final back = FakeAgentsSource.twoMachines().snapshot.value.state!;
      expect(NeedsYou.of(s).count, NeedsYou.of(back).count);
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowLeft);
      await tester.pumpAndSettle();
      for (final a in asking) {
        expect(
          find.descendant(
            of: find.byKey(const Key('attention-screen')),
            matching: find.byKey(ValueKey('attention-tile-${a.id}')),
          ),
          findsOneWidget,
        );
      }
    });

    testWidgets('another machine\'s agent: its machine on the card, its '
        'terminal there', (tester) async {
      final source = FakeAgentsSource.twoMachines(away: true);
      await pump(tester, source);
      await tester.tap(find.text('search-index')); // idle, on home-1
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('agent-machine')), findsOneWidget);
      expect(find.text('TERMINAL ON HOME-1'), findsOneWidget);
      expect(
        find.textContaining('${machineAwayWord.toUpperCase()} ·'),
        findsOneWidget,
      );
    });
  });
}
