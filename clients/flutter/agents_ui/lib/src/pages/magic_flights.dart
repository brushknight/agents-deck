import 'package:flutter/widgets.dart';

import '../data/model/agent.dart';
import '../data/model/state.dart';
import '../organisms/deck_grid.dart';

/// The magic trick (docs/features.md), when the deck made this screen its
/// giver: when the receiver takes the agents this screen shows, their tiles
/// fly off to its leave corner together; given back, they fly in from its
/// arrive corner. It tells the deck which agents it shows (the open page).
///
/// The deck's page keeps one and calls [watch] with every state it draws.
class MagicFlights {
  Map<String, Agent> _seen = const {};

  /// The agents that just left: their tiles fly off from their old cells.
  List<Agent> get leaving => _leaving;
  List<Agent> _leaving = const [];

  /// The agents that just came back: their tiles fly in.
  Set<String> get arriving => _arriving;
  Set<String> _arriving = const {};

  int _flight = 0; // a new number per flight, so the tiles start again
  bool _wasTaken = false;
  String _leaveCorner = 'bottom-left', _arriveCorner = 'top-left';

  void watch(AgentsState state) {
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

  /// Tells the deck, through [send], which agents the open page shows: the
  /// slots from [start], [cells] of them.
  void reportView(
    AgentsState state, {
    required int start,
    required int cells,
    required void Function(List<String> ids) send,
  }) {
    final m = state.magic;
    if (m == null || !m.giver || m.taken) return;
    final ids = [
      for (final a in state.agents)
        if (a.slot >= start && a.slot < start + cells) a.id,
    ];
    final key = ids.join(',');
    final now = DateTime.now();
    if (ids.isEmpty ||
        (key == _viewSent && now.difference(_viewAt).inSeconds < 5)) {
      return;
    }
    _viewSent = key;
    _viewAt = now;
    send(ids);
  }

  /// [tile] on its way: off to the leave corner ([leave]) or in from the
  /// arrive corner, from its cell ([col], [row]) on the page.
  Widget fly(
    Agent a, {
    required int col,
    required int row,
    required bool leave,
    required Widget tile,
  }) => _Fly(
    key: ValueKey('fly-$_flight-${a.id}'),
    col: col,
    row: row,
    leave: leave,
    corner: leave ? _leaveCorner : _arriveCorner,
    delay: Duration.zero, // all at once: a swarm
    child: tile,
  );
}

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
