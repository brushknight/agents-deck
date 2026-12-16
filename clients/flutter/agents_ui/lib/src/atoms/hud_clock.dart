import 'dart:async';

import 'package:flutter/widgets.dart';

import '../data/model/clock.dart';
import '../tokens/deck_hud.dart';

/// HH:MM, redrawn only when the minute changes.
class HudClock extends StatefulWidget {
  const HudClock({super.key, this.color = DeckHud.ink, this.size = 24});

  final Color color;
  final double size;

  @override
  State<HudClock> createState() => _HudClockState();
}

class _HudClockState extends State<HudClock> {
  late DateTime _shown = deckNow();
  late final Timer _timer = Timer.periodic(const Duration(seconds: 1), (_) {
    final now = deckNow();
    if (now.minute != _shown.minute || now.hour != _shown.hour) {
      setState(() => _shown = now);
    }
  });

  @override
  void initState() {
    super.initState();
    _timer; // start ticking
  }

  @override
  void dispose() {
    _timer.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    String two(int v) => v.toString().padLeft(2, '0');
    return RepaintBoundary(
      child: Text(
        '${two(_shown.hour)}:${two(_shown.minute)}',
        style: DeckHud.rm(widget.size, widget.color),
      ),
    );
  }
}
