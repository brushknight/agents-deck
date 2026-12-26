import 'package:flutter/widgets.dart';

import '../art/critter_art.dart';
import '../atoms/context_ring_painter.dart';
import '../atoms/critter_sprite.dart';
import '../atoms/hungry_stripes.dart';
import '../atoms/machine_letter.dart';
import '../atoms/pet_sprite.dart';
import '../atoms/pressable.dart';
import '../data/model/agent.dart';
import '../data/model/state.dart';
import '../rules/agent_look.dart';
import '../rules/formats.dart';
import '../rules/machines.dart';
import '../rules/status_words.dart';
import '../tokens/deck_hud.dart';

/// One agent on the board: tool chip, critter, title, status line. With
/// more than one machine, its machine's letter in the top-left corner; while
/// that machine is out of reach, the tile is grey with a dashed edge and
/// says so, keeping the rest of its last known state.
class AgentTile extends StatefulWidget {
  const AgentTile({
    super.key,
    required this.agent,
    required this.state,
    required this.onOpen,
  });

  final Agent agent;
  final AgentsState state;
  final void Function(BuildContext tileContext, GlobalKey tileKey, Agent a)
  onOpen;

  @override
  State<AgentTile> createState() => _AgentTileState();
}

class _AgentTileState extends State<AgentTile> {
  static const _tileDesign = 170.0;
  final _tileKey = GlobalKey();

  @override
  Widget build(BuildContext context) {
    final a = widget.agent;
    final look = AgentLook.of(a);
    final machine = widget.state.machineOf(a);
    // Out of usage: an orange edge, the pet dimmed, until when it is back.
    final out = a.needsYou || look.gone ? null : widget.state.outUntil(a);
    // The subagents' corner moves right of the machine's letter.
    final cornerX = machine == null ? 0.0 : 19.0;
    return Pressable(
      key: _tileKey,
      onTap: () => widget.onOpen(context, _tileKey, a),
      builder: (context, pressed) {
        // Pressed = the deck's ink invert.
        final fill = pressed ? DeckHud.ink : look.fill;
        Color c(Color v) => pressed ? DeckHud.bg : v;
        return RepaintBoundary(
          child: CustomPaint(
            // Over the content so the ring never shifts the layout.
            foregroundPainter: pressed
                ? null
                : look.gone
                ? const _DashedEdgePainter()
                : out != null
                ? const _OutEdgePainter()
                : ContextRingPainter(
                    fraction: a.contextFraction,
                    color: look.ring,
                    track: look.ringTrack,
                  ),
            child: Container(
              color: fill,
              child: Stack(
                children: [
                  if (look.stripes && !pressed)
                    const Positioned.fill(child: HungryStripes()),
                  if (machine != null)
                    Positioned(
                      top: 7,
                      left: 7,
                      child: MachineLetter(
                        key: const Key('agent-tile-machine'),
                        name: machine.name,
                        color: machine.color,
                        off: !machine.reachable,
                      ),
                    ),
                  // The tool's colour, or (with more than one Claude account
                  // set up) the colour of the account it runs in.
                  // None while its machine is out of reach.
                  if (!pressed && !look.gone)
                    Positioned(
                      top: 10,
                      right: 10,
                      child: Semantics(
                        label: a.account == null
                            ? null
                            : '${a.account!.name} account',
                        child: Container(
                          key: a.account == null
                              ? null
                              : const Key('agent-tile-account'),
                          width: 8,
                          height: 8,
                          color: a.account == null || look.gone
                              ? look.chip
                              : hatColor(a.account!.color).$1,
                        ),
                      ),
                    ),
                  // Subagents at work, with pets on: only how many, in the
                  // top-left corner (the pet shows a mini pet in tow when
                  // its agent delegates).
                  if (a.subagents.isNotEmpty && a.pet != null)
                    Positioned(
                      top: 9,
                      left: 10 + cornerX,
                      child: Text(
                        '${a.subagents.length} SUB',
                        key: const Key('agent-tile-subagents'),
                        style: DeckHud.rm(
                          11,
                          c(look.meta),
                          weight: 700,
                          spacing: 1.3,
                        ),
                      ),
                    )
                  // Without pets: a small critter in the top-left corner
                  // (body only), with a count when there are more.
                  else if (a.subagents.isNotEmpty)
                    Positioned(
                      top: 8,
                      left: 9 + cornerX,
                      child: Row(
                        key: const Key('agent-tile-subagents'),
                        crossAxisAlignment: CrossAxisAlignment.end,
                        children: [
                          ClipRect(
                            child: Align(
                              alignment: Alignment.centerLeft,
                              widthFactor: 14 / 18,
                              child: CritterSprite(
                                pose: critterPoseForTool(
                                  a.subagents.first.tool,
                                ),
                                width: 36,
                                body: c(look.body),
                                cut: fill,
                              ),
                            ),
                          ),
                          if (a.subagents.length > 1)
                            Padding(
                              padding: const EdgeInsets.only(left: 3),
                              child: Text(
                                '×${a.subagents.length}',
                                style: DeckHud.mono(
                                  size: 11,
                                  color: c(look.meta),
                                ),
                              ),
                            ),
                        ],
                      ),
                    ),
                  // Laid out on the deck's 170 px cell and scaled to the
                  // real one, so any grid size keeps the same composition.
                  Positioned.fill(
                    child: FittedBox(
                      child: SizedBox.square(
                        dimension: _tileDesign,
                        child: Column(
                          children: [
                            // With Agent pets on, its pet takes the
                            // critter's place: on its baseline (no line
                            // drawn), at the critter's scale, smaller when its glow, hat
                            // or bubble would leave the tile (nothing
                            // does). It does its agent's pose, in its own
                            // colours with its black stroke (on orange
                            // too).
                            if (a.pet case final pet?) ...[
                              const SizedBox(height: 8),
                              Opacity(
                                opacity: out == null && !look.gone ? 1 : 0.55,
                                child: _greyWhen(
                                  look.gone,
                                  PetSprite(
                                    fit: true,
                                    cell: 92 / 18,
                                    height: 96,
                                    pet: pet,
                                    hat: a.hat,
                                    pose: critterPoseOf(
                                      a,
                                      inStatus: widget.state.inStatus(a),
                                    ),
                                    celebrateUntil: DateTime.now().add(
                                      critterCelebration -
                                          widget.state.inStatus(a),
                                    ),
                                    afterCelebrate: a.unseen
                                        ? CritterPose.hungry
                                        : CritterPose.idle,
                                    width: _tileDesign - 12,
                                  ),
                                ),
                              ),
                              const SizedBox(height: 6),
                            ] else ...[
                              const SizedBox(height: 30),
                              _greyWhen(
                                look.gone,
                                CritterSprite(
                                  pose: critterPoseOf(
                                    a,
                                    inStatus: widget.state.inStatus(a),
                                  ),
                                  celebrateUntil: DateTime.now().add(
                                    critterCelebration -
                                        widget.state.inStatus(a),
                                  ),
                                  afterCelebrate: a.unseen
                                      ? CritterPose.hungry
                                      : CritterPose.idle,
                                  species: critterSpeciesFor(a.tool),
                                  hat: a.hat,
                                  centerBody: true,
                                  width: 92,
                                  body: c(look.body),
                                  bubble: look.bubble == null
                                      ? null
                                      : c(look.bubble!),
                                  cut: fill,
                                ),
                              ),
                              const SizedBox(height: 14),
                            ],
                            _line(
                              a.title,
                              DeckHud.mono(size: 16, color: c(look.label)),
                            ),
                            const SizedBox(height: 5),
                            _line(
                              look.gone
                                  ? machineAwayWord
                                  : out != null
                                  ? 'out · ${resetText(out)}'
                                  : agentMetaLine(a, widget.state),
                              DeckHud.mono(
                                size: 12.5,
                                color: c(
                                  out != null ? DeckHud.accent : look.meta,
                                ),
                              ).copyWith(letterSpacing: 0.4),
                            ),
                          ],
                        ),
                      ),
                    ),
                  ),
                ],
              ),
            ),
          ),
        );
      },
    );
  }

