import 'dart:math' as math;

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import 'theme.dart';
import 'widgets.dart';
import 'agent_detail.dart';
import 'agents_client.dart';
import 'agents_model.dart';
import 'agents_style.dart';
import 'attention.dart';
import 'attention_screen.dart';
import 'critter.dart';
import 'live_picker.dart';
import 'machines.dart';
import 'pet_art.dart';
import 'usage_limits.dart';

/// Agents app: a Stream-Deck-style board of the Mac's coding agents
/// (`agentctl serve`). Chrome-less 4×4 grid, one tile per agent by slot,
/// each tile morphing into that agent's card. The host decides how cards
/// open ([openCard] + [cardHost]); by default the built-in [CardMorph].
///
/// Tiles sit at their slot, so the board can have gaps: arrange it freely.
/// Pages hold 16 slots each (page = slot ~/ 16), with bars underneath.
///
/// One step to the left of the first page is the "Needs you" screen
/// ([AttentionScreen]): only the agents that need you, each in the spot the
/// service gave it ([NeedsYou]). The deck always opens on its first
/// page; swipe right, scroll, press the left arrow or tap the mark at the
/// far left of the bars to get there.
class AgentsApp extends StatefulWidget {
  const AgentsApp({
    super.key,
    required this.source,
    this.animate = true,
    this.openCard,
    this.cardHost,
    this.pairingCard,
    this.visible,
    this.backButton = true,
    this.menuBar = false,
  }) : assert(
         (openCard == null) == (cardHost == null),
         'openCard and cardHost come together',
       );

  final AgentsSource source;

  /// Opens an agent's card from its tile; null = [CardMorph.open].
  final AgentCardOpener? openCard;

  /// Wraps the board so [openCard] can find its host; null = [CardMorph].
  final Widget Function(Widget board)? cardHost;

  /// A back button on every screen that isn't the deck (an agent's page, a
  /// prompt, the pet's page, the session picker), edge swipe or not: it shows
  /// how to go back. Off only for a host that draws its own.
  final bool backButton;

  /// In the menu bar app: an agent's page has no clock and no text under
  /// 16 design pixels (the deck is shown at 0.61 there).
  final bool menuBar;

  /// Whether anyone can see the board (a menu bar window that hides): the
  /// critters stop animating while false. Null = always visible.
  final ValueListenable<bool>? visible;

  /// Shown while there are no pairing values (with why saved ones failed);
  /// null = [AgentsPairingCard], the desk panel's setup steps.
  final Widget Function(String? problem)? pairingCard;

  /// False freezes every critter on its first frame (goldens, tests).
  final bool animate;

  @override
  State<AgentsApp> createState() => _AgentsAppState();
}

class _AgentsAppState extends State<AgentsApp> {
  late final _gridClock = CritterClock(animate: widget.animate);
  late final _cardClock = CritterClock(animate: widget.animate)
    ..running = false;

  /// The view shown: 0 = "Needs you", 1 + n = page n. Opens on page 0.
  int _view = 1;
  final _pager = PageController(initialPage: 1);

  static const _cells = DeckGrid.columns * DeckGrid.rows;

  @override
  void dispose() {
    widget.visible?.removeListener(_syncClocks);
    _pager.dispose();
    _gridClock.dispose();
    _cardClock.dispose();
    super.dispose();
  }

  bool _cardShown = false;

  // The magic trick (docs/features.md), when the deck made this screen its
  // giver: when the receiver takes the agents this screen shows, their tiles
  // fly off to its leave corner together; given back, they fly in from its
  // arrive corner. It tells the deck which agents it shows (the open page).
  Map<String, Agent> _seen = const {};
  List<Agent> _leaving = const [];
  Set<String> _arriving = const {};
  int _flight = 0; // a new number per flight, so the tiles start again
  bool _wasTaken = false;
  String _leaveCorner = 'bottom-left', _arriveCorner = 'top-left';

  void _watchFlights(AgentsState state) {
    final now = {for (final a in state.agents) a.id: a};
    final m = state.magic;
    final taken = m != null && m.giver && m.taken;
    if (m != null && m.giver) {
      _leaveCorner = m.leave;
      _arriveCorner = m.arrive;
    }
    if (taken && !_wasTaken) {
      _leaving = [
        for (final e in _seen.entries)
          if (!now.containsKey(e.key)) e.value,
      ];
      _arriving = const {};
      _flight++;
    } else if (!taken && _wasTaken) {
      _arriving = {
        for (final id in now.keys)
          if (!_seen.containsKey(id)) id,
      };
      _leaving = const [];
      _flight++;
    }
    _wasTaken = taken;
    _seen = now;
  }

