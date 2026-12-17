/// The status words: a tile's second line and the agent page's pill
/// (docs/ui-concepts.md, "status words"). The web says the same
/// (rules/words.js); testdata/ui/words.json holds what each fixture agent
/// shows, and both stacks' tests check against it.
library;

import '../data/model/agent.dart';
import '../data/model/state.dart';
import 'formats.dart';

/// A tool's short verb: "edit", "web", "agent"; "thinking" with no tool.
String toolVerb(String tool) {
  final t = tool.toLowerCase();
  return switch (t) {
    '' => 'thinking',
    'todowrite' => 'plan',
    'multiedit' || 'notebookedit' => 'edit',
    'webfetch' => 'web',
    'websearch' => 'search',
    'task' => 'agent',
    'compact' => 'compacting',
    _ => t,
  };
}

/// The tile's second line, by status.
String agentMetaLine(Agent a, AgentsState state, [DateTime? localNow]) {
  final since = shortDuration(state.inStatus(a, localNow));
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
          : toolVerb(a.activity?.tool ?? '');
      return '$verb · ${a.contextPercent}% ctx';
    case AgentStatus.waiting:
      final p = a.waiting;
      if (p == null) return 'needs you';
      switch (p.kind) {
        case PromptKind.permission:
          // "Run command · make": what comes before the first "·".
          final what = p.context.split('·').first.trim().toLowerCase();
          return what.isEmpty ? 'allow?' : 'allow $what?';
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
      return 'done · $since ago';
    case AgentStatus.unknown:
      return a.statusWord;
    case AgentStatus.error:
      final m = a.errorMessage ?? '';
      return m.isEmpty ? 'error' : m;
    case AgentStatus.starting:
      return 'starting';
    case AgentStatus.exited:
      if (a.lost) return 'lost with tmux';
      return a.resumable ? 'ended · resumable' : 'exited · $since ago';
  }
}

/// Status pill text ("running · 38m", "needs you · 2m").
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
    AgentStatus.idle => 'idle · $t',
    AgentStatus.unknown => a.statusWord,
    AgentStatus.error => 'error · $t',
    AgentStatus.starting => 'starting · $t',
    AgentStatus.exited => a.lost ? 'lost with tmux · $t' : 'exited · $t',
  };
}
