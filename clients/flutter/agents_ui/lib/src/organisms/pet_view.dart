import 'package:flutter/widgets.dart';

import '../data/model/agent.dart';
import '../data/model/command_result.dart';
import '../data/model/hat.dart';
import '../data/model/pet.dart';
import '../data/model/state.dart';
import '../atoms/back_button.dart';
import '../atoms/eyebrow.dart';
import '../atoms/fit_name.dart';
import '../atoms/text_arrow.dart';
import '../atoms/critter_sprite.dart';
import '../molecules/level_bar.dart';
import '../atoms/pet_sprite.dart';
import '../atoms/pet_hearts.dart';
import '../molecules/pet_hatcher.dart';
import '../rules/agent_words.dart';
import '../rules/levels.dart';
import '../tokens/deck_hud.dart';
import '../tokens/page_colors.dart';
import '../atoms/pressable.dart';

/// The pet's own page, opened from the pet on its agent's page: the pet
/// big, its name, kind and level, its tiles (strength, what it ate, its
/// hat, when it hatched), what it unlocks next and the whole path it grows
/// along. A ready egg hatches here too.
class PetView extends StatelessWidget {
  const PetView({
    super.key,
    required this.agent,
    required this.state,
    required this.onBack,
    required this.onHatch,
    required this.onProblem,
    this.note,
    this.menuBar = false,
  });

  /// An agent with a pet.
  final Agent agent;
  final AgentsState state;
  final VoidCallback onBack;
  final Future<AgentsResult> Function() onHatch;
  final ValueChanged<String> onProblem;

  /// One line of feedback at the bottom (a hatch that failed).
  final String? note;

  /// In the menu bar (the card at 0.61): no text under 16 design pixels.
  final bool menuBar;

  double _fs(double size) => menuBar && size < 16 ? 16 : size;