  // What this screen shows, for the deck (the giver only): on a change and
  // every 5 s.
  String _viewSent = '';
  DateTime _viewAt = DateTime.fromMillisecondsSinceEpoch(0);

  void _reportView(AgentsState state) {
    final m = state.magic;
    if (m == null || !m.giver || m.taken || _view < 1) return;
    final start = (_view - 1) * _cells;
    final ids = [
      for (final a in state.agents)
        if (a.slot >= start && a.slot < start + _cells) a.id,
    ];
    final key = ids.join(',');
    final now = DateTime.now();
    if (ids.isEmpty ||
        (key == _viewSent && now.difference(_viewAt).inSeconds < 5)) {
      return;
    }
    _viewSent = key;
    _viewAt = now;
    widget.source.magicView(ids);
  }

  @override
  void initState() {
    super.initState();
    widget.visible?.addListener(_syncClocks);
    _syncClocks();
  }

  @override
  void didUpdateWidget(AgentsApp old) {
    super.didUpdateWidget(old);
    if (old.visible != widget.visible) {
      old.visible?.removeListener(_syncClocks);
      widget.visible?.addListener(_syncClocks);
      _syncClocks();
    }
  }

  /// The card covers the grid: only one set of critters runs at a time, and
  /// none while the board is hidden.
  void _cardVisible(bool shown) {
    _cardShown = shown;
    _syncClocks();
  }

  void _syncClocks() {
    final seen = widget.visible?.value ?? true;
    _gridClock.running = seen && !_cardShown;
    _cardClock.running = seen && _cardShown;
  }

  void _open(BuildContext tileContext, GlobalKey tileKey, Agent a) {
    final p = a.status == AgentStatus.waiting ? a.waiting : null;
    (widget.openCard ?? CardMorph.open)(
      tileContext,
      tileKey,
      id: 'agent/${a.id}',
      // The flight's colour = the card it lands as.
      fill: p?.kind == PromptKind.permission ? DeckHud.accent : DeckHud.bg,
      builder: (close) => agentsOwnText(
        CritterScope(
          clock: _cardClock,
          child: AgentDetail(
            source: widget.source,
            agentId: a.id,
            onClose: close,
            onVisible: _cardVisible,
            showBack: widget.backButton,
            menuBar: widget.menuBar,
          ),
        ),
      ),
    );
  }

