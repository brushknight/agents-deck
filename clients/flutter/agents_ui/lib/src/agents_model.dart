/// Data model for the agents app: the `agentctl serve` protocol v1 types
/// (agents-terminal docs/protocol.md) plus the display helpers the tiles and
/// detail screens share. Parsing is defensive — a missing or mistyped field
/// degrades to an empty value, it never throws past [AgentsState.fromJson].
library;

import 'dart:convert';

/// Agent lifecycle as reported by the daemon. [unknown] covers statuses a
/// newer daemon may add; it renders like [idle].
enum AgentStatus { starting, running, waiting, idle, error, exited, unknown }

AgentStatus _status(Object? v) => switch (v) {
  'starting' => AgentStatus.starting,
  'running' => AgentStatus.running,
  'waiting' => AgentStatus.waiting,
  'idle' => AgentStatus.idle,
  'error' => AgentStatus.error,
  'exited' => AgentStatus.exited,
  _ => AgentStatus.unknown,
};

/// What a waiting agent is blocked on.
enum PromptKind { permission, question, input }

String _str(Object? v) => v is String ? v : '';
int _int(Object? v) => v is num ? v.toInt() : 0;
double _dbl(Object? v) => v is num ? v.toDouble() : 0;
DateTime? _time(Object? v) => v is String ? DateTime.tryParse(v) : null;
Map<String, dynamic>? _map(Object? v) =>
    v is Map ? v.cast<String, dynamic>() : null;

class AgentOption {
  const AgentOption({
    required this.key,
    required this.label,
    this.primary = false,
    this.selected = false,
  });

  /// Sent back verbatim as the answer's `key`.
  final String key;
  final String label;
  final bool primary;

  /// Ticked: an answer picked so far on a pick-any question (sending its
  /// key again unticks it).
  final bool selected;

  static AgentOption fromJson(Map<String, dynamic> j) => AgentOption(
    key: _str(j['key']),
    label: _str(j['label']),
    primary: j['primary'] == true,
    selected: j['selected'] == true,
  );

  /// Question options arrive as "title — explanation"; the rows show the
  /// two parts on separate lines.
  (String, String) get titleAndSub {
    final i = label.indexOf(' — ');
    if (i < 0) return (label, '');
    return (label.substring(0, i), label.substring(i + 3));
  }
}

class AgentPrompt {
  const AgentPrompt({
    required this.id,
    required this.kind,
    required this.title,
    required this.detail,
    required this.context,
    required this.options,
  });

  /// Changes with every new prompt; echoed back with the answer so the
  /// daemon can refuse a stale one (409).
  final String id;
  final PromptKind kind;
  final String title;
  final String detail;
  final String context;
  final List<AgentOption> options;

  static AgentPrompt fromJson(Map<String, dynamic> j) => AgentPrompt(
    id: _str(j['id']),
    kind: switch (j['kind']) {
      'permission' => PromptKind.permission,
      'question' => PromptKind.question,
      _ => PromptKind.input,
    },
    title: _str(j['title']),
    detail: _str(j['detail']),
    context: _str(j['context']),
    options: [
      for (final o in (j['options'] is List ? j['options'] as List : const []))
        if (_map(o) case final m?) AgentOption.fromJson(m),
    ],
  );
}

class AgentActivity {
  const AgentActivity({required this.tool, required this.detail});

  final String tool;
  final String detail;

  /// Short lowercase verb for the tile meta line ("edit", "bash", "plan").
  String get verb {
    final t = tool.toLowerCase();
    return switch (t) {
      'todowrite' => 'plan',
      'multiedit' || 'notebookedit' => 'edit',
      'webfetch' => 'fetch',
      'websearch' => 'search',
      'compact' => 'compacting',
      _ => t,
    };
  }
}

/// One of an agent's subagents that is still working.
class AgentSubagent {
  const AgentSubagent({
    required this.id,
    required this.title,
    this.type = '',
    this.tool = '',
  });

  final String id;

  /// The task description it was given.
  final String title;

  /// Agent type (Explore, general-purpose, fork…).
  final String type;

  /// Tool of its latest call, for the mini critter's pose.
  final String tool;

  static AgentSubagent fromJson(Map<String, dynamic> j) => AgentSubagent(
    id: _str(j['id']),
    title: _str(j['title']),
    type: _str(j['type']),
    tool: _str(j['tool']),
  );
}

