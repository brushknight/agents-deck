/// The status words: a tile's second line and the agent page's pill
/// (docs/ui-concepts.md, "status words").
library;

import '../data/model/agent.dart';
import '../data/model/state.dart';
import 'formats.dart';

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
