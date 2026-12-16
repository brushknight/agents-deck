// The Flutter deck's status words today, for every agent in
// testdata/ui/agents.json (at the repo root): the tile line (agentMetaLine)
// and the pill (agentPillLabel). They must match
// testdata/ui/words-flutter.json, which documents today's words next to the
// web's (words-web.json). See testdata/ui/README.md.
//
// After a deliberate change, write the file again with
//   UPDATE_WORDS=1 flutter test test/status_words_test.dart
import 'dart:convert';
import 'dart:io';

import 'package:agents_deck_ui/agents_deck_ui.dart';
import 'package:flutter_test/flutter_test.dart';

const _dir = '../../../testdata/ui';

void main() {
  test('the Flutter status words match testdata/ui/words-flutter.json', () {
    final fixture =
        jsonDecode(File('$_dir/agents.json').readAsStringSync())
            as Map<String, dynamic>;
    final serverTime = (fixture['server'] as Map<String, dynamic>)['time'];
    // The fixture's "now": the server's time, received this very moment.
    final now = DateTime.parse(serverTime as String);
    final s = AgentsState.fromJson(fixture, receivedAt: now);

    final agents = <String, Object?>{};
    for (final j in fixture['agents'] as List) {
      final id = (j as Map<String, dynamic>)['id'] as String;
      final a = s.byId(id)!;
      agents[id] = {
        'agentMetaLine': agentMetaLine(a, s, now),
        'agentPillLabel': agentPillLabel(a, s, now),
      };
    }
    final got = {'now': serverTime, 'agents': agents};

    final file = File('$_dir/words-flutter.json');
    if (Platform.environment['UPDATE_WORDS'] != null) {
      file.writeAsStringSync(
        '${const JsonEncoder.withIndent('  ').convert(got)}\n',
      );
    }
    final want = jsonDecode(file.readAsStringSync());
    expect(got, want);
  });
}
