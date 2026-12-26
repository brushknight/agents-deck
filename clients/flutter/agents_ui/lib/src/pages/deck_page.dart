import 'dart:io';
import 'dart:math' as math;

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../art/critter_art.dart';
import '../atoms/critter_sprite.dart';
import '../atoms/empty_tile.dart';
import '../atoms/offline_chip.dart';
import '../data/model/agent.dart';
import '../data/model/snapshot.dart';
import '../data/model/state.dart';
import '../atoms/machine_letter.dart';
import '../organisms/agent_tile.dart';
import '../organisms/deck_grid.dart';
import '../organisms/page_bars.dart';
import '../organisms/pairing_card.dart';
import '../organisms/usage_corner.dart';
import '../rules/machines.dart';
import '../rules/needs_you.dart';
import '../templates/card_morph.dart';
import '../templates/deck_frame.dart';
import '../tokens/deck_hud.dart';
import 'agent_page.dart';
import 'attention_page.dart';
import 'deck_scope.dart';
import 'magic_flights.dart';
import 'picker_page.dart';

/// Hostname for the pairing card's setup address. Tests/goldens set it so
/// screenshots never bake in the developer machine's name.
@visibleForTesting
String? debugAgentsSetupHostname;

/// The panel's setup page address, as the settings card prints it.
String agentsSetupUrl() {
  final h = debugAgentsSetupHostname ?? Platform.localHostname;
  final host = h.isEmpty ? 'panel' : (h.contains('.') ? h : '$h.local');
  return 'https://$host:8443';
}

