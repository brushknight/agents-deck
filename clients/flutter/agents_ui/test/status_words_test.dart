// The Flutter deck's status words, for every agent in
// testdata/ui/agents.json (at the repo root): the tile line (agentMetaLine)
// and the pill (agentPillLabel). They must be the tile and pill in
// testdata/ui/words.json, word for word what the web says (the node test in
// clients/web/unit checks the web against the same file). See
// testdata/ui/README.md. A change to the words changes both stacks and
// words.json in one pull request.
import 'dart:convert';
import 'dart:io';

import 'package:agents_deck_ui/agents_deck_ui.dart';
import 'package:flutter_test/flutter_test.dart';

const _dir = '../../../testdata/ui';

void main() {
  test('the Flutter status words match testdata/ui/words.json', () {
    final fixture =
        jsonDecode(File('$_dir/agents.json').readAsStringSync())
            as Map<String, dynamic>;
    final serverTime = (fixture['server'] as Map<String, dynamic>)['time'];
    // The fixture's "now": the server's time, received this very moment.
    final now = DateTime.parse(serverTime as String);
    final s = AgentsState.fromJson(fixture, receivedAt: now);

    final want =
        (jsonDecode(File('$_dir/words.json').readAsStringSync())
                as Map<String, dynamic>)['agents']
            as Map<String, dynamic>;
    final got = <String, Object?>{};
    final wantTilePill = <String, Object?>{};
    for (final j in fixture['agents'] as List) {
      final id = (j as Map<String, dynamic>)['id'] as String;
      final a = s.byId(id)!;
      got[id] = {
        'tile': agentMetaLine(a, s, now),
        'pill': agentPillLabel(a, s, now),
      };
      final w = want[id] as Map<String, dynamic>?;
      wantTilePill[id] = w == null
          ? null
          : {'tile': w['tile'], 'pill': w['pill']};
    }
    expect(want.keys, got.keys, reason: 'words.json has every fixture agent');
    expect(got, wantTilePill);
  });
}
