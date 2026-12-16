import 'package:flutter/widgets.dart';

import '../art/critter_art.dart';
import '../data/model/hat.dart';
import '../data/model/pet.dart';
import '../pet_art.dart';
import 'critter_sprite.dart';

/// One motion step, in [CritterClock] ticks (50 ms): the pose classes are
/// checked every tick, but a pet repaints only when what it shows changes.
const _msPerTick = 50;

/// An agent's pet. In the critter's box by default ([width] wide, height =
/// width × 13/18, at the critter's scale: centred where the critter's body
/// would be); with [cell], standing on the bottom edge of a [width] ×
/// [height] box, centred, at [cell] logical pixels per pet pixel. Either way
/// the cells snap to whole device pixels, and auras, the stroke, bubbles,
/// props and the ice reach past the box. Moves when a [CritterScope] is
/// above it and the platform allows motion.
class PetSprite extends StatefulWidget {
  const PetSprite({
    super.key,
    required this.pet,
    required this.width,
    this.height,
    this.cell,
    this.hat,
    this.pose,
    this.bubble = true,
    this.mystery = false,
    this.sil,
    this.idle = false,
    this.calm = false,
    this.celebrateUntil,
    this.afterCelebrate = CritterPose.idle,
    this.fit = false,
  });

  final AgentPet pet;
  final double width;

  /// Keep all of it inside the [width] × [height] box: at most [cell] per
  /// pet pixel, smaller (whole device pixels) when its glow, hat or bubble
  /// would leave the box, standing on the box's bottom edge.
  final bool fit;

  /// With [cell]: the box's height (the ground line is its bottom edge).
  final double? height;

  /// Logical pixels per pet pixel; null: fit the critter's box.
  final double? cell;

  /// Its agent's hat: only an egg's spots take its colour (the pet wears
  /// its own, [AgentPet.hat]).
  final AgentHat? hat;

  /// The critter's pose for its agent ([critterPoseOf]); null holds still.
  final CritterPose? pose;

  /// False: the pose without its bubble.
  final bool bubble;

  /// A "?" where its hat will show, until it does.
  final bool mystery;

  /// One colour, no aura, stroke or motion: a stage not reached yet.
  final Color? sil;

  /// Without a pose: eyes shut.
  final bool idle;

  /// The "?" holds still.
  final bool calm;

  /// For [CritterPose.celebrate]: when the hop ends and [afterCelebrate]
  /// takes over (checked on every clock tick).
  final DateTime? celebrateUntil;
  final CritterPose afterCelebrate;

  @override
  State<PetSprite> createState() => _PetSpriteState();
}

class _PetSpriteState extends State<PetSprite> {
  final _ms = ValueNotifier<int>(0);
  CritterClock? _clock;
  bool _still = false;
  int _sig = 0;
  CritterPose? _pose;

  @override
  void initState() {
    super.initState();
    _pose = widget.pose;
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _still = MediaQuery.maybeDisableAnimationsOf(context) ?? false;
    final c = CritterScope.of(context);
    if (c != _clock) {
      _clock?.removeListener(_onTick);
      _clock = c?..addListener(_onTick);
    }
    _onTick();
  }

  @override
  void didUpdateWidget(PetSprite old) {
    super.didUpdateWidget(old);
    _pose = widget.pose;
    _onTick();
  }

  PetDraw get _draw => PetDraw(
    pose: _pose,
    bubble: widget.bubble,
    mystery: widget.mystery,
    sil: widget.sil,
    idle: widget.idle,
    calm: widget.calm,
  );

  void _onTick() {
    var pose = widget.pose;
    final until = widget.celebrateUntil;
    if (pose == CritterPose.celebrate &&
        until != null &&
        DateTime.now().isAfter(until)) {
      pose = widget.afterCelebrate;
    }
    if (pose != _pose) {
      _pose = pose;
      if (mounted) setState(() {});
    }
    final ms = (_clock?.value ?? 0) * _msPerTick;
    final sig = petSignature(widget.pet, widget.hat, _draw, ms, _still);
    if (sig != _sig) {
      _sig = sig;
      _ms.value = ms;
    }
  }

  @override
  void dispose() {
    _clock?.removeListener(_onTick);
    _ms.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final draw = _draw;
    final cell = widget.cell;
    return RepaintBoundary(
      child: CustomPaint(
        size: Size(
          widget.width,
          cell == null ? widget.width * 13 / 18 : widget.height ?? widget.width,
        ),
        painter: PetPainter(
          pet: widget.pet,
          hat: widget.hat,
          draw: draw,
          hatch: PetHatchScope.of(context),
          still: _still,
          cell: cell,
          fit: widget.fit,
          ms: _still || !petMoves(widget.pet, widget.hat, draw) ? null : _ms,
        ),
      ),
    );
  }
}

/// Tells the pets under it they are hatching or popping in ([PetHatcher]).
class PetHatchScope extends InheritedWidget {
  const PetHatchScope({super.key, required this.step, required super.child});

  final PetHatchStep? step;

  static PetHatchStep? of(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<PetHatchScope>()?.step;

  @override
  bool updateShouldNotify(PetHatchScope old) => old.step != step;
}