/// The pixel hat an agent wears, picked by its working folder (or by hand).

class AgentHat {
  const AgentHat({required this.shape, required this.color, this.auto = true});

  /// One of [hatShapes].
  final String shape;

  /// One of [hatColors].
  final String color;

  /// Picked by the daemon's hash of the folder, not by hand.
  final bool auto;

  static AgentHat? fromJson(Object? j) {
    if (j is! Map<String, dynamic>) return null;
    final shape = _str(j['shape']), color = _str(j['color']);
    if (shape.isEmpty) return null;
    return AgentHat(shape: shape, color: color, auto: j['auto'] == true);
  }

  @override
  bool operator ==(Object other) =>
      other is AgentHat &&
      other.shape == shape &&
      other.color == color &&
      other.auto == auto;

  @override
  int get hashCode => Object.hash(shape, color, auto);
}

/// Every hat shape, in the daemon's order.
const hatShapes = [
  'hard hat',
  'cap',
  'beanie',
  'helmet',
  'wizard',
  'beret',
  'chef',
  'crown',
  'headphones',
  'propeller',
  'top hat',
  'cowboy',
  'bandana',
];

/// The daemon's automatic hat for a working folder: FNV-1a 32 of the path
/// picks the shape and (from the next byte) the colour. The daemon sends the
/// hat itself; this mirrors it for demos and tests.
AgentHat autoHatFor(String folder) {
  var f = folder;
  while (f.length > 1 && f.endsWith('/')) {
    f = f.substring(0, f.length - 1);
  }
  var h = 0x811C9DC5;
  for (final b in utf8.encode(f)) {
    h ^= b;
    h = (h * 0x01000193) & 0xFFFFFFFF;
  }
  return AgentHat(
    shape: hatShapes[h % hatShapes.length],
    color: hatColors[(h >> 8) % hatColors.length],
  );
}

/// A Claude Code account (its own config folder, e.g. personal and work).
/// Agents carry theirs only while more than one is set up.
class AgentAccount {
  const AgentAccount({
    required this.name,
    required this.color,
    this.isDefault = false,
  });

  final String name;

  /// One of [hatColors].
  final String color;

  /// New agents start in it (`GET /v1/accounts` only).
  final bool isDefault;

  static AgentAccount? fromJson(Object? j) {
    if (j is! Map<String, dynamic>) return null;
    final name = _str(j['name']);
    if (name.isEmpty) return null;
    return AgentAccount(
      name: name,
      color: _str(j['color']),
      isDefault: j['default'] == true,
    );
  }

  @override
  bool operator ==(Object other) =>
      other is AgentAccount &&
      other.name == name &&
      other.color == color &&
      other.isDefault == isDefault;

