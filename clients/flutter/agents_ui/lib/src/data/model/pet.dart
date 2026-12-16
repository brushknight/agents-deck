import 'hat.dart';
import 'json.dart';

/// The stages a pet grows through, from its level.
const petStages = ['egg', 'baby', 'kid', 'grown', 'strong', 'mighty', 'legend'];

/// What a stage is called on screen.
const petStageNames = {
  'egg': 'Egg',
  'baby': 'Baby',
  'kid': 'Kid',
  'grown': 'Grown-up',
  'strong': 'Strong',
  'mighty': 'Mighty',
  'legend': 'Legend',
};

/// The level each stage starts at.
const petStageLevel = {
  'egg': 0,
  'baby': 1,
  'kid': 5,
  'grown': 10,
  'strong': 20,
  'mighty': 30,
  'legend': 40,
};

/// What a pet's mood is called on screen.
const petMoodNames = {
  'fed': 'fed',
  'hungry': 'hungry',
  'weak': 'weak',
  'asleep': 'hibernating',
};

/// A pet's full hearts.
const petMaxHearts = 4;

/// The tokens eaten that reach level [n], as the service counts them: level
/// 1 at 50k, each next one at 1.25 times the one before.
int petLevelAt(int n) => n < 1 ? 0 : (50000 * _pow(1.25, n - 1)).round();

double _pow(double b, int e) {
  var r = 1.0;
  for (var i = 0; i < e; i++) {
    r *= b;
  }
  return r;
}

/// An agent's pet (`"pet"`, sent only while Agent pets is on): it hatches
/// from an egg and grows on the agent's tokens.
class AgentPet {
  const AgentPet({
    this.name = '',
    this.stage = 'egg',
    this.level = 0,
    this.ate = 0,
    this.nextAt = 0,
    this.hearts = 0,
    this.mood = 'fed',
    this.hatchedAt,
    this.ready = false,
    this.levelFrom,
    this.hat,
  });

  /// Made up when it hatches; "" while an egg.
  final String name;

  /// One of [petStages].
  final String stage;
  final int level;

  /// Tokens eaten, all time (input and output).
  final int ate;

  /// [ate] that reaches the next level.
  final int nextAt;

  /// 0..[petMaxHearts].
  final int hearts;

  /// fed | hungry | weak | asleep.
  final String mood;
  final DateTime? hatchedAt;

  /// An egg waiting to be seen: it wobbles.
  final bool ready;

  /// [ate] where the current level started; null from an older service.
  final int? levelFrom;

  /// Its own hat, from kid on; null before (or from an older service).
  final AgentHat? hat;

  bool get isEgg => stage == 'egg';

  /// What it is called: "Egg", "Kid", "Builder", "Strong Builder" (the
  /// builder is the only grown-up shape so far).
  String get kind => switch (stage) {
    'egg' || 'baby' || 'kid' => petStageNames[stage]!,
    'grown' => 'Builder',
    _ => '${petStageNames[stage] ?? stage} Builder',
  };

  /// Where the current level started and where the next one is, in tokens.
  (int, int) get levelSpan {
    final from = levelFrom ?? petLevelAt(level);
    final to = nextAt > 0 ? nextAt : petLevelAt(level + 1);
    return (from, to);
  }

  /// The tokens eaten that reach level [n] for this pet. The levels can be
  /// changed in the service's config.json, so they are worked out from its
  /// own numbers (as the web does): a hatched pet's [levelFrom] and [nextAt]
  /// give the step, an egg's [nextAt] the first level.
  int levelAt(int n) {
    if (n < 1) return 0;
    var first = 50000.0, step = 1.25;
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

  static AgentPet? fromJson(Object? j) {
    if (j is! Map) return null;
    final m = j.cast<String, dynamic>();
    final stage = jsonStr(m['stage']);
    final mood = jsonStr(m['mood']);
    return AgentPet(
      name: jsonStr(m['name']),
      stage: stage.isEmpty ? 'egg' : stage,
      level: jsonInt(m['level']),
      ate: jsonInt(m['ate']),
      nextAt: jsonInt(m['nextAt']),
      hearts: jsonInt(m['hearts']).clamp(0, petMaxHearts),
      mood: mood.isEmpty ? 'fed' : mood,
      hatchedAt: jsonTime(m['hatchedAt']),
      ready: m['ready'] == true,
      levelFrom: m['levelFrom'] is num ? jsonInt(m['levelFrom']) : null,
      hat: AgentHat.fromJson(jsonMap(m['hat'])),
    );
  }

  @override
  bool operator ==(Object other) =>
      other is AgentPet &&
      other.name == name &&
      other.stage == stage &&
      other.level == level &&
      other.ate == ate &&
      other.nextAt == nextAt &&
      other.hearts == hearts &&
      other.mood == mood &&
      other.hatchedAt == hatchedAt &&
      other.ready == ready &&
      other.levelFrom == levelFrom &&
      other.hat == hat;

  @override
  int get hashCode => Object.hash(
    name,
    stage,
    level,
    ate,
    nextAt,
    hearts,
    mood,
    hatchedAt,
    ready,
    levelFrom,
    hat,
  );
}
