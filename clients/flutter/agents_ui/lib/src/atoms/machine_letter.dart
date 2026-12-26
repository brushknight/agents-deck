import 'package:flutter/widgets.dart';

import '../art/machine_colors.dart';
import '../rules/machines.dart';
import '../tokens/deck_hud.dart';

/// The machine an agent runs on, as its letter on the machine's colour (the
/// colour the service gives it: the same on every machine and screen).
/// Grey while the machine is out of reach ([off]).
class MachineLetter extends StatelessWidget {
  const MachineLetter({
    super.key,
    required this.name,
    required this.color,
    this.off = false,
    this.size = 14,
  });

  final String name;
  final int color;
  final bool off;

  /// The square's side; the letter is 0.62 of it.
  final double size;

  @override
  Widget build(BuildContext context) => Semantics(
    label: off ? '$name, $machineAwayWord' : 'on $name',
    child: Container(
      width: size,
      height: size,
      alignment: Alignment.center,
      color: off ? machineOffFill : machineColorOf(color),
      child: Text(
        machineLetterOf(name),
        maxLines: 1,
        softWrap: false,
        style: DeckHud.rm(
          size * 0.62,
          off ? machineOffInk : DeckHud.bg,
          weight: 700,
        ).copyWith(height: 1),
      ),
    ),
  );
}

/// The workspace's machines as letters, by name, 3 px apart: the deck's
/// bottom-right corner with more than one machine. A machine out of reach
/// is grey.
class MachineRow extends StatelessWidget {
  const MachineRow({super.key, required this.machines, this.size = 14});

  final List<DeckMachine> machines;
  final double size;

  @override
  Widget build(BuildContext context) => Semantics(
    label:
        'Machines: ${machines.map((m) => m.reachable ? m.name : '${m.name}, $machineAwayWord').join('; ')}',
    child: ExcludeSemantics(
      child: Row(
        key: const Key('machine-row'),
        mainAxisSize: MainAxisSize.min,
        children: [
          for (final (i, m) in machines.indexed) ...[
            if (i > 0) SizedBox(width: size * 3 / 14),
            MachineLetter(
              key: Key('machine-row-${m.name}'),
              name: m.name,
              color: m.color,
              off: !m.reachable,
              size: size,
            ),
          ],
        ],
      ),
    ),
  );
}
