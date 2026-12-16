import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/widgets.dart';

import '../art/critter_art.dart';
import '../art/hats.dart';
import '../data/model/agent.dart';
import '../data/model/hat.dart';

/// How long the "just finished" hop lasts after a turn ends.
const critterCelebration = Duration(seconds: 6);

/// The pose for [a]: by status, and for a running agent by the tool it is
/// using. [inStatus] is how long it has been in its status (for the hop).
CritterPose critterPoseOf(Agent a, {Duration inStatus = Duration.zero}) {
  switch (a.status) {
    case AgentStatus.running:
      return critterPoseForTool(a.activity?.tool);
    case AgentStatus.idle:
      if (inStatus < critterCelebration) return CritterPose.celebrate;
      return a.unseen ? CritterPose.hungry : CritterPose.idle;
    default:
      return critterPoseFor(a.status);
  }
}

/// The working pose for a tool (thinking when there is none).
CritterPose critterPoseForTool(String? tool) {
  final t = tool?.toLowerCase();
  if (t == null || t.isEmpty) return CritterPose.think;
  return switch (t) {
    'read' || 'grep' || 'glob' || 'ls' => CritterPose.read,
    'edit' || 'write' || 'multiedit' || 'notebookedit' => CritterPose.write,
    'bash' || 'bashoutput' || 'killshell' || 'killbash' => CritterPose.bash,
    'webfetch' || 'websearch' => CritterPose.web,
    'todowrite' => CritterPose.plan,
    'task' || 'agent' => CritterPose.delegate,
    'compact' => CritterPose.compact,
    _ => CritterPose.run,
  };
}

CritterPose critterPoseFor(AgentStatus s) => switch (s) {
  AgentStatus.running => CritterPose.run,
  AgentStatus.waiting => CritterPose.wait,
  AgentStatus.error => CritterPose.error,
  AgentStatus.starting => CritterPose.starting,
  AgentStatus.exited => CritterPose.exited,
  AgentStatus.idle || AgentStatus.unknown => CritterPose.idle,
};

/// One shared, stepped animation clock for every critter on screen: a
/// 50 ms tick counter driven by a plain timer (no vsync ticker, so idle
/// frames cost nothing on the CM4). Sprites derive their own frame from it
/// and repaint only when that frame changes. A frozen clock (goldens,
/// tests) stays at tick 0.
class CritterClock extends ChangeNotifier implements ValueListenable<int> {
  CritterClock({this.animate = true}) {
    running = true;
  }

  static const step = Duration(milliseconds: 50);

  /// False: a frozen clock that never ticks, whatever [running] says.
  final bool animate;

  Timer? _timer;
  int _tick = 0;

  bool get running => _timer != null;

  /// Pause while nobody can see the sprites (e.g. the grid under an open
  /// detail card); the tick count carries on where it stopped.
  set running(bool on) {
    if (!animate || on == running) return;
    if (on) {
      _timer = Timer.periodic(step, (_) {
        _tick++;
        notifyListeners();
      });
    } else {
      _timer?.cancel();
      _timer = null;
    }
  }

  @override
  int get value => _tick;

  @override
  void dispose() {
    _timer?.cancel();
    _timer = null;
    super.dispose();
  }
}

/// Hands the shared [CritterClock] to every sprite below it.
class CritterScope extends InheritedWidget {
  const CritterScope({super.key, required this.clock, required super.child});

  final CritterClock clock;

  static CritterClock? of(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<CritterScope>()?.clock;

  @override
  bool updateShouldNotify(CritterScope old) => clock != old.clock;
}

/// The hat's frame at clock [tick] (-1 = its still version): while working
/// it cycles through its frames at the hat's own pace.
int critterHatFrame(String shape, CritterPose pose, int tick) {
  final art = hatArt[shape];
  if (art == null || !critterPoseWorking(pose)) return -1;
  final ms = tick * CritterClock.step.inMilliseconds;
  return (ms ~/ art.ms) % art.critter.length;
}

/// A critter sprite [width] wide (height = width × 13/18). Cells snap to
/// whole pixels so the edges stay crisp. [cut] is the colour of the eyes
/// (the surface behind the sprite). Animates when a [CritterScope] is
/// above it.
class CritterSprite extends StatefulWidget {
  const CritterSprite({
    super.key,
    required this.pose,
    required this.width,
    required this.body,
    required this.cut,
    this.bubble,
    this.celebrateUntil,
    this.afterCelebrate = CritterPose.idle,
    this.species = CritterSpecies.claude,
    this.centerBody = false,
    this.hat,
    this.showBubble = true,
  });

  /// False: body and hat only, no "…/?/!/z" bubble (pickers, swatches).
  final bool showBubble;

  final CritterSpecies species;

  /// The hat it wears (its working folder's); null = bare-headed.
  final AgentHat? hat;

  /// Centre the body itself (not body + bubble) in [width]; the bubble then
  /// pokes out past the right edge. For sprites centred on a tile.
  final bool centerBody;

  final CritterPose pose;

  /// For [CritterPose.celebrate]: when the hop ends and the critter dozes off
  /// (checked on every clock tick, so it ends without a rebuild from above).
  final DateTime? celebrateUntil;

  /// What a finished critter turns into after the hop (idle, or hungry).
  final CritterPose afterCelebrate;
  final double width;
  final Color body;
  final Color cut;

  /// Colour of the "…/?/!/z" bubble; defaults to [body].
  final Color? bubble;

  @override
  State<CritterSprite> createState() => _CritterSpriteState();
}

class _CritterSpriteState extends State<CritterSprite> {
  final _frame = ValueNotifier<int>(0);

  /// The hat's frame (-1 = still), from the same shared clock.
  final _hatFrame = ValueNotifier<int>(-1);
  CritterClock? _clock;

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    final c = CritterScope.of(context);
    if (c != _clock) {
      _clock?.removeListener(_onTick);
      _clock = c?..addListener(_onTick);
    }
    _onTick();
  }

  @override
  void didUpdateWidget(CritterSprite old) {
    super.didUpdateWidget(old);
    _onTick();
  }

  late CritterPose _pose = widget.pose;

  void _onTick() {
    var pose = widget.pose;
    final until = widget.celebrateUntil;
    if (pose == CritterPose.celebrate &&
        until != null &&
        DateTime.now().isAfter(until)) {
      pose = widget.afterCelebrate;
    }
    if (pose != _pose) {
      if (mounted) setState(() => _pose = pose);
    }
    final tick = _clock?.value ?? 0;
    _frame.value = critterFrame(pose, tick);
    final hat = widget.hat;
    _hatFrame.value = hat == null ? -1 : critterHatFrame(hat.shape, pose, tick);
  }

  @override
  void dispose() {
    _clock?.removeListener(_onTick);
    _frame.dispose();
    _hatFrame.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return RepaintBoundary(
      child: CustomPaint(
        size: Size(widget.width, widget.width * 13 / 18),
        painter: CritterPainter(
          pose: _pose,
          body: widget.body,
          cut: widget.cut,
          bubble: widget.bubble ?? widget.body,
          species: widget.species,
          centerBody: widget.centerBody,
          hat: switch (widget.hat) {
            final h? => (shape: h.shape, color: h.color),
            null => null,
          },
          showBubble: widget.showBubble,
          frame: _frame,
          hatFrame: _hatFrame,
        ),
      ),
    );
  }
}
