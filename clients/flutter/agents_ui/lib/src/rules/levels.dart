/// A pet's levels, as the API gives them: where the current level started
/// ([AgentPet.levelFrom]), where the next one is ([AgentPet.nextAt]), and
/// how far along it is. Pure functions on the model, no widgets.
///
/// The service owns the numbers (they can be changed in its config.json).
/// Three of them are still written here too, for an older service that
/// sends no `levelFrom` or `nextAt`, and for the stage path on the pet's
/// page; each matches backend/internal/domain/pets:
///
/// - [petLevelAt]'s 50k and 1.25: `FirstLevel` and `Growth`, the defaults;
/// - [petStageLevel]: `StageOf`, the level each stage starts at;
/// - `petMaxHearts` (in the model): `MaxHearts`.
library;

import '../data/model/pet.dart';

/// The level each stage starts at (the service's `StageOf`).
const petStageLevel = {
  'egg': 0,
  'baby': 1,
  'kid': 5,
  'grown': 10,
  'strong': 20,
  'mighty': 30,
  'legend': 40,
};

/// Tokens for level 1 and the step to the next one, when the service sends
/// no numbers of its own: its defaults.
const _firstLevel = 50000;
const _step = 1.25;

/// The tokens eaten that reach level [n], as the service counts them by
/// default: level 1 at 50k, each next one at 1.25 times the one before.
int petLevelAt(int n) => n < 1 ? 0 : (_firstLevel * _pow(_step, n - 1)).round();

double _pow(double b, int e) {
  var r = 1.0;
  for (var i = 0; i < e; i++) {
    r *= b;
  }
  return r;
}

/// A pet's level span and progress, from the numbers the API sent.
extension PetLevels on AgentPet {
  /// Where the current level started and where the next one is, in tokens.
  (int, int) get levelSpan {
    final from = levelFrom ?? petLevelAt(level);
    final to = nextAt > 0 ? nextAt : petLevelAt(level + 1);
    return (from, to);
  }

  /// The tokens eaten that reach level [n] for this pet. The levels can be
  /// changed in the service's config.json, so they are worked out from its
  /// own numbers (as the web does): a hatched pet's [AgentPet.levelFrom] and
  /// [AgentPet.nextAt] give the step, an egg's [AgentPet.nextAt] the first
  /// level.
  int levelAt(int n) {
    if (n < 1) return 0;
    var first = _firstLevel.toDouble(), step = _step;
    final from = levelFrom ?? 0;
    if (level >= 1 && from > 0 && nextAt > from) {
      step = nextAt / from;
      first = from / _pow(step, level - 1);
    } else if (level == 0 && nextAt > 0) {
      first = nextAt.toDouble();
    }
    return (first * _pow(step, n - 1)).round();
  }

  /// How far it is to the next level, 0..1.
  double get progress {
    final (from, to) = levelSpan;
    if (to <= from) return 0;
    return ((ate - from) / (to - from)).clamp(0.0, 1.0);
  }
}
