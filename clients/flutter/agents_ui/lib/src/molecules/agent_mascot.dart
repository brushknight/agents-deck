import 'package:flutter/widgets.dart';

import '../data/model/agent.dart';
import '../data/model/command_result.dart';
import '../data/model/pet.dart';
import '../data/model/state.dart';
import '../rules/agent_look.dart';
import '../art/critter_art.dart';
import '../atoms/critter_sprite.dart';
import '../atoms/pet_sprite.dart';
import 'pet_hatcher.dart';
import '../tokens/deck_hud.dart';
import '../tokens/page_colors.dart';

/// The agent's mascot at the top left of its page, in a 144 x 132 square:
/// its pet when it has one, else its critter.
///
/// The pet stands on its ground line, sits in a dark box when the agent
/// needs you ([boxed]), or is boxed with "tap to hatch" when it is an egg
/// ready to hatch. The critter stands in a square with a dashed edge (dark
/// when [boxed]) and "tap: hat" in its corner. [onTap] opens the pet's page
/// or, for the critter, its hat picker; a ready egg hatches instead.
class AgentMascot extends StatelessWidget {
  const AgentMascot({
    super.key,
    required this.agent,
    required this.state,
    this.orange = false,
    this.boxed = false,
    this.menuBar = false,
    this.onTap,
    this.onHatch,
    this.onProblem,
  });

  final Agent agent;
  final AgentsState state;

  /// On the orange card (a permission).
  final bool orange;
  final bool boxed;

  /// In the menu bar (the card at 0.61): no text under 16 design pixels.
  final bool menuBar;
  final VoidCallback? onTap;
  final Future<AgentsResult> Function()? onHatch;
  final ValueChanged<String>? onProblem;

  @override
  Widget build(BuildContext context) {
    final pet = agent.pet;
    return pet == null ? _critter() : _pet(pet);
  }

  Widget _critter() {
    final a = agent;
    final look = AgentLook.of(a);
    final box = boxed
        ? (orange ? PageColors.inkOnOrange : DeckHud.panel)
        : DeckHud.bg;
    return Semantics(
      button: onTap != null,
      label: onTap == null ? null : 'pick its hat',
      child: GestureDetector(
        key: const Key('agent-hat'),
        behavior: HitTestBehavior.opaque,
        onTap: onTap,
        child: CustomPaint(
          foregroundPainter: _DashedEdge(PageColors.silhouette),
          child: Container(
            width: 144,
            height: 132,
            color: boxed ? box : null,
            child: Stack(
              children: [
                Center(
                  child: CritterSprite(
                    pose: critterPoseOf(a, inStatus: state.inStatus(a)),
                    celebrateUntil: DateTime.now().add(
                      critterCelebration - state.inStatus(a),
                    ),
                    afterCelebrate: a.unseen
                        ? CritterPose.hungry
                        : CritterPose.idle,
                    species: critterSpeciesFor(a.tool),
                    hat: a.hat,
                    width: 104,
                    // Waiting: orange, as the pet's "?" would call you.
                    body: a.status == AgentStatus.waiting
                        ? DeckHud.accent
                        : look.body,
                    bubble: look.bubble,
                    cut: box,
                  ),
                ),
                if (onTap != null)
                  Positioned(
                    right: 6,
                    bottom: 4,
                    child: Text(
                      'TAP: HAT',
                      style: DeckHud.rm(
                        menuBar ? 16 : 11,
                        orange ? DeckHud.accent : PageColors.muted,
                        weight: 700,
                        spacing: 1.1,
                      ),
                    ),
                  ),
              ],
            ),
          ),
        ),
      ),
    );
  }

