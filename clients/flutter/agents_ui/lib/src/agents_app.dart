import 'dart:math' as math;

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import 'art/critter_art.dart';
import 'atoms/critter_sprite.dart';
import 'atoms/deck_pixels.dart';
import 'atoms/empty_tile.dart';
import 'atoms/offline_chip.dart';
import 'data/deck_commands.dart';
import 'data/model/agent.dart';
import 'data/model/snapshot.dart';
import 'data/model/state.dart';
import 'organisms/agent_details.dart';
import 'organisms/agent_tile.dart';
import 'organisms/deck_grid.dart';
import 'organisms/live_picker.dart';
import 'organisms/needs_you_grid.dart';
import 'organisms/page_bars.dart';
import 'organisms/pairing_card.dart';
import 'organisms/usage_corner.dart';
import 'pages/deck_scope.dart';
import 'rules/needs_you.dart';
import 'tokens/deck_hud.dart';
import 'widgets.dart';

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
    return DeckScope(
      queries: widget.source,
      commands: widget.source,
      child: CritterScope(
        clock: _gridClock,
        child: (widget.cardHost ?? (board) => CardMorph(child: board))(
          agentsOwnText(
            ValueListenableBuilder<AgentsSnapshot>(
              valueListenable: widget.source.snapshot,
              builder: (context, snap, _) => _body(snap),
            ),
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
          child: Center(child: OfflineChip(problem: snap.problem)),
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
                    child: PageBars(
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
