/// An agent as the `agentctl serve` protocol v1 sends it (docs/protocol.md):
/// its status, prompt, activity and subagents. Parsing is defensive: a
/// missing or mistyped field degrades to an empty value, it never throws past
/// `AgentsState.fromJson`.
library;

import 'account.dart';
import 'hat.dart';
import 'json.dart';
import 'pet.dart';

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
    key: jsonStr(j['key']),
    label: jsonStr(j['label']),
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
    id: jsonStr(j['id']),
    kind: switch (j['kind']) {
      'permission' => PromptKind.permission,
      'question' => PromptKind.question,
      _ => PromptKind.input,
    },
    title: jsonStr(j['title']),
    detail: jsonStr(j['detail']),
    context: jsonStr(j['context']),
    options: [
      for (final o in (j['options'] is List ? j['options'] as List : const []))
        if (jsonMap(o) case final m?) AgentOption.fromJson(m),
    ],
  );
}

class AgentActivity {
  const AgentActivity({required this.tool, required this.detail});

  final String tool;
  final String detail;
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
    id: jsonStr(j['id']),
    title: jsonStr(j['title']),
    type: jsonStr(j['type']),
    tool: jsonStr(j['tool']),
  );
}

/// The spots of the "Needs you" grid: 4 x 4. [Agent.attentionSlot] is one
/// of them, or 0.
const needsYouSpots = 16;

class Agent {
  const Agent({
    required this.id,
    required this.slot,
    this.attentionSlot = 0,
    required this.title,
    this.aiTitle = '',
    this.tool = 'claude',
    required this.status,
    this.statusWord = '',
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
    this.machineColor = 0,
    this.reachable = true,
  });

  final String id;
  final int slot;

  /// Its spot on the "Needs you" grid, 1..[needsYouSpots] (4 x 4, by rows),
  /// or 0 when it isn't there. The service decides it, so every screen shows
  /// the same.
  final int attentionSlot;
  final String title;
  final String aiTitle;

  /// claude | codex | gemini | shell
  final String tool;
  final AgentStatus status;

  /// The status as the service wrote it ("paused"): what the deck shows for
  /// a status it doesn't know yet ([AgentStatus.unknown]).
  final String statusWord;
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

  /// Multi-machine: the machine it runs on ("" on a deck of one machine).
  final String machine;

  /// That machine's tag when it is another machine (its id is
  /// `<id>@<tag>`); "" for this machine's own agents.
  final String machineTag;

  /// That machine's colour, 0 to 7, as the service gives it (the same on
  /// every machine and screen).
  final int machineColor;

  /// False while its machine is out of reach: what it shows is its last
  /// known state. Always true for this machine's own agents.
  final bool reachable;

  /// It runs on another machine.
  bool get remote => machineTag.isNotEmpty;

  static Agent fromJson(Map<String, dynamic> j) {
    final act = jsonMap(j['activity']);
    final wait = jsonMap(j['waiting']);
    final err = jsonMap(j['error']);
    final tokens = jsonMap(j['tokens']) ?? const {};
    final ctx = jsonMap(j['context']) ?? const {};
    return Agent(
      id: jsonStr(j['id']),
      slot: jsonInt(j['slot']),
      attentionSlot: jsonInt(j['attentionSlot']),
      title: jsonStr(j['title']),
      aiTitle: jsonStr(j['aiTitle']),
      tool: jsonStr(j['tool']),
      status: _status(j['status']),
      statusWord: jsonStr(j['status']),
      statusSince: jsonTime(j['statusSince']),
      cwd: jsonStr(j['cwd']),
      folder: jsonStr(j['folder']),
      branch: jsonStr(j['branch']),
      model: jsonStr(j['model']),
      modelLabel: jsonStr(j['modelLabel']),
      activity: act == null
          ? null
          : AgentActivity(
              tool: jsonStr(act['tool']),
              detail: jsonStr(act['detail']),
            ),
      lastPrompt: jsonStr(j['lastPrompt']),
      lastAnswer: jsonStr(j['lastAnswer']),
      lastAnswerAt: jsonTime(j['lastAnswerAt']),
      waiting: wait == null ? null : AgentPrompt.fromJson(wait),
      errorMessage: err == null ? null : jsonStr(err['message']),
      tokensInput: jsonInt(tokens['input']),
      tokensOutput: jsonInt(tokens['output']),
      cacheRead: jsonInt(tokens['cacheRead']),
      cacheWrite: jsonInt(tokens['cacheWrite']),
      contextUsed: jsonInt(ctx['used']),
      contextWindow: jsonInt(ctx['window']),
      costUsd: jsonDouble(j['costUsd']),
      turns: jsonInt(j['turns']),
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
      queued: jsonInt(j['queued']),
      startedAt: jsonTime(j['startedAt']),
      updatedAt: jsonTime(j['updatedAt']),
      lastActive: jsonTime(j['lastActive']),
      outUntil: jsonTime(j['outUntil']),
      machine: jsonStr(j['machine']),
      machineTag: jsonStr(j['machineTag']),
      machineColor: jsonInt(j['machineColor']),
      // An older service doesn't send it: everything it sends is here.
      reachable: j['reachable'] != false,
    );
  }

  /// Blocked on the user with a prompt to show.
  bool get needsYou => status == AgentStatus.waiting;

  /// Context fill, 0..1 (0 when the window is unknown).
  double get contextFraction =>
      contextWindow <= 0 ? 0 : (contextUsed / contextWindow).clamp(0.0, 1.0);

  int get contextPercent => (contextFraction * 100).round();
}