  /// Its pet in greys while its machine is out of reach.
  static Widget _greyWhen(bool grey, Widget child) => !grey
      ? child
      : ColorFiltered(
          colorFilter: const ColorFilter.matrix([
            0.2126, 0.7152, 0.0722, 0, 0, //
            0.2126, 0.7152, 0.0722, 0, 0,
            0.2126, 0.7152, 0.0722, 0, 0,
            0, 0, 0, 1, 0,
          ]),
          child: child,
        );

  static Widget _line(String text, TextStyle style) => Padding(
    padding: const EdgeInsets.symmetric(horizontal: 10),
    child: Text(
      text,
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
      textAlign: TextAlign.center,
      style: style,
    ),
  );
}

/// A tile whose machine is out of reach: a 1 px dashed edge, inside it.
class _DashedEdgePainter extends CustomPainter {
  const _DashedEdgePainter();

  static const _dash = 4.0, _gap = 3.0;

  @override
  void paint(Canvas canvas, Size size) {
    final paint = Paint()..color = AgentLook.away.border!;
    void run(Offset from, Offset step, double length, Size piece) {
      for (var t = 0.0; t < length; t += _dash + _gap) {
        final n = (length - t).clamp(0.0, _dash);
        canvas.drawRect(
          (from + step * t) &
              Size(
                piece.width == 0 ? n : piece.width,
                piece.height == 0 ? n : piece.height,
              ),
          paint,
        );
      }
    }

    final w = size.width, h = size.height;
    run(Offset.zero, const Offset(1, 0), w, const Size(0, 1));
    run(Offset(0, h - 1), const Offset(1, 0), w, const Size(0, 1));
    run(Offset.zero, const Offset(0, 1), h, const Size(1, 0));
    run(Offset(w - 1, 0), const Offset(0, 1), h, const Size(1, 0));
  }

  @override
  bool shouldRepaint(_DashedEdgePainter old) => false;
}

/// A tile out of usage: a solid orange edge, inside it.
class _OutEdgePainter extends CustomPainter {
  const _OutEdgePainter();

  @override
  void paint(Canvas canvas, Size size) {
    canvas.drawRect(
      (Offset.zero & size).deflate(1.5),
      Paint()
        ..color = DeckHud.accent
        ..style = PaintingStyle.stroke
        ..strokeWidth = 3,
    );
  }

  @override
  bool shouldRepaint(_OutEdgePainter old) => false;
}