  /// A free cell opens "add a session" (hand-started Claude sessions); the
  /// one you pick lands in that cell.
  void _openPicker(BuildContext cellContext, GlobalKey cellKey, int slot) {
    (widget.openCard ?? CardMorph.open)(
      cellContext,
      cellKey,
      id: 'add/$slot',
      fill: DeckHud.bg,
      builder: (close) => agentsOwnText(
        LivePicker(
          source: widget.source,
          slot: slot,
          onClose: close,
          showBack: widget.backButton,
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    return CritterScope(
      clock: _gridClock,
      child: (widget.cardHost ?? (board) => CardMorph(child: board))(
        agentsOwnText(
          ValueListenableBuilder<AgentsSnapshot>(
            valueListenable: widget.source.snapshot,
            builder: (context, snap, _) => _body(snap),
          ),
        ),
      ),
    );
  }

  Widget _body(AgentsSnapshot snap) {
    final state = snap.state;
    if (snap.link == AgentsLink.unconfigured) {
      return widget.pairingCard?.call(snap.problem) ??
          AgentsPairingCard(problem: snap.problem);
    }
    if (state == null) {
      return _Notice(
        pose: CritterPose.starting,
        title: snap.link == AgentsLink.offline
            ? 'offline · retrying'
            : 'connecting',
        lines: [if (snap.problem != null) snap.problem!],
      );
    }
    final offline = snap.link != AgentsLink.connected;
    final Widget content;
    if (state.agents.isEmpty) {
      content = const _Notice(
        pose: CritterPose.idle,
        title: 'no agents running',
        lines: ['start one with', 'agentctl new'],
        codeLine: 1,
      );
    } else {
      content = _deck(state);
    }
    if (!offline) return content;
    return Stack(
      fit: StackFit.expand,
      children: [
        Opacity(opacity: 0.35, child: content),
        Positioned(
          left: 0,
          right: 0,
          bottom: 22,
          child: Center(child: _OfflineChip(problem: snap.problem)),
        ),
      ],
    );
  }

  /// Long-press a tile and drop it on another to swap the two agents, or on
  /// a free cell to move it there. Positions are stored by the daemon, so the
  /// web board follows.
  Widget _swapCell(
    AgentsState state, {
    required int slot,
    String? id,
    String title = '',
    required Widget child,
  }) {
    return LayoutBuilder(
      builder: (context, box) {
        final target = DragTarget<String>(
          onWillAcceptWithDetails: (d) => d.data != id,
          onAcceptWithDetails: (d) => widget.source.move(d.data, slot),
          builder: (context, candidates, _) => Stack(
            fit: StackFit.expand,
            children: [
              child,
              if (candidates.isNotEmpty)
                IgnorePointer(
                  child: DecoratedBox(
                    decoration: BoxDecoration(
                      border: Border.all(color: DeckHud.ink, width: 3),
                    ),
                  ),
                ),
            ],
          ),
        );
        if (id == null) return target;
        return LongPressDraggable<String>(
          data: id,
          delay: const Duration(milliseconds: 350),
          hapticFeedbackOnStart: false,
          feedback: SizedBox(
            width: box.maxWidth,
            height: box.maxHeight,
            child: _DragGhost(title: title),
          ),
          childWhenDragging: Opacity(opacity: 0.35, child: child),
          child: target,
        );
      },
    );
  }

  /// Pages of 16 slots (page = slot ~/ 16), side by side, with the "Needs
  /// you" screen before the first: swipe between them, scroll, use the arrow
  /// keys or click a bar. The tiles keep their width and get a little shorter
  /// so the bar row fits in the same square.
  Widget _deck(AgentsState state) {
    _watchFlights(state);
    _reportView(state);
    final last = state.agents.map((a) => a.slot).fold(0, math.max);
    final pages = last ~/ _cells + 1;
    if (_view > pages) _view = pages;
    final hot = {
      for (final a in state.agents)
        if (a.needsYou) a.slot ~/ _cells,
    };
    final needsYou = NeedsYou.of(state);
    return Focus(
      autofocus: true,
      onKeyEvent: (_, e) {
        if (e is! KeyDownEvent) return KeyEventResult.ignored;
        final step = switch (e.logicalKey) {
          LogicalKeyboardKey.arrowLeft => -1,
          LogicalKeyboardKey.arrowRight => 1,
          _ => 0,
        };
        if (step == 0) return KeyEventResult.ignored;
        _goTo((_view + step).clamp(0, pages));
        return KeyEventResult.handled;
      },
      child: Padding(
        // On whole device pixels when the host scales the deck.
        // With the usage readout in the corner the grid sits 13 px from
        // the top (where the usage row was: up 21 px), its tiles a little
        // taller.
        padding: EdgeInsets.fromLTRB(
          DeckPixels.snap(context, 8),
          DeckPixels.snap(
            context,
            !widget.menuBar && state.limits.isNotEmpty ? 13 : 8,
          ),
          DeckPixels.snap(context, 8),
          0,
        ),
        child: Column(
          children: [
            Expanded(
              child: PageView.builder(
                key: const Key('agents-pages'),
                controller: _pager,
                itemCount: pages + 1,
                onPageChanged: (v) => setState(() => _view = v),
                itemBuilder: (context, v) => v == 0
                    ? AttentionScreen(
                        needsYou: needsYou,
                        tile: (a) => AgentTile(
                          key: ValueKey('attention-tile-${a.id}'),
                          agent: a,
                          state: state,
                          onOpen: _open,
                        ),
                      )
                    : DeckGrid(cells: _cellsFor(state, v - 1), square: false),
              ),
            ),
            SizedBox(
              height: _barsHeight,
              child: Stack(
                children: [
                  Positioned.fill(
                    child: _PageBars(
                      pages: pages,
                      current: _view - 1,
                      hot: hot,
                      attention: needsYou.count,
                      onTap: (p) => _goTo(p + 1),
                      onAttention: () => _goTo(0),
                    ),
                  ),
                  // The usage readout, bottom left beside the page dots, on
                  // the panel (the menu bar says it in its status line):
                  // 14 px from the screen's edge.
                  if (!widget.menuBar && state.limits.isNotEmpty)
                    Positioned(
                      left: 14 - DeckPixels.snap(context, 8),
                      top: 0,
                      bottom: 0,
                      child: Center(child: UsageCorner(state: state)),
                    ),
                  // More than one machine: their letters, greyed while out
                  // of reach (the web's Panel view has them in its header),
                  // bottom right, the last 14 px from the screen's edge (the
                  // usage readout has the left).
                  if (state.multiMachine)
                    Positioned(
                      right: 14 - DeckPixels.snap(context, 8),
                      top: 0,
                      bottom: 0,
                      child: _MachineLetters(state: state),
                    ),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }

  static const _barsHeight = 34.0;

  void _goTo(int view) {
    if (!_pager.hasClients || view == _view) return;
    _pager.animateToPage(
      view,
      duration: const Duration(milliseconds: 260),
      curve: Curves.easeOutCubic,
    );
  }

  List<Widget> _cellsFor(AgentsState state, int page) {
    final bySlot = {for (final a in state.agents) a.slot: a};
    final leftFrom = {for (final a in _leaving) a.slot: a};
    final start = page * _cells;
    // The order the tiles fly in: by place, as on the board.
    final order = <String, int>{};
    for (final a in [
      ..._leaving,
      ...state.agents.where((a) => _arriving.contains(a.id)),
    ]..sort((a, b) => a.slot.compareTo(b.slot))) {
      order[a.id] = order.length;
    }
    Widget fly(Agent a, int slot, Widget tile, {required bool leave}) => _Fly(
      key: ValueKey('fly-$_flight-${a.id}'),
      col: (slot - start) % DeckGrid.columns,
      row: (slot - start) ~/ DeckGrid.columns,
      leave: leave,
      corner: leave ? _leaveCorner : _arriveCorner,
      delay: Duration.zero, // all at once: a swarm
      child: tile,
    );
    return [
      for (var slot = start; slot < start + _cells; slot++)
        if (bySlot[slot] case final a?)
          _swapCell(
            state,
            slot: slot,
            id: a.id,
            title: a.title,
            child: _arriving.contains(a.id)
                ? fly(
                    a,
                    slot,
                    AgentTile(
                      key: ValueKey('agent-tile-${a.id}'),
                      agent: a,
                      state: state,
                      onOpen: _open,
                    ),
                    leave: false,
                  )
                : AgentTile(
                    key: ValueKey('agent-tile-${a.id}'),
                    agent: a,
                    state: state,
                    onOpen: _open,
                  ),
          )
        else
          _swapCell(
            state,
            slot: slot,
            child: Stack(
              fit: StackFit.expand,
              children: [
                _FreeCell(onOpen: (ctx, key) => _openPicker(ctx, key, slot)),
                if (leftFrom[slot] case final a?)
                  IgnorePointer(
                    child: fly(
                      a,
                      slot,
                      AgentTile(
                        key: ValueKey('gone-tile-${a.id}'),
                        agent: a,
                        state: state,
                        onOpen: (_, _, _) {},
                      ),
                      leave: true,
                    ),
                  ),
              ],
            ),
          ),
    ];
  }
}

/// One agent on the board: tool chip, critter, title, status line.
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
    // More than one machine: its machine's letter in the top-left corner,
    // and grey (its last known state) while that machine is out of reach.
    final multi = widget.state.multiMachine;
    final gone = multi && a.gone;
    final look = gone ? AgentLook.gone : AgentLook.of(a);
    // Out of usage: an orange edge, the pet dimmed, until when it is back.
    final out = a.needsYou || gone ? null : widget.state.outUntil(a);
    final subLeft = multi ? 22.0 : 10.0;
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
                : gone
                ? const _GoneEdgePainter()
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
                  if (multi)
                    Positioned(
                      top: 5,
                      left: 5,
                      child: Semantics(
                        label: 'runs on ${a.machine}',
                        child: MachineLetter(
                          key: const Key('agent-tile-machine'),
                          name: a.machine,
                          color: a.machineColor,
                          off: gone,
                          size: 13,
                        ),
                      ),
                    ),
                  // The tool's colour, or (with more than one Claude account
                  // set up) the colour of the account it runs in.
                  if (!pressed && !gone)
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
                          color: a.account == null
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
                      left: subLeft,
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
                      left: subLeft - 1,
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
                              _Greyed(
                                on: gone,
                                opacity: gone
                                    ? 0.35
                                    : out == null
                                    ? 1
                                    : 0.55,
                                child: PetSprite(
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
                              const SizedBox(height: 6),
                            ] else ...[
                              const SizedBox(height: 30),
                              _Greyed(
                                on: gone,
                                opacity: gone ? 0.35 : 1,
                                child: CritterSprite(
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
                              gone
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

/// Its machine out of reach: the sprite faded and, with [on], in grey.
class _Greyed extends StatelessWidget {
  const _Greyed({required this.on, required this.opacity, required this.child});

  final bool on;
  final double opacity;
  final Widget child;

  static const _grey = ColorFilter.matrix([
    0.2126, 0.7152, 0.0722, 0, 0, //
    0.2126, 0.7152, 0.0722, 0, 0, //
    0.2126, 0.7152, 0.0722, 0, 0, //
    0, 0, 0, 1, 0,
  ]);

  @override
  Widget build(BuildContext context) {
    final c = on ? ColorFiltered(colorFilter: _grey, child: child) : child;
    return opacity == 1 ? c : Opacity(opacity: opacity, child: c);
  }
}

/// A tile whose machine is out of reach: a thin dashed edge, inside it.
class _GoneEdgePainter extends CustomPainter {
  const _GoneEdgePainter();

  static const _edge = Color(0xFF55524B);

  @override
  void paint(Canvas canvas, Size size) {
    final p = Paint()
      ..color = _edge
      ..strokeWidth = 1;
    const dash = 4.0, gap = 3.0;
    void line(Offset a, Offset b) {
      final len = (b - a).distance;
      final d = (b - a) / len;
      for (var t = 0.0; t < len; t += dash + gap) {
        canvas.drawLine(a + d * t, a + d * math.min(t + dash, len), p);
      }
    }

    final r = (Offset.zero & size).deflate(0.5);
    line(r.topLeft, r.topRight);
    line(r.topRight, r.bottomRight);
    line(r.bottomRight, r.bottomLeft);
    line(r.bottomLeft, r.topLeft);
  }

  @override
  bool shouldRepaint(_GoneEdgePainter old) => false;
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

/// Diagonal accent stripes sliding across a hungry tile (a finished agent
/// whose result nobody has looked at yet), driven by the shared critter clock.
class HungryStripes extends StatefulWidget {
  const HungryStripes({super.key});

  @override
  State<HungryStripes> createState() => _HungryStripesState();
}

class _HungryStripesState extends State<HungryStripes> {
  final _step = ValueNotifier<int>(0);
  CritterClock? _clock;

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    final c = CritterScope.of(context);
    if (c != _clock) {
      _clock?.removeListener(_tick);
      _clock = c?..addListener(_tick);
    }
    _tick();
  }

  // One step every 100 ms: a calm, stepped slide.
  void _tick() => _step.value = ((_clock?.value ?? 0) ~/ 2) % 6;

  @override
  void dispose() {
    _clock?.removeListener(_tick);
    _step.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) =>
      RepaintBoundary(child: CustomPaint(painter: _StripesPainter(_step)));
}

class _StripesPainter extends CustomPainter {
  _StripesPainter(this.step) : super(repaint: step);
  final ValueListenable<int> step;

  static const period = 24.0; // stripe + gap, along x

  @override
  void paint(Canvas canvas, Size size) {
    canvas.clipRect(Offset.zero & size);
    final p = Paint()..color = DeckHud.accent.withValues(alpha: 0.16);
    final shift = step.value * period / 6;
    for (var x = -size.height - period + shift; x < size.width; x += period) {
      canvas.drawPath(
        Path()
          ..moveTo(x, size.height)
          ..lineTo(x + period / 2, size.height)
          ..lineTo(x + period / 2 + size.height, 0)
          ..lineTo(x + size.height, 0)
          ..close(),
        p,
      );
    }
  }

  @override
  bool shouldRepaint(_StripesPainter old) => false;
}

/// What follows the finger while a tile is dragged.
class _DragGhost extends StatelessWidget {
  const _DragGhost({required this.title});

  final String title;

  @override
  Widget build(BuildContext context) {
    return Container(
      decoration: BoxDecoration(
        color: DeckHud.panel.withValues(alpha: 0.9),
        border: Border.all(color: DeckHud.ink, width: 2),
      ),
      alignment: Alignment.center,
      padding: const EdgeInsets.all(10),
      child: Text(
        title,
        maxLines: 2,
        overflow: TextOverflow.ellipsis,
        textAlign: TextAlign.center,
        style: DeckHud.mono(size: 16, color: DeckHud.ink),
      ),
    );
  }
}

/// The tile's border as a context gauge: [fraction] of the perimeter, drawn
/// clockwise from the top centre over a faint full-length track.
class ContextRingPainter extends CustomPainter {
  ContextRingPainter({
    required this.fraction,
    required this.color,
    required this.track,
  });

  final double fraction;
  final Color color;
  final Color track;

  static const stroke = 4.0;

  @override
  void paint(Canvas canvas, Size size) {
    const h = stroke / 2;
    final w = size.width, ht = size.height;
    final path = Path()
      ..moveTo(w / 2, h)
      ..lineTo(w - h, h)
      ..lineTo(w - h, ht - h)
      ..lineTo(h, ht - h)
      ..lineTo(h, h)
      ..close();
    final paint = Paint()
      ..style = PaintingStyle.stroke
      ..strokeWidth = stroke
      ..strokeJoin = StrokeJoin.miter
      ..isAntiAlias = false;
    canvas.drawPath(path, paint..color = track);
    final f = fraction.clamp(0.0, 1.0);
    if (f > 0) {
      final metric = path.computeMetrics().first;
      canvas.drawPath(
        metric.extractPath(0, metric.length * f),
        paint..color = color,
      );
    }
  }

  @override
  bool shouldRepaint(ContextRingPainter old) =>
      old.fraction != fraction || old.color != color || old.track != track;
}

/// Unused slot: near-black block with a faint frame.
/// A free cell: tap it to add a session there.
/// A tile on its way: from its place to just past the bottom-left corner of
/// the grid (leave), or from just past the top-left corner to its place,
/// shrinking toward the corner and fading there.
class _Fly extends StatefulWidget {
  const _Fly({
    super.key,
    required this.col,
    required this.row,
    required this.leave,
    required this.corner,
    required this.delay,
    required this.child,
  });

  final int col, row;
  final bool leave;
  final String corner; // top-left | top-right | bottom-left | bottom-right
  final Duration delay;
  final Widget child;

  @override
  State<_Fly> createState() => _FlyState();
}

class _FlyState extends State<_Fly> with SingleTickerProviderStateMixin {
  late final _c = AnimationController(
    vsync: this,
    duration: const Duration(milliseconds: 350),
  );

  @override
  void initState() {
    super.initState();
    if (!widget.leave) _c.value = 0;
    Future.delayed(widget.delay, () {
      if (mounted) _c.forward();
    });
  }

  @override
  void dispose() {
    _c.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    // In cells: the corner one cell past the grid's edge.
    final left = widget.corner.endsWith('left');
    final top = widget.corner.startsWith('top');
    final corner = Offset(
      left ? -1.0 - widget.col : DeckGrid.columns - widget.col.toDouble(),
      top ? -1.0 - widget.row : DeckGrid.rows - widget.row.toDouble(),
    );
    return AnimatedBuilder(
      animation: _c,
      builder: (context, child) {
        // Leaving: place -> corner, speeding up. Coming: corner -> place, slowing down.
        final t = widget.leave
            ? Curves.easeInCubic.transform(_c.value)
            : 1 - Curves.easeOutCubic.transform(_c.value);
        return FractionalTranslation(
          translation: corner * t,
          child: Transform.scale(
            scale: 1 - 0.6 * t,
            alignment: Alignment.center,
            child: Opacity(opacity: (1 - t * t).clamp(0.0, 1.0), child: child),
          ),
        );
      },
      child: widget.child,
    );
  }
}

class _FreeCell extends StatefulWidget {
  const _FreeCell({required this.onOpen});

  final void Function(BuildContext context, GlobalKey key) onOpen;

  @override
  State<_FreeCell> createState() => _FreeCellState();
}

class _FreeCellState extends State<_FreeCell> {
  final _key = GlobalKey();

  @override
  Widget build(BuildContext context) => GestureDetector(
    key: _key,
    behavior: HitTestBehavior.opaque,
    onTap: () => widget.onOpen(context, _key),
    child: const AgentsEmptyTile(),
  );
}

class AgentsEmptyTile extends StatelessWidget {
  const AgentsEmptyTile({super.key});

  @override
  Widget build(BuildContext context) {
    return DecoratedBox(
      decoration: BoxDecoration(
        color: agentsEmptyFill,
        border: Border.all(color: agentsEmptyOutline),
      ),
      child: const SizedBox.expand(),
    );
  }
}

/// One rounded bar per page under the deck: the current one wide and bright,
/// another page's orange when an agent there needs you. Tap one to go there.
/// At the far left, an outlined mark for the "Needs you" screen, with how
/// many agents are on it while you are elsewhere.
/// The workspace's machines, a letter each.
class _MachineLetters extends StatelessWidget {
  const _MachineLetters({required this.state});

  final AgentsState state;

  @override
  Widget build(BuildContext context) {
    final names = state.machineNames;
    return Semantics(
      label:
          'Machines: ${names.map((n) => state.machineReachable(n) ? n : '$n, $machineAwayWord').join('; ')}',
      child: Row(
        key: const Key('agents-machines'),
        children: [
          for (final (i, n) in names.indexed) ...[
            if (i > 0) const SizedBox(width: 3),
            MachineLetter(
              name: n,
              color: state.machineColor(n),
              off: !state.machineReachable(n),
            ),
          ],
        ],
      ),
    );
  }
}

class _PageBars extends StatelessWidget {
  const _PageBars({
    required this.pages,
    required this.current,
    required this.hot,
    required this.attention,
    required this.onTap,
    required this.onAttention,
  });

  final int pages;

  /// The page shown; -1 = the "Needs you" screen.
  final int current;
  final Set<int> hot;

  /// Agents on the "Needs you" screen.
  final int attention;
  final ValueChanged<int> onTap;
  final VoidCallback onAttention;

  @override
  Widget build(BuildContext context) {
    final here = current < 0;
    final lit = here || attention > 0;
    return Semantics(
      label: here ? 'needs you' : 'page ${current + 1} of $pages',
      child: Row(
        key: const Key('agents-pager'),
        mainAxisAlignment: MainAxisAlignment.center,
        children: [
          Semantics(
            button: true,
            label: attention == 0 ? 'needs you' : '$attention need you',
            child: GestureDetector(
              key: const Key('agents-page-attention'),
              behavior: HitTestBehavior.opaque,
              onTap: onAttention,
              child: Padding(
                padding: const EdgeInsets.fromLTRB(6, 6, 12, 6),
                child: Row(
                  children: [
                    if (!here && attention > 0) ...[
                      Text(
                        '$attention',
                        key: const Key('agents-attention-count'),
                        style: DeckHud.rm(15, DeckHud.accent, weight: 600),
                      ),
                      const SizedBox(width: 7),
                    ],
                    AnimatedContainer(
                      duration: const Duration(milliseconds: 200),
                      width: here ? 56 : 30,
                      height: 10,
                      decoration: BoxDecoration(
                        color: here ? DeckHud.accent : null,
                        border: Border.all(
                          color: lit ? DeckHud.accent : DeckHud.dim,
                          width: 2,
                        ),
                        borderRadius: BorderRadius.circular(5),
                      ),
                    ),
                  ],
                ),
              ),
            ),
          ),
          for (var p = 0; p < pages; p++)
            GestureDetector(
              key: Key('agents-page-$p'),
              behavior: HitTestBehavior.opaque,
              onTap: () => onTap(p),
              child: Padding(
                padding: const EdgeInsets.symmetric(
                  horizontal: 6,
                  vertical: 12,
                ),
                child: AnimatedContainer(
                  duration: const Duration(milliseconds: 200),
                  width: p == current ? 56 : 30,
                  height: 8,
                  decoration: BoxDecoration(
                    // Where you are is always bright; other pages turn
                    // orange when an agent there needs you.
                    color: p == current
                        ? DeckHud.ink
                        : (hot.contains(p)
                              ? DeckHud.accent
                              : const Color(0xFF2A2925)),
                    borderRadius: BorderRadius.circular(4),
                  ),
                ),
              ),
            ),
        ],
      ),
    );
  }
}

class _OfflineChip extends StatelessWidget {
  const _OfflineChip({this.problem});

  final String? problem;

  @override
  Widget build(BuildContext context) {
    return Container(
      key: const Key('agents-offline'),
      constraints: const BoxConstraints(maxWidth: 640),
      padding: const EdgeInsets.symmetric(horizontal: 18, vertical: 9),
      decoration: BoxDecoration(
        color: DeckHud.panel,
        borderRadius: BorderRadius.circular(20),
        border: Border.all(color: DeckHud.accent, width: 1.5),
      ),
      child: Text(
        'offline · retrying${problem == null ? '' : ' · $problem'}',
        maxLines: 1,
        overflow: TextOverflow.ellipsis,
        style: DeckHud.rm(14, DeckHud.accent),
      ),
    );
  }
}

/// Centred critter + a few lines (connecting, empty fleet).
class _Notice extends StatelessWidget {
  const _Notice({
    required this.pose,
    required this.title,
    this.lines = const [],
    this.codeLine,
  });

  final CritterPose pose;
  final String title;
  final List<String> lines;

  /// Index into [lines] rendered as a command (ink, Roboto Mono).
  final int? codeLine;

  @override
  Widget build(BuildContext context) {
    return Center(
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 48),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            CritterSprite(
              pose: pose,
              width: 126,
              body: DeckHud.dim,
              cut: DeckHud.bg,
              centerBody: true,
            ),
            const SizedBox(height: 28),
            Text(
              title,
              textAlign: TextAlign.center,
              style: DeckHud.rm(28, DeckHud.ink, weight: 700),
            ),
            for (final (i, l) in lines.indexed) ...[
              const SizedBox(height: 12),
              Text(
                l,
                textAlign: TextAlign.center,
                maxLines: 2,
                overflow: TextOverflow.ellipsis,
                style: i == codeLine
                    ? DeckHud.rm(20, DeckHud.accent)
                    : DeckHud.mono(size: 16, color: DeckHud.dim),
              ),
            ],
          ],
        ),
      ),
    );
  }
}

/// Not paired yet: how to get the three values onto the panel.
class AgentsPairingCard extends StatelessWidget {
  const AgentsPairingCard({super.key, this.problem});

  /// Why saved values were not usable (e.g. a malformed agents.json).
  final String? problem;

  @override
  Widget build(BuildContext context) {
    Widget step(String n, List<InlineSpan> text) => Padding(
      padding: const EdgeInsets.only(bottom: 18),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SizedBox(
            width: 34,
            child: Text(n, style: DeckHud.rm(20, DeckHud.accent, weight: 700)),
          ),
          Expanded(
            child: Text.rich(
              TextSpan(children: text),
              style: DeckHud.mono(
                size: 17,
                color: DeckHud.ink,
              ).copyWith(height: 1.4),
            ),
          ),
        ],
      ),
    );
    TextSpan code(String s) =>
        TextSpan(text: s, style: DeckHud.rm(17, DeckHud.accent));
    return Padding(
      padding: const EdgeInsets.all(8),
      child: Container(
        key: const Key('agents-pairing'),
        color: DeckHud.panel,
        padding: const EdgeInsets.fromLTRB(40, 44, 40, 36),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            const CritterSprite(
              pose: CritterPose.wait,
              width: 90,
              body: DeckHud.ink,
              cut: DeckHud.panel,
            ),
            const SizedBox(height: 26),
            Text(
              'pair with your mac',
              style: DeckHud.rm(30, DeckHud.ink, weight: 700),
            ),
            const SizedBox(height: 10),
            Text(
              'the agents board needs a pairing bundle from your mac: '
              'its address, its certificate and a key for this panel.',
              style: DeckHud.mono(
                size: 16,
                color: DeckHud.dim,
              ).copyWith(height: 1.4),
            ),
            const SizedBox(height: 34),
            step('1', [
              const TextSpan(text: 'on the mac, run '),
              code('agentctl pair desk-panel --bundle -'),
            ]),
            step('2', [
              const TextSpan(text: 'open the panel setup page '),
              code(agentsSetupUrl()),
            ]),
            step('3', [
              const TextSpan(text: 'paste the whole output into '),
              const TextSpan(
                text: 'agents',
                style: TextStyle(color: DeckHud.accent),
              ),
              const TextSpan(text: ' and save'),
            ]),
            const Spacer(),
            Text(
              problem ??
                  'the board connects by itself once the bundle is saved.',
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
              style: DeckHud.mono(
                size: 14,
                color: problem == null ? DeckHud.dim : DeckHud.accent,
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// The deck's text, whatever the host app's theme: every style here names
/// its own font and size, and this keeps the rest from inheriting the host's
/// (a Material theme's font, underlines outside a Material, a system text
/// scale). The deck is laid out in design pixels; hosts scale it as a
/// whole.
Widget agentsOwnText(Widget child) => Builder(
  builder: (context) => MediaQuery(
    data: (MediaQuery.maybeOf(context) ?? const MediaQueryData()).copyWith(
      textScaler: TextScaler.noScaling,
    ),
    child: DefaultTextStyle(
      style: DeckHud.rm(
        16,
        DeckHud.ink,
      ).copyWith(decoration: TextDecoration.none),
      child: child,
    ),
  ),
);
