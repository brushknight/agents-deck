import 'package:flutter/widgets.dart';

import 'agents_model.dart';
import 'theme.dart';

/// Machine colours, in the service's order: an agent's `machineColor` n is
/// entry n (docs/protocol.md, Machines). The service picks n, so every
/// screen draws a machine in the same colour; never keep it.
const machinePalette = [
  Color(0xFF4FB3A6), // teal
  Color(0xFFE8B94A), // yellow
  Color(0xFF8FA8E8), // blue
  Color(0xFFD97BA6), // pink
  Color(0xFF9BC46B), // green
  Color(0xFFC98B6B), // brown
  Color(0xFFB48FE0), // purple
  Color(0xFFE07A5F), // red
];

/// What screens call a machine that can't be reached: the service's word
/// (node.AwayWord; a test keeps the two the same).
const machineAwayWord = 'out of reach';

/// A greyed letter (its machine is out of reach): the deck's rule colour,
/// with muted ink.
const machineOffFill = Color(0xFF3B3A36);
const machineOffInk = Color(0xFF9A968C);

Color machineColorOf(int n) =>
    n >= 0 && n < machinePalette.length ? machinePalette[n] : machinePalette[0];

/// The machines the agents run on, from the agents themselves.
extension AgentsMachines on AgentsState {
  /// More than one machine: only then do screens show machines, so a deck
  /// of one looks as it always did.
  bool get multiMachine => agents.any((a) => a.machineTag.isNotEmpty);

  /// Every machine with agents here, sorted by name.
  List<String> get machineNames => ({
    for (final a in agents)
      if (a.machine.isNotEmpty) a.machine,
  }.toList()..sort());

  /// The colour the service gave [name].
  int machineColor(String name) {
    for (final a in agents) {
      if (a.machine == name) return a.machineColor;
    }
    return 0;
  }

  /// False once [name]'s agents are its last known state.
  bool machineReachable(String name) =>
      !agents.any((a) => a.machine == name && a.gone);
}

/// A machine's letter on its colour: its name's first letter, greyed when
/// [off] (out of reach).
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
  final double size;

  @override
  Widget build(BuildContext context) => Container(
    width: size,
    height: size,
    alignment: Alignment.center,
    color: off ? machineOffFill : machineColorOf(color),
    child: Text(
      name.isEmpty ? '?' : name.characters.first.toUpperCase(),
      style: DeckHud.rm(
        size * 0.62,
        off ? machineOffInk : DeckHud.bg,
        weight: 700,
      ).copyWith(height: 1),
    ),
  );
}
