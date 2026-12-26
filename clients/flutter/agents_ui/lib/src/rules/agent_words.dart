import '../data/model/agent.dart';

/// The one label for raising an agent's terminal, the same on every screen
/// and every deck (the desk panel, the menu bar, the boards, the browser):
/// "open in terminal"; "open in codex" for a Codex app thread and
/// "open in `app`" for an agent in another app. Pressed: "opened".
String openLabel(Agent a) => a.codexThread
    ? 'open in codex'
    : a.inApp
    ? 'open in ${a.app}'
    : 'open in terminal';

/// "3 subagents", "1 subagent".
String subagentCount(int n) => '$n subagent${n == 1 ? '' : 's'}';

/// A prompt as people read it: the wrappers tools put round pasted text
/// and messages (`<pasted_content id="...">`, `<agent-message ...>`: tags
/// whose names have a "-" or "_") are left out, spaces folded.
String readablePrompt(String s) => s
    .replaceAll(RegExp(r'</?[a-zA-Z]+[-_][a-zA-Z_-]*(\s[^>]*)?>'), ' ')
    .replaceAll(RegExp(r'\s+'), ' ')
    .trim();

/// First letter up: "run this command?" -> "Run this command?".
String sentenceCase(String s) =>
    s.isEmpty ? s : s[0].toUpperCase() + s.substring(1);

/// "1,040,000".
String groupedNumber(int n) {
  final s = n.abs().toString();
  final b = StringBuffer(n < 0 ? '-' : '');
  for (var i = 0; i < s.length; i++) {
    if (i > 0 && (s.length - i) % 3 == 0) b.write(',');
    b.write(s[i]);
  }
  return b.toString();
}

/// What "continue on [account]" does, from the user's side.
String handoffNote(Agent a, String account) => a.external
    ? 'starts a copy in $account, this terminal keeps running'
    : 'stops it, continues in $account';
