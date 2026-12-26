import 'package:flutter/widgets.dart';

import '../data/model/agent.dart';
import '../data/model/hat.dart';
import '../data/model/state.dart';
import '../rules/formats.dart';
import '../atoms/agent_button.dart';
import '../atoms/back_button.dart';
import '../atoms/eyebrow.dart';
import '../atoms/fit_name.dart';
import '../atoms/status_pill.dart';
import '../art/critter_art.dart';
import '../atoms/critter_sprite.dart';
import '../molecules/agent_mascot.dart';
import '../tokens/deck_hud.dart';
import '../tokens/page_colors.dart';
import '../atoms/pressable.dart';

/// Sets the hat of an agent's working folder: every agent working there
/// wears it. Opened from the critter on the agent's page (an agent with a
/// pet wears the pet's own). Every shape in the current colour, the
/// colours, "automatic" (the folder's own pick) and "done".
class HatPicker extends StatelessWidget {
  const HatPicker({
    super.key,
    required this.agent,
    required this.state,
    required this.onSetHat,
    required this.onDone,
    this.onBack,
    this.note,
    this.menuBar = false,
  });

  final Agent agent;
  final AgentsState state;

  /// Sets the hat: a shape and colour, or back to automatic.
  final void Function({String? shape, String? color, bool auto}) onSetHat;
  final VoidCallback onDone;

  /// A back button that closes the card (hosts without an edge swipe).
  final VoidCallback? onBack;

  /// One line of feedback (a hat that could not be set).
  final String? note;

  /// In the menu bar (the card at 0.61): no text under 16 design pixels.
  final bool menuBar;

  double _fs(double size) => menuBar && size < 16 ? 16 : size;

  @override
  Widget build(BuildContext context) {
    final a = agent;
    final hat = a.hat ?? autoHatFor(a.cwd);
    return Column(
      key: const Key('hat-picker'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        ConstrainedBox(
          constraints: const BoxConstraints(minHeight: 132),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              AgentMascot(agent: a, state: state, boxed: true),
              const SizedBox(width: 22),
              Expanded(
                child: Padding(
                  padding: const EdgeInsets.only(top: 2),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      StatusPill(
                        'hat',
                        fill: DeckHud.ink,
                        ink: DeckHud.bg,
                        size: _fs(15),
                      ),
                      const SizedBox(height: 6),
                      FitName(
                        a.title,
                        color: DeckHud.ink,
                        size: 56,
                        smallest: 34,
                      ),
                      const SizedBox(height: 6),
                      Text(
                        'for ${tildePath(a.cwd)} · every agent there wears it'
                        '${a.hat?.auto ?? true ? ' · now automatic' : ''}',
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: DeckHud.rm(18, PageColors.muted),
                      ),
                    ],
                  ),
                ),
              ),
            ],
          ),
        ),
        const SizedBox(height: 18),
        Eyebrow('shape', PageColors.muted),
        const SizedBox(height: 10),
        for (final (i, row) in _rows(hatShapes, 7).indexed) ...[
          if (i > 0) const SizedBox(height: 8),
          Row(
            children: [
              for (var j = 0; j < 7; j++) ...[
                if (j > 0) const SizedBox(width: 8),
                Expanded(
                  child: j < row.length
                      ? _shape(a, row[j], hat)
                      : const SizedBox.shrink(),
                ),
              ],
            ],
          ),
        ],
        const SizedBox(height: 18),
        Eyebrow('colour', PageColors.muted),
        const SizedBox(height: 10),
        Row(
          children: [
            for (final (i, color) in hatColors.indexed) ...[
              if (i > 0) const SizedBox(width: 12),
              _colour(color, hat),
            ],
          ],
        ),
        const Spacer(),
        if (note != null) ...[
          Text(
            note!,
            key: const Key('agent-note'),
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: DeckHud.rm(16, DeckHud.accent),
          ),
          const SizedBox(height: 12),
        ],
        Row(
          children: [
            if (onBack != null) ...[
              CardBackButton(
                onTap: onBack!,
                ink: DeckHud.ink,
                outline: PageColors.rule,
                pressedFill: DeckHud.ink,
                pressedInk: DeckHud.bg,
                square: true,
                size: 64,
              ),
              const SizedBox(width: 14),
            ],
            SizedBox(
              width: 200,
              child: AgentButton(
                key: const Key('hat-auto'),
                label: 'automatic',
                onTap: hat.auto ? null : () => onSetHat(auto: true),
                fill: PageColors.clear,
                ink: hat.auto ? DeckHud.dim : DeckHud.ink,
                outline: PageColors.rule,
                pressedFill: DeckHud.ink,
                pressedInk: DeckHud.bg,
                square: true,
                height: 64,
                fontSize: 18,
              ),
            ),
            const SizedBox(width: 14),
            Expanded(
              child: AgentButton(
                key: const Key('hat-done'),
                label: 'done',
                onTap: onDone,
                fill: DeckHud.ink,
                ink: DeckHud.bg,
                outline: DeckHud.ink,
                pressedFill: DeckHud.accent,
                pressedInk: DeckHud.bg,
                square: true,
                height: 64,
                fontSize: 18,
              ),
            ),
          ],
        ),
      ],
    );
  }

  static List<List<T>> _rows<T>(List<T> all, int n) => [
    for (var i = 0; i < all.length; i += n)
      all.sublist(i, (i + n).clamp(0, all.length)),
  ];

  /// A shape in the current colour; the one it wears is outlined.
  Widget _shape(Agent a, String shape, AgentHat hat) => Pressable(
    key: Key('hat-shape-$shape'),
    onTap: () => onSetHat(shape: shape, color: hat.color),
    builder: (context, pressed) => Container(
      height: 72,
      decoration: BoxDecoration(
        color: pressed ? DeckHud.ink : DeckHud.panel,
        border: Border.all(
          color: shape == hat.shape && !hat.auto
              ? DeckHud.accent
              : (pressed ? DeckHud.ink : DeckHud.panel),
          width: 2,
        ),
      ),
      alignment: Alignment.center,
      child: CritterSprite(
        pose: CritterPose.wait,
        species: critterSpeciesFor(a.tool),
        hat: AgentHat(shape: shape, color: hat.color),
        showBubble: false,
        centerBody: true,
        width: 54,
        body: pressed ? DeckHud.bg : DeckHud.dim,
        cut: pressed ? DeckHud.ink : DeckHud.panel,
      ),
    ),
  );

  /// A colour swatch; the one it wears has a ring round it.
  Widget _colour(String color, AgentHat hat) => Pressable(
    key: Key('hat-color-$color'),
    onTap: () => onSetHat(shape: hat.shape, color: color),
    builder: (context, pressed) => SizedBox(
      width: 56,
      height: 40,
      child: Stack(
        clipBehavior: Clip.none,
        children: [
          Positioned.fill(child: ColoredBox(color: hatColor(color).$1)),
          if (color == hat.color && !hat.auto || pressed)
            Positioned(
              left: -6,
              top: -6,
              right: -6,
              bottom: -6,
              child: DecoratedBox(
                decoration: BoxDecoration(
                  border: Border.all(color: DeckHud.ink, width: 3),
                ),
              ),
            ),
        ],
      ),
    ),
  );
}