  @override
  Widget build(BuildContext context) {
    final a = agent;
    final pet = a.pet!;
    final pose = critterPoseOf(a, inStatus: state.inStatus(a));
    final egg = pet.isEgg;
    // The pet goes by its agent's name for now (its own name stays in the
    // model, not on screen).
    final name = a.title;
    return PetHatcher(
      pet: pet,
      onHatch: onHatch,
      onProblem: onProblem,
      builder: (context, pet, hatch) => Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Pressable(
                key: const Key('pet-back'),
                onTap: onBack,
                builder: (context, pressed) => Container(
                  height: 48,
                  padding: const EdgeInsets.symmetric(horizontal: 14),
                  decoration: BoxDecoration(
                    color: pressed ? DeckHud.ink : null,
                    border: Border.all(
                      color: pressed ? DeckHud.ink : PageColors.rule,
                      width: 2,
                    ),
                  ),
                  child: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      BackChevron(color: pressed ? DeckHud.bg : DeckHud.ink),
                      const SizedBox(width: 8),
                      Text(
                        'BACK',
                        style: DeckHud.rm(
                          16,
                          pressed ? DeckHud.bg : DeckHud.ink,
                          weight: 700,
                          spacing: 1.92,
                        ),
                      ),
                    ],
                  ),
                ),
              ),
              const SizedBox(width: 16),
              Expanded(
                child: Eyebrow(
                  a.title,
                  PageColors.muted,
                  tail: egg ? 'its egg' : 'its pet',
                  tailColor: PageColors.muted,
                ),
              ),
            ],
          ),
          const SizedBox(height: 18),
          SizedBox(
            height: 284,
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                SizedBox(
                  width: 280,
                  height: 284,
                  child: Stack(
                    clipBehavior: Clip.none,
                    children: [
                      Positioned(
                        left: 0,
                        top: 0,
                        width: 280,
                        height: 262,
                        child: GestureDetector(
                          key: const Key('pet-big'),
                          behavior: HitTestBehavior.opaque,
                          onTap: hatch,
                          child: PetSprite(
                            pet: pet,
                            hat: a.hat,
                            pose: pose,
                            mystery: pet.hat == null && pet.level < 5,
                            cell: 10,
                            width: 280,
                            height: 262,
                          ),
                        ),
                      ),
                    ],
                  ),
                ),
                const SizedBox(width: 24),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Transform.translate(
                        offset: const Offset(0, -6),
                        child: FitName(
                          name,
                          key: const Key('pet-name'),
                          color: DeckHud.ink,
                          size: 72,
                          smallest: 40,
                        ),
                      ),
                      Eyebrow(
                        egg
                            ? 'egg · level 0'
                            : '${pet.kind} · level ${pet.level}',
                        PageColors.orange2,
                        key: const Key('pet-kind'),
                      ),
                      const SizedBox(height: 6),
                      Text(
                        egg
                            ? (pet.ready
                                  ? 'its egg, ready to hatch'
                                  : 'its egg')
                            : 'its pet',
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: DeckHud.rm(16, PageColors.muted),
                      ),
                      const Spacer(),
                      _levelBox(pet, hatch),
                    ],
                  ),
                ),
              ],
            ),
          ),
          // The menu bar's bigger text takes some of the gaps.
          SizedBox(height: menuBar ? 12 : 18),
          _petTiles(pet),
          SizedBox(height: menuBar ? 12 : 18),
          ?_petNext(pet),
          const Spacer(),
          _petPath(pet, a.hat),
          if (note != null)
            Text(
              note!,
              key: const Key('agent-note'),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: DeckHud.rm(16, DeckHud.accent),
            ),
        ],
      ),
    );
  }

  /// The level bar with its numbers; for an egg, how far it is to hatching
  /// and, when it is ready, "Hatch it".
  Widget _levelBox(AgentPet pet, VoidCallback? hatch) {
    final egg = pet.isEgg;
    final pct = egg
        ? (pet.nextAt > 0 ? (pet.ate / pet.nextAt).clamp(0.0, 1.0) : 0.0)
        : pet.progress;
    final (_, to) = pet.levelSpan;
    return Container(
      key: const Key('pet-level-box'),
      padding: const EdgeInsets.fromLTRB(16, 14, 16, 14),
      decoration: const BoxDecoration(
        color: DeckHud.panel,
        border: Border(top: BorderSide(color: PageColors.level, width: 3)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            crossAxisAlignment: CrossAxisAlignment.baseline,
            textBaseline: TextBaseline.alphabetic,
            children: [
              Expanded(
                child: egg
                    ? Eyebrow(
                        pet.ready ? 'ready to hatch' : 'until it hatches',
                        PageColors.level,
                      )
                    : Row(
                        children: [
                          Eyebrow('level ${pet.level}', PageColors.level),
                          const Padding(
                            padding: EdgeInsets.symmetric(horizontal: 8),
                            child: TextArrow(color: PageColors.level, size: 16),
                          ),
                          Eyebrow('${pet.level + 1}', PageColors.level),
                        ],
                      ),
              ),
              Text(
                '${(pct * 100).floor()}%',
                style: DeckHud.rm(30, DeckHud.ink, weight: 700),
              ),
            ],
          ),
          const SizedBox(height: 10),
          LevelBar(
            pct,
            width: double.infinity,
            height: 14,
            fill: PageColors.level,
            track: PageColors.track,
          ),
          if (!egg) ...[
            const SizedBox(height: 10),
            DefaultTextStyle.merge(
              style: DeckHud.rm(_fs(15), PageColors.muted),
              child: Row(
                mainAxisAlignment: MainAxisAlignment.spaceBetween,
                children: [
                  Text.rich(
                    TextSpan(
                      children: [
                        TextSpan(
                          text: groupedNumber(pet.ate),
                          style: DeckHud.rm(_fs(15), DeckHud.ink, weight: 700),
                        ),
                        const TextSpan(text: ' now'),
                      ],
                    ),
                  ),
                  Text.rich(
                    TextSpan(
                      children: [
                        TextSpan(
                          text: groupedNumber(to),
                          style: DeckHud.rm(_fs(15), DeckHud.ink, weight: 700),
                        ),
                        TextSpan(text: ' for ${pet.level + 1}'),
                      ],
                    ),
                  ),
                ],
              ),
            ),
          ] else if (hatch != null) ...[
            const SizedBox(height: 14),
            Pressable(
              key: const Key('pet-hatch-it'),
              onTap: hatch,
              builder: (context, pressed) => Container(
                height: 52,
                alignment: Alignment.center,
                color: pressed ? DeckHud.ink : PageColors.level,
                child: Text(
                  'HATCH IT',
                  style: DeckHud.rm(
                    18,
                    PageColors.inkOnOrange,
                    weight: 700,
                    spacing: 2.16,
                  ),
                ),
              ),
            ),
          ],
        ],
      ),
    );
  }

  /// Strength, what it ate, its hat and when it hatched.
  Widget _petTiles(AgentPet pet) {
    final egg = pet.isEgg;
    final hat = pet.hat;
    final hatched = pet.hatchedAt;
    const months = [
      'Jan',
      'Feb',
      'Mar',
      'Apr',
      'May',
      'Jun',
      'Jul',
      'Aug',
      'Sep',
      'Oct',
      'Nov',
      'Dec',
    ];
    Widget tile(
      String key,
      String label,
      Color color,
      String value,
      String sub, [
      Widget? extra,
    ]) => Expanded(
      child: Container(
        key: Key('pet-tile-$key'),
        padding: const EdgeInsets.fromLTRB(14, 12, 14, 12),
        decoration: BoxDecoration(
          color: DeckHud.panel,
          border: Border(top: BorderSide(color: color, width: 3)),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Eyebrow(label, color, size: _fs(14)),
            const SizedBox(height: 6),
            Text(
              value,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: DeckHud.rm(
                18,
                DeckHud.ink,
                weight: 700,
              ).copyWith(height: 1.15),
            ),
            if (extra != null) ...[const SizedBox(height: 6), extra],
            const SizedBox(height: 6),
            Text(
              sub,
              maxLines: 3,
              overflow: TextOverflow.ellipsis,
              style: DeckHud.rm(
                _fs(14),
                PageColors.muted,
              ).copyWith(height: 1.2),
            ),
          ],
        ),
      ),
    );
    return IntrinsicHeight(
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          egg
              ? tile(
                  'strength',
                  'strength',
                  PageColors.strength,
                  'none yet',
                  'they come when it hatches',
                )
              : tile(
                  'strength',
                  'strength',
                  PageColors.strength,
                  '${pet.hearts} of $petMaxHearts',
                  petMoodNames[pet.mood] ?? pet.mood,
                  PetHearts(hearts: pet.hearts, size: 2),
                ),
          const SizedBox(width: 12),
          tile(
            'ate',
            'ate',
            PageColors.ate,
            pet.ate >= 1000000
                ? '${(pet.ate / 1000000).toStringAsFixed(2)}m'
                : groupedNumber(pet.ate),
            'tokens, all time',
          ),
          const SizedBox(width: 12),
          hat == null
              ? tile(
                  'hat',
                  'hat',
                  PageColors.hat,
                  '?',
                  'a surprise: it shows at level 5',
                )
              : tile(
                  'hat',
                  'hat',
                  PageColors.hat,
                  '${hat.color} ${hat.shape}',
                  'rolled at hatching, for good',
                ),
          const SizedBox(width: 12),
          hatched == null
              ? tile(
                  'hatched',
                  'hatched',
                  PageColors.hatched,
                  'not yet',
                  pet.ready
                      ? 'ready now'
                      : 'at ${groupedNumber(pet.nextAt)} tokens',
                )
              : tile(
                  'hatched',
                  'hatched',
                  PageColors.hatched,
                  '${hatched.toLocal().day} ${months[hatched.toLocal().month - 1]} ${hatched.toLocal().year}',
                  'as a baby',
                ),
        ],
      ),
    );
  }

  /// The next stage it unlocks, as a dark shape: what it is and when.
  Widget? _petNext(AgentPet pet) {
    final i = petStages.indexOf(pet.stage);
    if (i < 0 || i + 1 >= petStages.length) return null;
    final next = petStages[i + 1];
    final lv = petStageLevel[next]!;
    final what = next == 'baby'
        ? 'It hatches'
        : '${petStageNames[next]}${next == 'kid'
              ? ': its hat shows'
              : lv >= 20
              ? ': a new glow'
              : ''}';
    final at = next == 'baby' ? pet.nextAt : pet.levelAt(lv);
    final left = at - pet.ate;
    return Row(
      key: const Key('pet-next'),
      children: [
        SizedBox(
          width: 88,
          height: 72,
          child: Stack(
            children: [
              Positioned(
                left: 0,
                top: 0,
                width: 88,
                height: 62,
                child: PetSprite(
                  pet: AgentPet(stage: next),
                  sil: PageColors.silhouette,
                  cell: 3,
                  width: 88,
                  height: 62,
                ),
              ),
            ],
          ),
        ),
        const SizedBox(width: 16),
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Eyebrow(
                'next',
                PageColors.level,
                tail: 'level $lv',
                tailColor: PageColors.level,
              ),
              const SizedBox(height: 4),
              Text(
                what,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: DeckHud.rm(
                  20,
                  DeckHud.ink,
                  weight: 700,
                ).copyWith(height: 1.2),
              ),
              const SizedBox(height: 4),
              Text(
                'at ${groupedNumber(at)} tokens eaten, ${pet.ready || left <= 0 ? 'ready now' : '${groupedNumber(left)} to go'}',
                maxLines: 2,
                overflow: TextOverflow.ellipsis,
                style: DeckHud.rm(
                  _fs(15),
                  PageColors.muted,
                ).copyWith(height: 1.2),
              ),
            ],
          ),
        ),
      ],
    );
  }

  /// The whole path it grows along, egg to legend: the stages it has
  /// reached in their real look (its own hat from kid on, a "?" only on the
  /// stage it is at before the hat shows, the strong, mighty and legend
  /// auras, the stroke), the ones ahead as still dark shapes. The stage it
  /// is at is named in orange.
  Widget _petPath(AgentPet pet, AgentHat? spots) {
    final at = petStages.indexOf(pet.stage);
    return Row(
      key: const Key('pet-path'),
      crossAxisAlignment: CrossAxisAlignment.end,
      children: [
        for (final (i, stage) in petStages.indexed)
          Expanded(
            child: Column(
              key: Key('pet-path-$stage'),
              children: [
                PetSprite(
                  pet: i == at
                      ? pet
                      : AgentPet(
                          stage: stage,
                          level: petStageLevel[stage]!,
                          hat: i >= 2 && i < at ? pet.hat : null,
                        ),
                  hat: spots,
                  mystery: i == at && pet.hat == null && pet.level < 5,
                  // Ahead: only a still dark shape of that form, as the
                  // next unlock's (no hat, glow or "?").
                  sil: i > at ? PageColors.silhouette : null,
                  fit: true,
                  // One scale for every stage (the legend's glow fits at 2).
                  cell: 2,
                  width: 86,
                  // The menu bar's bigger text leaves it less room.
                  height: menuBar ? 44 : 52,
                ),
                const SizedBox(height: 6),
                Text(
                  petStageNames[stage]!.toUpperCase(),
                  maxLines: 1,
                  overflow: TextOverflow.clip,
                  softWrap: false,
                  style: DeckHud.rm(
                    _fs(12),
                    i == at ? PageColors.orange2 : PageColors.muted,
                    weight: 700,
                    spacing: 1.2,
                  ),
                ),
              ],
            ),
          ),
      ],
    );
  }
}
