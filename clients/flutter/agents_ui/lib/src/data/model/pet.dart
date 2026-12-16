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

/// What a pet's mood is called on screen.
const petMoodNames = {
  'fed': 'fed',
  'hungry': 'hungry',
  'weak': 'weak',
  'asleep': 'hibernating',
};

/// A pet's full hearts.
const petMaxHearts = 4;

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