/// The deck: a Stream-Deck-style board of the Mac's coding agents, read
/// from the [DeckScope] above it. Chrome-less 4×4 grid, one tile per agent
/// by slot, each tile morphing into that agent's page ([AgentPage]); a free
/// cell opens "add a session" ([PickerPage]). `AgentsApp` puts the scope
/// above it; the options are the app's.
///
/// Tiles sit at their slot, so the board can have gaps: arrange it freely.
/// Pages hold 16 slots each (page = slot ~/ 16), with bars underneath.
///
/// One step to the left of the first page is the "Needs you" screen
/// ([AttentionPage]): only the agents that need you, each in the spot the
/// service gave it ([NeedsYou]). The deck always opens on its first
/// page; swipe right, scroll, press the left arrow or tap the mark at the
/// far left of the bars to get there.
class DeckPage extends StatefulWidget {
  const DeckPage({
    super.key,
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

  /// Opens an agent's card from its tile; null = [CardMorph.open].
  final AgentCardOpener? openCard;

  /// Wraps the board so [openCard] can find its host; null = [CardMorph].
  final Widget Function(Widget board)? cardHost;

  /// A back button on every screen that isn't the deck.
  final bool backButton;

  /// In the menu bar app: an agent's page has no clock and no text under
  /// 16 design pixels, and the deck has no usage corner.
  final bool menuBar;

  /// Whether anyone can see the board: the critters stop animating while
  /// false. Null = always visible.
  final ValueListenable<bool>? visible;

  /// Shown while there are no pairing values; null = [AgentsPairingCard].
  final Widget Function(String? problem)? pairingCard;

  /// False freezes every critter on its first frame (goldens, tests).
  final bool animate;

  @override
  State<DeckPage> createState() => _DeckPageState();
}

class _DeckPageState extends State<DeckPage> {
  late final _gridClock = CritterClock(animate: widget.animate);
  late final _cardClock = CritterClock(animate: widget.animate)
    ..running = false;

  /// The view shown: 0 = "Needs you", 1 + n = page n. Opens on page 0.
  int _view = 1;
  final _pager = PageController(initialPage: 1);

  static const _cells = DeckGrid.columns * DeckGrid.rows;

  /// The scope this page read in its last build: the cards it opens get the
  /// same one, wherever the host draws them.
  late DeckScope _deckScope;

  final _flights = MagicFlights();

  @override
  void dispose() {
    widget.visible?.removeListener(_syncClocks);
    _pager.dispose();
    _gridClock.dispose();
    _cardClock.dispose();
    super.dispose();
  }

  bool _cardShown = false;

  @override
  void initState() {
    super.initState();
    widget.visible?.addListener(_syncClocks);
    _syncClocks();
  }

  @override
  void didUpdateWidget(DeckPage old) {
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

  /// A card over the deck, with the deck's scope and text.
  Widget _overDeck(Widget page) => DeckScope(
    queries: _deckScope.queries,
    commands: _deckScope.commands,
    child: agentsOwnText(page),
  );

  void _open(BuildContext tileContext, GlobalKey tileKey, Agent a) {
    final p = a.status == AgentStatus.waiting ? a.waiting : null;
    (widget.openCard ?? CardMorph.open)(
      tileContext,
      tileKey,
      id: 'agent/${a.id}',
      // The flight's colour = the card it lands as.
      fill: p?.kind == PromptKind.permission ? DeckHud.accent : DeckHud.bg,
      builder: (close) => _overDeck(
        CritterScope(
          clock: _cardClock,
          child: AgentPage(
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
      builder: (close) => _overDeck(
        PickerPage(slot: slot, onClose: close, showBack: widget.backButton),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    _deckScope = DeckScope.of(context);
    return CritterScope(
      clock: _gridClock,
      child: (widget.cardHost ?? (board) => CardMorph(child: board))(
        agentsOwnText(
          ValueListenableBuilder<AgentsSnapshot>(
            valueListenable: _deckScope.queries.snapshot,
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
          AgentsPairingCard(problem: snap.problem, setupUrl: agentsSetupUrl());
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
          onAcceptWithDetails: (d) => _deckScope.commands.move(d.data, slot),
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
  /// keys or click a bar.
  Widget _deck(AgentsState state) {
    _flights.watch(state);
    if (_view >= 1) {
      _flights.reportView(
        state,
        start: (_view - 1) * _cells,
        cells: _cells,
        send: _deckScope.commands.magicView,
      );
    }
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
      child: DeckFrame(
        pages: PageView.builder(
          key: const Key('agents-pages'),
          controller: _pager,
          itemCount: pages + 1,
          onPageChanged: (v) => setState(() => _view = v),
          itemBuilder: (context, v) => v == 0
              ? AttentionPage(state: state, needsYou: needsYou, onOpen: _open)
              : DeckGrid(cells: _cellsFor(state, v - 1), square: false),
        ),
        bars: PageBars(
          pages: pages,
          current: _view - 1,
          hot: hot,
          attention: needsYou.count,
          onTap: (p) => _goTo(p + 1),
          onAttention: () => _goTo(0),
        ),
        // The usage readout, on the panel (the menu bar says it in its
        // status line).
        corner: !widget.menuBar && state.limits.isNotEmpty
            ? UsageCorner(state: state)
            : null,
        // With more than one machine, their letters in the other corner.
        trailing: state.multiMachine
            ? MachineRow(machines: state.machines)
            : null,
      ),
    );
  }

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
    final leftFrom = {for (final a in _flights.leaving) a.slot: a};
    final start = page * _cells;
    // The order the tiles fly in: by place, as on the board.
    final order = <String, int>{};
    for (final a in [
      ..._flights.leaving,
      ...state.agents.where((a) => _flights.arriving.contains(a.id)),
    ]..sort((a, b) => a.slot.compareTo(b.slot))) {
      order[a.id] = order.length;
    }
    Widget fly(Agent a, int slot, Widget tile, {required bool leave}) =>
        _flights.fly(
          a,
          col: (slot - start) % DeckGrid.columns,
          row: (slot - start) ~/ DeckGrid.columns,
          leave: leave,
          tile: tile,
        );
    return [
      for (var slot = start; slot < start + _cells; slot++)
        if (bySlot[slot] case final a?)
          _swapCell(
            state,
            slot: slot,
            id: a.id,
            title: a.title,
            child: _flights.arriving.contains(a.id)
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