  Widget _pet(AgentPet pet) {
    final a = agent;
    final pose = critterPoseOf(a, inStatus: state.inStatus(a));
    final until = DateTime.now().add(critterCelebration - state.inStatus(a));
    final after = a.unseen ? CritterPose.hungry : CritterPose.idle;
    return PetHatcher(
      pet: pet,
      onHatch: onHatch ?? () async => AgentsResult.ok,
      onProblem: onProblem,
      builder: (context, pet, hatch) {
        if (hatch != null) {
          return GestureDetector(
            key: const Key('pet-hatch'),
            behavior: HitTestBehavior.opaque,
            onTap: hatch,
            child: Container(
              width: 144,
              height: 132,
              color: DeckHud.panel,
              foregroundDecoration: BoxDecoration(
                border: Border.all(color: PageColors.level, width: 3),
              ),
              child: Stack(
                clipBehavior: Clip.none,
                children: [
                  Positioned(
                    left: 0,
                    top: 0,
                    width: 144,
                    height: 100,
                    child: PetSprite(
                      pet: pet,
                      hat: a.hat,
                      pose: pose,
                      // No bubble: the bar under it says what to do.
                      bubble: false,
                      cell: 5,
                      width: 144,
                      height: 100,
                      celebrateUntil: until,
                      afterCelebrate: after,
                    ),
                  ),
                  Positioned(
                    left: 0,
                    right: 0,
                    bottom: 0,
                    height: 26,
                    child: ColoredBox(
                      color: PageColors.level,
                      child: Center(
                        child: Text(
                          'TAP TO HATCH',
                          style: DeckHud.rm(
                            menuBar ? 16 : 13,
                            PageColors.inkOnOrange,
                            weight: 700,
                            spacing: 1.56,
                          ),
                        ),
                      ),
                    ),
                  ),
                ],
              ),
            ),
          );
        }
        if (boxed) {
          // Needs you: the pet in its own colours on a dark box, its "?"
          // white and still (the orange already calls you).
          return GestureDetector(
            key: const Key('agent-pet'),
            behavior: HitTestBehavior.opaque,
            onTap: onTap,
            child: Container(
              width: 144,
              height: 132,
              // On the orange card a near-black box; on the dark one a
              // step lighter, so it still reads as a box.
              color: orange ? PageColors.inkOnOrange : DeckHud.panel,
              child: PetSprite(
                pet: pet,
                hat: a.hat,
                pose: pose,
                calm: true,
                cell: 6,
                width: 144,
                height: 118,
              ),
            ),
          );
        }
        return GestureDetector(
          key: const Key('agent-pet'),
          behavior: HitTestBehavior.opaque,
          onTap: onTap,
          child: SizedBox(
            width: 150,
            height: 128,
            child: Stack(
              clipBehavior: Clip.none,
              children: [
                Positioned(
                  left: 0,
                  top: 0,
                  width: 132,
                  height: 122,
                  child: PetSprite(
                    pet: pet,
                    hat: a.hat,
                    pose: pose,
                    cell: 6,
                    width: 132,
                    height: 122,
                    celebrateUntil: until,
                    afterCelebrate: after,
                  ),
                ),
              ],
            ),
          ),
        );
      },
    );
  }
}

/// A 1 px dashed edge just inside the box (3 px on, 3 px off).
class _DashedEdge extends CustomPainter {
  _DashedEdge(this.color);

  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    final paint = Paint()..color = color;
    const dash = 3.0, step = 6.0;
    for (var x = 0.0; x < size.width; x += step) {
      final w = (size.width - x).clamp(0.0, dash);
      canvas.drawRect(Rect.fromLTWH(x, 0, w, 1), paint);
      canvas.drawRect(Rect.fromLTWH(x, size.height - 1, w, 1), paint);
    }
    for (var y = 0.0; y < size.height; y += step) {
      final h = (size.height - y).clamp(0.0, dash);
      canvas.drawRect(Rect.fromLTWH(0, y, 1, h), paint);
      canvas.drawRect(Rect.fromLTWH(size.width - 1, y, 1, h), paint);
    }
  }

  @override
  bool shouldRepaint(_DashedEdge old) => old.color != color;
}

/// The usage corner's critter, in the colour of the account in use.
class CritterIcon extends StatelessWidget {
  const CritterIcon({super.key, required this.size, required this.color});

  final Size size;
  final Color color;

  @override
  Widget build(BuildContext context) =>
      CustomPaint(size: size, painter: _CritterIcon(color));
}

/// The corner's critter: 7 × 4 pixels, as on the boards.
class _CritterIcon extends CustomPainter {
  const _CritterIcon(this.color);

  final Color color;

  static const _rows = ['.xxxxx.', 'xx.x.xx', 'xxxxxxx', '.x.x.x.'];

  @override
  void paint(Canvas canvas, Size size) {
    final px = size.width / 7, py = size.height / 4;
    final paint = Paint()
      ..color = color
      ..isAntiAlias = false;
    for (var y = 0; y < 4; y++) {
      for (var x = 0; x < 7; x++) {
        if (_rows[y][x] == 'x') {
          canvas.drawRect(Rect.fromLTWH(x * px, y * py, px, py), paint);
        }
      }
    }
  }

  @override
  bool shouldRepaint(_CritterIcon old) => old.color != color;
}
