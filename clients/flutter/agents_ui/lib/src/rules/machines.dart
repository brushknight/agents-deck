/// The machines of a multi-machine workspace, as the deck's agents carry
/// them (docs/protocol.md, Machines): plain Dart, no widgets. The web says
/// the same (static/rules/machines.js); testdata/ui/machines.json holds
/// what each fixture agent shows, and every stack's tests check it. A deck
/// of one machine shows none of this: everything starts with
/// [MachinesOf.multiMachine].
library;

import '../data/model/agent.dart';
import '../data/model/state.dart';

/// What every screen says for a machine that can't be reached: the
/// service's word (node.AwayWord; a Go test keeps testdata/ui/machines.json,
/// which this package's test reads, the same).
const machineAwayWord = 'out of reach';

/// A machine's letter on screen: the first of its name, upper case.
String machineLetterOf(String name) =>
    name.isEmpty ? '?' : name.substring(0, 1).toUpperCase();

/// One machine as the deck draws it: its name, colour and whether it can be
/// reached now.
class DeckMachine {
  const DeckMachine({
    required this.name,
    required this.color,
    required this.reachable,
  });

  final String name;
  final int color;
  final bool reachable;

  String get letter => machineLetterOf(name);
}

/// The machines, from the agents themselves.
extension MachinesOf on AgentsState {
  /// The deck has another machine's agents: only then do screens show
  /// machines, so a deck of one looks as it always did.
  bool get multiMachine => agents.any((a) => a.remote);

  /// Every machine with agents on the deck, by name; none on a deck of one.
  /// A machine is out of reach while its agents say so.
  List<DeckMachine> get machines {
    if (!multiMachine) return const [];
    final byName = <String, DeckMachine>{};
    for (final a in agents) {
      if (a.machine.isEmpty) continue;
      final had = byName[a.machine];
      byName[a.machine] = DeckMachine(
        name: a.machine,
        color: had?.color ?? machineColorIndex(a.machineColor),
        reachable: (had?.reachable ?? true) && a.reachable,
      );
    }
    return byName.values.toList()..sort((x, y) => x.name.compareTo(y.name));
  }

  /// The machines out of reach now, by name.
  List<String> get awayMachines => [
    for (final m in machines)
      if (!m.reachable) m.name,
  ];

  /// The machine [a] runs on, for its letter: null on a deck of one, or
  /// when the service didn't say.
  DeckMachine? machineOf(Agent a) => !multiMachine || a.machine.isEmpty
      ? null
      : DeckMachine(
          name: a.machine,
          color: machineColorIndex(a.machineColor),
          reachable: a.reachable,
        );
}

/// A machine's colour number as screens draw it: 0 to 7, anything else 0
/// (the web's colorOf and the boards do the same; [machineColorOf] draws it).
int machineColorIndex(int n) => n >= 0 && n < 8 ? n : 0;

/// Its machine is out of reach: the deck shows its last known state, grey,
/// and says so. It still counts in "Needs you" when it asks.
bool machineAway(Agent a) => !a.reachable;
