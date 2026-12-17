import 'dart:async';

import 'package:agents_deck_ui/agents_deck_ui.dart';
import 'package:flutter/widgets.dart';

import '../data/model/service_status.dart';

/// The service isn't running on this computer: Start, when the app came
/// with it, or how to start it by hand.
class NotRunningCard extends StatelessWidget {
  const NotRunningCard({
    super.key,
    this.status,
    this.onStart,
    this.problem,
    required this.command,
  });

  final ServiceStatus? status;
  final Future<void> Function()? onStart;
  final String? problem;

  /// How to start the service by hand, shown when there is no Start
  /// ([serviceStartCommand] on the page).
  final String command;

  @override
  Widget build(BuildContext context) {
    final canStart = (status?.canStart ?? false) && onStart != null;
    final starting = status?.starting ?? false;
    final problem = status?.problem ?? this.problem;
    return Padding(
      key: const Key('not-running'),
      padding: const EdgeInsets.fromLTRB(48, 56, 48, 48),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const CritterSprite(
            pose: CritterPose.wait,
            width: 108,
            body: DeckHud.ink,
            cut: DeckHud.bg,
          ),
          const SizedBox(height: 30),
          Text(
            'the service isn\'t running',
            style: DeckHud.rm(32, DeckHud.ink, weight: 700),
          ),
          const SizedBox(height: 18),
          if (canStart) ...[
            Text(
              'agentctl runs in the background and watches your agents.\n'
              'start it here; after that it starts by itself when you log in.',
              style: DeckHud.mono(
                size: 20,
                color: DeckHud.dim,
              ).copyWith(height: 1.45),
            ),
            const SizedBox(height: 30),
            SizedBox(
              width: 260,
              child: AgentButton(
                key: const Key('start-service'),
                label: starting ? 'starting…' : 'Start',
                onTap: starting ? null : () => unawaited(onStart!()),
                fill: starting ? DeckHud.panel : DeckHud.accent,
                ink: starting ? DeckHud.dim : DeckHud.bg,
                outline: starting ? DeckHud.panel : DeckHud.accent,
                pressedFill: DeckHud.ink,
                pressedInk: DeckHud.bg,
              ),
            ),
          ] else
            Text(
              'install it and start it:\n\n'
              '  $command\n\n'
              'the deck connects by itself once it is up.',
              style: DeckHud.mono(
                size: 20,
                color: DeckHud.dim,
              ).copyWith(height: 1.45),
            ),
          if (problem != null) ...[
            const SizedBox(height: 22),
            Text(
              problem,
              maxLines: 3,
              overflow: TextOverflow.ellipsis,
              style: DeckHud.mono(size: 17, color: DeckHud.accent),
            ),
          ],
        ],
      ),
    );
  }
}