  @override
  int get hashCode => Object.hash(name, color, isDefault);
}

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
    final stage = _str(m['stage']);
    final mood = _str(m['mood']);
    return AgentPet(
      name: _str(m['name']),
      stage: stage.isEmpty ? 'egg' : stage,
      level: _int(m['level']),
      ate: _int(m['ate']),
      nextAt: _int(m['nextAt']),
      hearts: _int(m['hearts']).clamp(0, petMaxHearts),
      mood: mood.isEmpty ? 'fed' : mood,
      hatchedAt: _time(m['hatchedAt']),
      ready: m['ready'] == true,
      levelFrom: m['levelFrom'] is num ? _int(m['levelFrom']) : null,
      hat: AgentHat.fromJson(_map(m['hat'])),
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

/// Every hat colour (never the status orange).
const hatColors = [
  'teal',
  'blue',
  'yellow',
  'green',
  'purple',
  'pink',
  'sky',
  'ink',
];

class Agent {
  const Agent({
    required this.id,
    required this.slot,
    this.attentionSlot = 0,
    required this.title,
    this.aiTitle = '',
    this.tool = 'claude',
    required this.status,
    this.statusSince,
    this.cwd = '',
    this.folder = '',
    this.branch = '',
    this.model = '',
    this.modelLabel = '',
    this.activity,
    this.lastPrompt = '',
    this.lastAnswer = '',
    this.lastAnswerAt,
    this.waiting,
    this.errorMessage,
    this.tokensInput = 0,
    this.tokensOutput = 0,
    this.cacheRead = 0,
    this.cacheWrite = 0,
    this.contextUsed = 0,
    this.contextWindow = 0,
    this.costUsd = 0,
    this.turns = 0,
    this.focused = false,
    this.attached = false,
    this.resumable = false,
    this.lost = false,
    this.unseen = false,
    this.external = false,
    this.app = '',
    this.subagents = const [],
    this.queued = 0,
    this.hat,
    this.account,
    this.pet,
    this.startedAt,
    this.updatedAt,
    this.lastActive,
    this.outUntil,
    this.machine = '',
    this.machineTag = '',
    this.reachable = true,
    this.machineColor = 0,
  });

  final String id;
  final int slot;

  /// Its spot on the "Needs you" grid, 1..16 (4 x 4, by rows), or 0 when it
  /// isn't there. The service decides it, so every screen shows the same.
  final int attentionSlot;
  final String title;
  final String aiTitle;

  /// claude | codex | gemini | shell
  final String tool;
  final AgentStatus status;
  final DateTime? statusSince;
  final String cwd;
  final String folder;
  final String branch;
  final String model;
  final String modelLabel;
  final AgentActivity? activity;
  final String lastPrompt;

  /// Its reply that ended its latest finished turn, as plain text ("" until
  /// it has one), and when it gave it.
  final String lastAnswer;
  final DateTime? lastAnswerAt;

  /// The agent's page shows [lastAnswer] in place of [lastPrompt]: once it
  /// has finished (idle) or ended, and has an answer.
  bool get showsAnswer =>
      lastAnswer.isNotEmpty &&
      (status == AgentStatus.idle || status == AgentStatus.exited);

  /// Set only while [status] is waiting.
  final AgentPrompt? waiting;

  /// Set only while [status] is error.
  final String? errorMessage;
  final int tokensInput;
  final int tokensOutput;
  final int cacheRead;
  final int cacheWrite;
  final int contextUsed;
  final int contextWindow;
  final double costUsd;
  final int turns;

  /// Its terminal is the front iTerm tab on the Mac.
  final bool focused;
  final bool attached;

  /// Exited Claude agent the daemon can bring back on its conversation.
  final bool resumable;

  /// Ended with the tmux server (crash, reboot), not by itself: the daemon
  /// can bring it back (`agentctl restore`, or resume on its card).
  final bool lost;

  /// Finished a turn you haven't looked at yet: "hungry" until you focus its
  /// terminal (review the result) or give it a new prompt.
  final bool unseen;

  /// Mirrored from another app (a Codex app thread): view and open only.
  final bool external;

  /// Subagents still working, oldest first.
  final List<AgentSubagent> subagents;

  /// Prompts waiting to be typed in once its turn ends (sent with
  /// `"mode": "queue"`).
  final int queued;

  /// The pixel hat for its working folder; null = none.
  final AgentHat? hat;

  /// The Claude account it runs in; null while only one is set up.
  final AgentAccount? account;

  /// Its pet; null while Agent pets is off (or from an older service).
  final AgentPet? pet;

  /// The app an external agent runs in ("orca", "herdr"), or "" for
  /// agentctl's own and plain mirrors.
  final String app;

  /// An agent running in another app (Orca, herdr): focus opens its terminal
  /// there, and answer and interrupt work from the deck.
  bool get inApp => app.isNotEmpty;

  /// A Codex app thread (view and open in the app only).
  bool get codexThread => external && tool == 'codex' && app.isEmpty;

  /// A Claude session started by hand in another terminal and added to the
  /// deck: watched (status, context, cost), answered in its own terminal.
  bool get watched => external && tool == 'claude' && app.isEmpty;

  /// A Claude agent whose conversation can continue in another account
  /// (`POST /v1/agents/{id}/handoff`): the deck's own, or one watched in a
  /// terminal or in Orca (a copy starts on the deck).
  bool get canHandoff => account != null && tool == 'claude' && !codexThread;

  /// Idle with an unreviewed result.
  bool get hungry => unseen && status == AgentStatus.idle;
  final DateTime? startedAt;
  final DateTime? updatedAt;

  /// Its latest message sent or received; null while the deck doesn't know.
  final DateTime? lastActive;

  /// Its account (or, for a per-model limit, its model) is out of usage
  /// until then; null when it isn't.
  final DateTime? outUntil;

  /// Multi-machine: the machine it runs on ("" on a deck of one), its tag
  /// (set only for another machine's agent: its id is `<id>@<tag>`), whether
  /// that machine can be reached now (false: this is its last known state,
  /// shown grey) and the machine's colour, 0..7 (see machines.dart).
  final String machine;
  final String machineTag;
  final bool reachable;
  final int machineColor;

  /// Its machine is out of reach.
  bool get gone => !reachable;

  static Agent fromJson(Map<String, dynamic> j) {
    final act = _map(j['activity']);
    final wait = _map(j['waiting']);
    final err = _map(j['error']);
    final tokens = _map(j['tokens']) ?? const {};
    final ctx = _map(j['context']) ?? const {};
    return Agent(
      id: _str(j['id']),
      slot: _int(j['slot']),
      attentionSlot: _int(j['attentionSlot']),
      title: _str(j['title']),
      aiTitle: _str(j['aiTitle']),
      tool: _str(j['tool']),
      status: _status(j['status']),
      statusSince: _time(j['statusSince']),
      cwd: _str(j['cwd']),
      folder: _str(j['folder']),
      branch: _str(j['branch']),
      model: _str(j['model']),
      modelLabel: _str(j['modelLabel']),
      activity: act == null
          ? null
          : AgentActivity(tool: _str(act['tool']), detail: _str(act['detail'])),
      lastPrompt: _str(j['lastPrompt']),
      lastAnswer: _str(j['lastAnswer']),
      lastAnswerAt: _time(j['lastAnswerAt']),
      waiting: wait == null ? null : AgentPrompt.fromJson(wait),
      errorMessage: err == null ? null : _str(err['message']),
      tokensInput: _int(tokens['input']),
      tokensOutput: _int(tokens['output']),
      cacheRead: _int(tokens['cacheRead']),
      cacheWrite: _int(tokens['cacheWrite']),
      contextUsed: _int(ctx['used']),
      contextWindow: _int(ctx['window']),
      costUsd: _dbl(j['costUsd']),
      turns: _int(j['turns']),
      focused: j['focused'] == true,
      attached: j['attached'] == true,
      resumable: j['resumable'] == true,
      lost: j['lost'] == true,
      unseen: j['unseen'] == true,
      external: j['external'] == true,
      app: j['app'] is String ? j['app'] as String : '',
      hat: AgentHat.fromJson(j['hat']),
      account: AgentAccount.fromJson(j['account']),
      pet: AgentPet.fromJson(j['pet']),
      subagents: [
        if (j['subagents'] case final List l)
          for (final x in l)
            if (x is Map<String, dynamic>) AgentSubagent.fromJson(x),
      ],
      queued: _int(j['queued']),
      startedAt: _time(j['startedAt']),
      updatedAt: _time(j['updatedAt']),
      lastActive: _time(j['lastActive']),
      outUntil: _time(j['outUntil']),
      machine: _str(j['machine']),
      machineTag: _str(j['machineTag']),
      reachable: j['reachable'] != false,
      machineColor: _int(j['machineColor']),
    );
  }

  /// Blocked on the user with a prompt to show (not while its machine is
  /// out of reach: an answer couldn't reach it).
  bool get needsYou => status == AgentStatus.waiting && reachable;

  /// Context fill, 0..1 (0 when the window is unknown).
  double get contextFraction =>
      contextWindow <= 0 ? 0 : (contextUsed / contextWindow).clamp(0.0, 1.0);

  int get contextPercent => (contextFraction * 100).round();
}

class AgentsServer {
  const AgentsServer({this.name = '', this.version = '', this.time});

  final String name;
  final String version;
  final DateTime? time;
}

/// One full `state` event. The daemon sends the whole fleet every time
/// (no deltas), so this is also the unit of UI updates.
/// This screen's part in the magic trick (docs/features.md): the giver (its
/// agents are taken) or the receiver, whether they are taken now, and the
/// corners its tiles fly in from ([arrive]) and out to ([leave]): top-left,
/// top-right, bottom-left or bottom-right.
class AgentsMagic {
  const AgentsMagic({
    required this.role,
    required this.taken,
    required this.arrive,
    required this.leave,
  });

  final String role; // giver | receiver
  final bool taken;
  final String arrive, leave;

  bool get giver => role == 'giver';
}

/// One limit of an account's usage: the week, one model's week (known
/// once it is hit), a spend limit or a Codex bucket (docs/protocol.md,
/// "Usage limits").
class LimitWindow {
  const LimitWindow({
    required this.id,
    required this.label,
    this.model = '',
    required this.used,
    this.resetsAt,
    this.level = 'ok',
    this.hit = false,
    this.reset = false,
    this.hidden = false,
  });

  final String id, label, model;

  /// Percent used (a spend limit can pass 100).
  final int used;
  final DateTime? resetsAt;

  /// ok (under 80) | near (from 80) | low (from 95) | out (100, or hit).
  final String level;
  final bool hit;

  /// Reset since the tool's last report: [used] is not known now.
  final bool reset;

  /// Kept for the record, not shown (the 5-hour window).
  final bool hidden;

  bool get out => level == 'out' && !reset;
  bool get hot => !reset && level != 'ok';

  static LimitWindow fromJson(Map<String, dynamic> j) => LimitWindow(
    id: _str(j['id']),
    label: _str(j['label']),
    model: _str(j['model']),
    used: _int(j['used']),
    resetsAt: _time(j['resetsAt']),
    level: j['level'] is String ? j['level'] as String : 'ok',
    hit: j['hit'] == true,
    reset: j['reset'] == true,
    hidden: j['hidden'] == true,
  );
}

/// One account's usage limits in one tool, as Claude Code or Codex last
/// reported them (direct use only).
class AgentLimits {
  const AgentLimits({
    required this.tool,
    this.account = '',
    this.plan = '',
    this.level = 'ok',
    this.asOf,
    this.windows = const [],
  });

  final String tool; // claude | codex
  final String account; // "" with one account, and for Codex
  final String plan;
  final String level;
  final DateTime? asOf;
  final List<LimitWindow> windows;

  /// The windows to show: the week first, a model's week once hit.
  List<LimitWindow> get shown => [
    for (final w in windows)
      if (!w.hidden) w,
  ];

  /// "work", "claude" (one account) or "codex".
  String get name =>
      tool == 'codex' ? 'codex' : (account.isEmpty ? 'claude' : account);

  /// "all models · week", "fable · week", "week".
  String labelOf(LimitWindow w) {
    if (w.model.isNotEmpty) return '${w.model} · week';
    if (tool == 'claude' && w.id == 'seven_day') return 'all models · week';
    return w.label;
  }

  static AgentLimits fromJson(Map<String, dynamic> j) => AgentLimits(
    tool: _str(j['tool']),
    account: _str(j['account']),
    plan: _str(j['plan']),
    level: j['level'] is String ? j['level'] as String : 'ok',
    asOf: _time(j['asOf']),
    windows: [
      if (j['windows'] case final List l)
        for (final w in l)
          if (_map(w) case final m?) LimitWindow.fromJson(m),
    ],
  );
}

/// When a limit comes back, short: "16:40" today, "thu 09:00" within the
/// week, "26 nov" later (local time).
String resetText(DateTime t, [DateTime? now]) {
  const days = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'];
  const months = [
    'jan',
    'feb',
    'mar',
    'apr',
    'may',
    'jun',
    'jul',
    'aug',
    'sep',
    'oct',
    'nov',
    'dec',
  ];
  final l = t.toLocal();
  final n = (now ?? DateTime.now()).toLocal();
  String two(int v) => v.toString().padLeft(2, '0');
  final hm = '${two(l.hour)}:${two(l.minute)}';
  if (l.year == n.year && l.month == n.month && l.day == n.day) return hm;
  if (l.difference(n) < const Duration(hours: 156)) {
    return '${days[l.weekday - 1]} $hm';
  }
  return '${l.day} ${months[l.month - 1]}';
}

class AgentsState {
  AgentsState({
    required this.server,
    required List<Agent> agents,
    this.magic,
    this.limits = const [],
    DateTime? receivedAt,
  }) : agents = List.unmodifiable(
         [...agents]..sort((a, b) => a.slot.compareTo(b.slot)),
       ),
       receivedAt = receivedAt ?? DateTime.now();

  /// Each account's usage limits (empty: nothing reported yet, or an older
  /// service). Only the sets with something to show.
  final List<AgentLimits> limits;

  /// The limits of [a]'s account in its tool, if any were reported.
  AgentLimits? limitsOf(Agent a) {
    final name = a.account?.name ?? '';
    for (final l in limits) {
      if (l.tool == a.tool && l.account == name) return l;
    }
    return null;
  }

  /// The account and window closest to running out (its week; a model's
  /// week counts less, the other models still work); null without limits.
  (AgentLimits, LimitWindow)? get worstLimit {
    const rank = {'ok': 0, 'near': 1, 'low': 2, 'out': 3};
    (AgentLimits, LimitWindow)? best;
    for (final l in limits) {
      for (final w in l.shown) {
        if (w.model.isNotEmpty) continue;
        final r = w.reset ? 0 : rank[w.level] ?? 0;
        final b = best == null
            ? -1
            : (best.$2.reset ? 0 : rank[best.$2.level] ?? 0);
        if (best == null || r > b || (r == b && w.used > best.$2.used)) {
          best = (l, w);
        }
      }
    }
    return best;
  }

  /// When [a] can run again, while its account or model is out of usage.
  DateTime? outUntil(Agent a, [DateTime? localNow]) {
    final t = a.outUntil;
    if (t == null || !t.isAfter(serverNow(localNow))) return null;
    return t;
  }

  final AgentsServer server;

  /// This screen's part in the magic trick; null: none, or it is off.
  final AgentsMagic? magic;

  /// Ordered by slot.
  final List<Agent> agents;

  /// Local clock when this state arrived; with [AgentsServer.time] it maps
  /// the daemon's timestamps onto the panel clock (the two may disagree).
  final DateTime receivedAt;

  /// Throws [FormatException] when the payload isn't a state object at all.
  static AgentsState fromJson(Object? json, {DateTime? receivedAt}) {
    final j = _map(json);
    if (j == null || j['agents'] is! List) {
      throw const FormatException('not an agents state');
    }
    final s = _map(j['server']) ?? const {};
    final m = _map(j['magic']);
    return AgentsState(
      limits: [
        if (j['limits'] case final List l)
          for (final x in l)
            if (_map(x) case final lm?)
              if (AgentLimits.fromJson(lm) case final lim
                  when lim.shown.isNotEmpty)
                lim,
      ],
      magic: m == null
          ? null
          : AgentsMagic(
              role: _str(m['role']),
              taken: m['taken'] == true,
              arrive: _str(m['arrive']),
              leave: _str(m['leave']),
            ),
      server: AgentsServer(
        name: _str(s['name']),
        version: _str(s['version']),
        time: _time(s['time']),
      ),
      agents: [
        for (final a in j['agents'] as List)
          if (_map(a) case final m?) Agent.fromJson(m),
      ],
      receivedAt: receivedAt,
    );
  }

  Agent? byId(String id) {
    for (final a in agents) {
      if (a.id == id) return a;
    }
    return null;
  }

  int get waitingCount => agents.where((a) => a.needsYou).length;

  /// "Now" on the daemon's clock: its timestamp at send time plus however
  /// long ago that was here. Falls back to the local clock.
  DateTime serverNow([DateTime? localNow]) {
    final now = localNow ?? DateTime.now();
    final t = server.time;
    if (t == null) return now;
    return t.add(now.difference(receivedAt));
  }

  /// "last active 3h ago" for [a], or "" while the deck doesn't know.
  String lastActiveText(Agent a, [DateTime? localNow]) {
    final ago = agoText(a.lastActive, localNow);
    return ago.isEmpty ? '' : 'last active $ago';
  }

  /// "answered 3m ago" for [a]'s last answer, or "" when it has none.
  String answeredText(Agent a, [DateTime? localNow]) {
    final ago = agoText(a.lastAnswerAt, localNow);
    return ago.isEmpty ? '' : 'answered $ago';
  }

  /// "just now", "12m ago", "3h ago", "2d ago" for [at]; "" for null.
  String agoText(DateTime? at, [DateTime? localNow]) {
    if (at == null) return '';
    final d = serverNow(localNow).difference(at);
    if (d.inMinutes < 1) return 'just now';
    if (d.inHours < 1) return '${d.inMinutes}m ago';
    if (d.inHours < 48) return '${d.inHours}h ago';
    return '${d.inDays}d ago';
  }

  /// How long [a] has been in its current status (zero when unknown).
  Duration inStatus(Agent a, [DateTime? localNow]) {
    final since = a.statusSince;
    if (since == null) return Duration.zero;
    final d = serverNow(localNow).difference(since);
    return d.isNegative ? Duration.zero : d;
  }
}

// ---- display helpers -------------------------------------------------------

/// Compact counts: 900, 1.5k, 84k, 410k, 1m, 3.1m.
String compactCount(int n) {
  String fmt(double v, String unit) {
    final s = v < 10 ? v.toStringAsFixed(1) : v.round().toString();
    return '${s.endsWith('.0') ? s.substring(0, s.length - 2) : s}$unit';
  }

  if (n < 1000) return '$n';
  if (n < 999500) return fmt(n / 1000, 'k');
  return fmt(n / 1000000, 'm');
}

/// Short elapsed time: 45s, 12m, 3h, 2d.
String shortDuration(Duration d) {
  if (d.inMinutes < 1) return '${d.inSeconds}s';
  if (d.inHours < 1) return '${d.inMinutes}m';
  if (d.inDays < 1) return '${d.inHours}h';
  return '${d.inDays}d';
}

/// Home directory folded to `~` (macOS and Linux homes).
String tildePath(String path) {
  final m = RegExp(r'^/(?:Users|home)/[^/]+').firstMatch(path);
  return m == null ? path : '~${path.substring(m.end)}';
}

/// The tile's second line, by status.
String agentMetaLine(Agent a, AgentsState state, [DateTime? localNow]) {
  switch (a.status) {
    case AgentStatus.running:
      // Claude's turn is over and only its subagents work (the service sets
      // this activity line): "3 subagents", not the main thread at a tool.
      final n = a.subagents.length;
      final subsOnly =
          n > 0 &&
          RegExp(
            r'^\d+ subagents? working$',
          ).hasMatch(a.activity?.detail ?? '');
      final verb = subsOnly
          ? '$n subagent${n == 1 ? '' : 's'}'
          : a.activity?.verb;
      return '${verb == null || verb.isEmpty ? 'working' : verb}'
          ' · ${a.contextPercent}% ctx';
    case AgentStatus.waiting:
      final p = a.waiting;
      if (p == null) return 'needs you';
      switch (p.kind) {
        case PromptKind.permission:
          final word = p.context.trim().split(RegExp(r'[\s·]+')).first;
          return word.isEmpty ? 'allow?' : 'allow ${word.toLowerCase()}?';
        case PromptKind.question:
          return p.options.isEmpty
              ? 'question'
              : 'pick 1 of ${p.options.length}';
        case PromptKind.input:
          return 'needs input';
      }
    case AgentStatus.idle when a.hungry:
      return 'hungry · feed me';
    case AgentStatus.idle:
    case AgentStatus.unknown:
      return 'done · ${shortDuration(state.inStatus(a, localNow))} ago';
    case AgentStatus.error:
      final m = a.errorMessage ?? '';
      return m.isEmpty ? 'error' : m;
    case AgentStatus.starting:
      return 'starting';
    case AgentStatus.exited:
      if (a.lost) return 'lost with tmux';
      return a.resumable ? 'ended · resumable' : 'exited';
  }
}

/// Detail-screen status pill text ("running · 38m", "needs you · 2m").
String agentPillLabel(Agent a, AgentsState state, [DateTime? localNow]) {
  final t = shortDuration(state.inStatus(a, localNow));
  return switch (a.status) {
    AgentStatus.running => 'running · $t',
    AgentStatus.waiting =>
      a.waiting?.kind == PromptKind.question &&
              (a.waiting?.context.isNotEmpty ?? false)
          ? a.waiting!.context
          : 'needs you · $t',
    AgentStatus.idle when a.hungry => 'hungry · $t',
    AgentStatus.idle || AgentStatus.unknown => 'idle · $t',
    AgentStatus.error => 'error',
    AgentStatus.starting => 'starting · $t',
    AgentStatus.exited => a.lost ? 'lost with tmux · $t' : 'exited · $t',
  };
}

/// A Claude session started by hand in another terminal (`GET /v1/live`),
/// which can be added to the deck (watched).
class LiveSession {
  const LiveSession({
    required this.sessionId,
    required this.title,
    required this.folder,
    this.started,
    this.onBoard = false,
    this.background = false,
  });

  final String sessionId;
  final String title;
  final String folder;
  final DateTime? started;
  final bool onBoard;

  /// Runs without a terminal (`claude --bg`, or one the desktop app runs).
  final bool background;

  static LiveSession fromJson(Map<String, dynamic> j) => LiveSession(
    sessionId: _str(j['sessionId']),
    title: _str(j['title']),
    folder: _str(j['folder']),
    started: _time(j['started']),
    onBoard: j['onBoard'] == true,
    background: j['background'] == true,
  );
}
