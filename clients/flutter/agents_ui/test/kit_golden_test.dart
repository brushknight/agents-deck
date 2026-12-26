import 'package:agents_deck_ui/agents_deck_ui.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:agents_deck_ui/src/atoms/eyebrow.dart';
import 'package:agents_deck_ui/src/atoms/fit_name.dart';
import 'package:agents_deck_ui/src/atoms/segment_bar.dart';
import 'package:agents_deck_ui/src/atoms/status_pill.dart';
import 'package:agents_deck_ui/src/molecules/agent_mascot.dart';
import 'package:agents_deck_ui/src/molecules/answer_option.dart';
import 'package:agents_deck_ui/src/molecules/level_bar.dart';
import 'package:agents_deck_ui/src/rules/press_flash.dart';
import 'package:agents_deck_ui/src/tokens/page_colors.dart';

import 'pets_page_test.dart' show petsPageState;

/// The kit: every reusable widget of the package drawn once, on its own, so a
/// refactor that moves one shows up here even when no screen golden happens
/// to cover the case. Screens (AgentsApp, AgentDetail, AttentionScreen, the
/// pickers) have their own goldens.
///   flutter test --update-goldens test/kit_golden_test.dart
void main() {
  setUpAll(() => debugAgentsSetupHostname = 'panel');

  testWidgets('the kit', (tester) async {
    final state = AgentsState.fromJson(
      FakeAgentsSource.withLimits(petsPageState(), 'near', now: deckNow()),
    );
    final byTitle = {for (final a in state.agents) a.title: a};
    final working = byTitle['checkout-api']!;
    final asking = byTitle['auth-flow']!;
    final hungry = byTitle['search-index']!;
    final egg = byTitle['api-tests']!;
    final work = state.limits.firstWhere((l) => l.name == 'work');
    final noPets = FakeAgentsSource.demo().snapshot.value.state!;

    Widget item(String name, double width, double height, Widget child) =>
        SizedBox(
          width: width,
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(name, style: DeckHud.mono(size: 11, color: DeckHud.dim)),
              const SizedBox(height: 6),
              SizedBox(width: width, height: height, child: child),
            ],
          ),
        );

    Widget tile(Agent a) => item(
      'AgentTile · ${a.status.name}',
      150,
      150,
      AgentTile(agent: a, state: state, onOpen: (_, _, _) {}),
    );

    tester.view.physicalSize = const Size(720, 2080);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      MaterialApp(
        debugShowCheckedModeBanner: false,
        theme: ThemeData.dark().copyWith(scaffoldBackgroundColor: DeckHud.bg),
        home: Scaffold(
          body: CritterScope(
            clock: CritterClock(animate: false),
            child: Padding(
              padding: const EdgeInsets.all(20),
              child: Wrap(
                key: const Key('kit'),
                spacing: 20,
                runSpacing: 18,
                children: [
                  tile(working),
                  tile(asking),
                  tile(hungry),
                  tile(egg),
                  item('AgentsEmptyTile', 120, 120, const AgentsEmptyTile()),
                  item(
                    'HungryStripes',
                    120,
                    120,
                    const ColoredBox(
                      color: DeckHud.panel,
                      child: HungryStripes(),
                    ),
                  ),
                  item(
                    'ContextRingPainter',
                    120,
                    120,
                    CustomPaint(
                      painter: ContextRingPainter(
                        fraction: 0.41,
                        color: DeckHud.accent,
                        track: agentsRingTrack,
                      ),
                    ),
                  ),
                  item(
                    'DeckGrid',
                    250,
                    120,
                    DeckGrid(
                      cells: [
                        for (var i = 0; i < 16; i++) const AgentsEmptyTile(),
                      ],
                      square: false,
                    ),
                  ),
                  item(
                    'CritterSprite',
                    320,
                    50,
                    Row(
                      children: [
                        for (final (species, pose) in [
                          (CritterSpecies.claude, CritterPose.run),
                          (CritterSpecies.claude, CritterPose.think),
                          (CritterSpecies.codex, CritterPose.read),
                          (CritterSpecies.codex, CritterPose.idle),
                        ])
                          Padding(
                            padding: const EdgeInsets.only(right: 16),
                            child: CritterSprite(
                              pose: pose,
                              species: species,
                              width: 60,
                              body: DeckHud.accent,
                              cut: DeckHud.bg,
                            ),
                          ),
                      ],
                    ),
                  ),
                  item(
                    'PetSprite',
                    320,
                    70,
                    Row(
                      children: [
                        for (final a in [working, asking, hungry, egg])
                          Padding(
                            padding: const EdgeInsets.only(right: 16),
                            child: PetSprite(
                              pet: a.pet!,
                              width: 60,
                              hat: a.hat,
                            ),
                          ),
                      ],
                    ),
                  ),
                  item('PetHearts', 160, 24, PetHearts(hearts: 3)),
                  item(
                    'PetHearts · on orange',
                    160,
                    24,
                    const ColoredBox(
                      color: DeckHud.accent,
                      child: Align(
                        alignment: Alignment.centerLeft,
                        child: PetHearts(hearts: 2, onOrange: true),
                      ),
                    ),
                  ),
                  item(
                    'TickBar',
                    320,
                    14,
                    const TickBar(value: 0.41, color: DeckHud.accent),
                  ),
                  item(
                    'AgentButton',
                    200,
                    56,
                    AgentButton(
                      label: 'interrupt',
                      onTap: () {},
                      fill: DeckHud.bg,
                      ink: DeckHud.ink,
                      outline: DeckHud.dim,
                      pressedFill: DeckHud.ink,
                      pressedInk: DeckHud.bg,
                      height: 56,
                    ),
                  ),
                  item(
                    'AgentButton · square',
                    260,
                    56,
                    AgentButton(
                      label: 'open in terminal',
                      onTap: () {},
                      fill: DeckHud.ink,
                      ink: DeckHud.bg,
                      outline: DeckHud.ink,
                      pressedFill: DeckHud.bg,
                      pressedInk: DeckHud.ink,
                      height: 56,
                      fontSize: 16,
                      square: true,
                    ),
                  ),
                  item(
                    'CardBackButton',
                    110,
                    56,
                    Align(
                      alignment: Alignment.centerLeft,
                      child: CardBackButton(
                        onTap: () {},
                        ink: DeckHud.ink,
                        outline: DeckHud.dim,
                        pressedFill: DeckHud.ink,
                        pressedInk: DeckHud.bg,
                        size: 56,
                      ),
                    ),
                  ),
                  item('HudClock', 100, 24, const HudClock(size: 22)),
                  item('UsageCorner', 200, 20, UsageCorner(state: state)),
                  item(
                    'UsageContextRow',
                    660,
                    20,
                    UsageContextRow(limits: work, context: '41%'),
                  ),
                  item(
                    'UsageOutLine',
                    660,
                    20,
                    UsageOutLine(
                      until: deckNow().add(const Duration(hours: 43)),
                      moveTo: 'personal',
                    ),
                  ),
                  item(
                    'SubagentRows',
                    420,
                    64,
                    SubagentRows(subagents: working.subagents),
                  ),
                  item(
                    'StatusPill',
                    360,
                    30,
                    const Row(
                      children: [
                        StatusPill(
                          'working · 38m',
                          fill: DeckHud.ink,
                          ink: DeckHud.bg,
                        ),
                        SizedBox(width: 12),
                        StatusPill(
                          'idle · 1h',
                          fill: PageColors.clear,
                          ink: PageColors.muted,
                          outline: PageColors.rule,
                        ),
                      ],
                    ),
                  ),
                  item(
                    'Eyebrow',
                    300,
                    22,
                    const Eyebrow('doing now', PageColors.muted, tail: 'bash'),
                  ),
                  item('SegmentBar', 320, 13, const SegmentBar(0.41)),
                  item('SegmentBar · hot', 320, 13, const SegmentBar(0.9)),
                  item(
                    'LevelBar',
                    150,
                    6,
                    const LevelBar(
                      0.62,
                      width: 150,
                      height: 6,
                      fill: PageColors.level,
                      track: PageColors.track,
                    ),
                  ),
                  item(
                    'FitName',
                    300,
                    60,
                    const FitName(
                      'checkout-api',
                      color: DeckHud.ink,
                      size: 56,
                      smallest: 34,
                    ),
                  ),
                  item(
                    'AgentMascot · critter',
                    144,
                    132,
                    AgentMascot(
                      agent: noPets.agents.first,
                      state: noPets,
                      onTap: () {},
                    ),
                  ),
                  item(
                    'AgentMascot · pet, boxed',
                    144,
                    132,
                    AgentMascot(agent: asking, state: state, boxed: true),
                  ),
                  item(
                    'AnswerOption · permission',
                    320,
                    64,
                    ColoredBox(
                      color: DeckHud.accent,
                      child: AnswerOption.permission(
                        option: const AgentOption(
                          key: '1',
                          label: 'yes',
                          primary: true,
                        ),
                        flash: const FlashState(),
                        busy: false,
                        closing: false,
                        onTap: () {},
                      ),
                    ),
                  ),
                  item(
                    'AnswerOption · question',
                    320,
                    74,
                    AnswerOption.question(
                      option: const AgentOption(
                        key: '2',
                        label: 'plain SVG: no new dependency',
                      ),
                      selected: false,
                      busy: false,
                      onTap: () {},
                    ),
                  ),
                  item(
                    'AgentsPairingCard',
                    680,
                    480,
                    const AgentsPairingCard(),
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
    await tester.pump();
    await expectLater(
      find.byType(Scaffold),
      matchesGoldenFile('goldens/kit.png'),
    );
    expect(tester.takeException(), isNull);
  });
}
