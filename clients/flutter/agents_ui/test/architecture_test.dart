import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

import 'architecture/checker.dart';

/// Keeps this package's layers apart (docs/frontend.md) and each UI concept
/// in its one place (docs/ui-concepts.md). What breaks a rule today is on
/// test/architecture_allowlist.txt, and that list only shrinks.
void main() {
  test('the layers, the concepts and the allowlist', () {
    final files = readLib(Directory.current.path);
    expect(
      files.length,
      greaterThan(15),
      reason: 'run from clients/flutter/agents_ui',
    );
    final concepts = parseConcepts(
      File('../../../docs/ui-concepts.md').readAsStringSync(),
    );
    expect(
      concepts.length,
      greaterThan(15),
      reason: 'docs/ui-concepts.md: no concept table found',
    );
    final allow = parseAllowlist(
      File('test/architecture_allowlist.txt').readAsStringSync(),
    );
    final problems = [
      ...check(deckUi, files, concepts, allow),
      ...checkOwners(deckUi, files, concepts),
    ];
    expect(problems, isEmpty, reason: '\n${problems.join('\n')}\n');
  });

  // The checker's own tests: it must catch what it claims to, on made-up
  // files, never on a real one.
  group('checker', () {
    const pkg = Package(
      key: 'ui',
      name: 'demo_ui',
      layerRoot: 'lib/src',
      exempt: {'lib/demo_ui.dart'},
    );
    const concepts = [
      Concept('queue', 'ui:molecules/queue_list.dart', [
        'QueueList',
        '*Queue*',
      ]),
      Concept('map', '', ['AgentMap']),
    ];

    test('imports down the table are fine', () {
      final files = {
        'lib/demo_ui.dart': "export 'src/pages/deck_page.dart';",
        'lib/src/tokens/deck_tokens.dart':
            "import 'package:flutter/painting.dart';\nconst ink = Color(0xFFE8E4DC);",
        'lib/src/data/model/agent.dart': 'class Agent {}',
        'lib/src/data/deck_commands.dart':
            "import 'model/agent.dart';\nabstract class DeckCommands {}",
        'lib/src/data/http/client.dart':
            "import 'dart:io';\nimport '../model/agent.dart';\nimport '../deck_commands.dart';",
        'lib/src/rules/status_words.dart':
            "import '../data/model/agent.dart';\nimport '../tokens/deck_tokens.dart';",
        'lib/src/atoms/status_pill.dart':
            "import 'package:flutter/widgets.dart';\nimport '../rules/status_words.dart';",
        'lib/src/molecules/queue_list.dart':
            "import '../atoms/status_pill.dart';\nclass QueueList {}\nWidget _queueRow() => x;",
        'lib/src/organisms/agent_details.dart':
            "import '../molecules/queue_list.dart';\nimport '../data/deck_commands.dart';\nimport 'package:demo_ui/src/data/model/agent.dart';",
        'lib/src/templates/deck_frame.dart':
            "import '../organisms/agent_details.dart';",
        'lib/src/pages/deck_page.dart':
            "import '../data/http/client.dart';\nimport '../templates/deck_frame.dart';",
      };
      expect(check(pkg, files, concepts, const []), isEmpty);
    });

    test('finds what breaks the rules', () {
      final files = {
        'lib/src/old.dart':
            "part 'old_more.dart';\nconst c = Color(0xFF000000); // Color(0x in a comment\nconst d = Color(0xFF111111);",
        'lib/src/old_more.dart': "part of 'old.dart';\nclass _QueueBox {}",
        'lib/src/atoms/chip.dart':
            "import '../molecules/row.dart';\nimport '../data/http/client.dart';\nimport '../old.dart';",
        'lib/src/molecules/row.dart': "const accent = Color(0xFFFF4D00);",
        'lib/src/data/http/client.dart':
            "import 'package:flutter/widgets.dart';\nimport '../../rules/look.dart';",
        'lib/src/rules/look.dart': "import '../data/http/client.dart';",
        'lib/src/organisms/sidebar.dart':
            "class SidebarQueue {}\n  Widget _queue(int n) {\nclass AgentMap {}",
        'lib/src/templates/frame.dart': "import '../data/model/agent.dart';",
        'lib/src/data/model/agent.dart': '',
      };
      expect(check(pkg, files, concepts, const []), [
        'lib/src/atoms/chip.dart -> lib/src/data/http/client.dart: atoms may import atoms, rules, art, tokens, data/model; not data (docs/frontend.md; the allowlist only shrinks)',
        'lib/src/atoms/chip.dart -> lib/src/molecules/row.dart: atoms may import atoms, rules, art, tokens, data/model; not molecules (docs/frontend.md; the allowlist only shrinks)',
        'lib/src/data/http/client.dart -> lib/src/rules/look.dart: data may import data, data/model, data/commands; not rules (docs/frontend.md; the allowlist only shrinks)',
        'lib/src/data/http/client.dart -> package:flutter/widgets.dart: data draws nothing: no Flutter widget libraries (docs/frontend.md; the allowlist only shrinks)',
        'lib/src/old.dart has no layer: move it into a layer folder under lib/src: tokens, art, data, rules, atoms, molecules, organisms, templates, pages (docs/frontend.md; the allowlist only shrinks)',
        'lib/src/old.dart uses part: one library per file: no part or part of; make the piece its own widget (docs/frontend.md; the allowlist only shrinks)',
        'lib/src/old_more.dart has no layer: move it into a layer folder under lib/src: tokens, art, data, rules, atoms, molecules, organisms, templates, pages (docs/frontend.md; the allowlist only shrinks)',
        'lib/src/old_more.dart uses part: one library per file: no part or part of; make the piece its own widget (docs/frontend.md; the allowlist only shrinks)',
        'lib/src/rules/look.dart -> lib/src/data/http/client.dart: rules may import rules, tokens, data/model; not data (docs/frontend.md; the allowlist only shrinks)',
        'lib/src/templates/frame.dart -> lib/src/data/model/agent.dart: templates may import templates, organisms, molecules, atoms, rules, art, tokens; not data/model (docs/frontend.md; the allowlist only shrinks)',
        'map: AgentMap in lib/src/organisms/sidebar.dart: line 3; Flutter has no map yet: add its owner to docs/ui-concepts.md first (docs/frontend.md; the allowlist only shrinks)',
        'queue: SidebarQueue in lib/src/organisms/sidebar.dart: line 1; its one place is ui:molecules/queue_list.dart (docs/frontend.md; the allowlist only shrinks)',
        'queue: _QueueBox in lib/src/old_more.dart: line 2; its one place is ui:molecules/queue_list.dart (docs/frontend.md; the allowlist only shrinks)',
        'lib/src/molecules/row.dart has 1 Color(0x: colours come from tokens (or art, for pixel art); docs/frontend.md',
        'lib/src/old.dart has 2 Color(0x: colours come from tokens (or art, for pixel art); docs/frontend.md',
      ]);
    });

    test('the allowlist only shrinks', () {
      final files = {
        'lib/src/old.dart':
            "const c = Color(0xFF000000);\nconst d = Color(0xFF111111);\nclass QueueBox {}",
        'lib/src/fewer.dart': 'const c = Color(0xFF000000);',
        'lib/src/atoms/chip.dart': "import '../molecules/row.dart';",
        'lib/src/molecules/row.dart': '',
      };
      final allow = parseAllowlist('''
# made up
lib/src/old.dart has no layer
lib/src/old.dart has no layer
lib/src/old.dart has 1 Color(0x
lib/src/fewer.dart has no layer   # a comment
lib/src/fewer.dart has 3 Color(0x
lib/src/gone.dart has no layer
queue: QueueBox in lib/src/old.dart
lib/src/atoms/chip.dart -> lib/src/molecules/row.dart
''');
      expect(check(pkg, files, concepts, allow, file: 'allow.txt'), [
        'allow.txt:3: "lib/src/old.dart has no layer" is listed twice: delete this line',
        'allow.txt:6: lib/src/fewer.dart now has 1 Color(0x, not 3: change the number to 1',
        'allow.txt:7: "lib/src/gone.dart has no layer" is no longer needed: delete this line',
        'allow.txt:9: "lib/src/atoms/chip.dart -> lib/src/molecules/row.dart": files in the layer folders get no lines; fix it instead',
        'lib/src/atoms/chip.dart -> lib/src/molecules/row.dart: atoms may import atoms, rules, art, tokens, data/model; not molecules (docs/frontend.md; the allowlist only shrinks)',
        'lib/src/old.dart has 2 Color(0x, the allowlist says 1: colours come from tokens (or art, for pixel art); docs/frontend.md',
      ]);
    });

    test('reads the concept table', () {
      const md = '''
| concept | web | Flutter | Flutter names | board |
|---|---|---|---|---|
| queue | `molecules/QueueList.js` | `ui:molecules/queue_list.dart` (not built) | `QueueList, *Queue*` | TG2-02 |
| map | `organisms/AgentMap.js` | none | `AgentMap` | MAP |
| settings | `pages/*` | none | | |

| other | table |
|---|---|
| not | read |
''';
      final got = parseConcepts(md);
      expect(got.map((c) => '${c.name}|${c.owner}|${c.names.join(',')}'), [
        'queue|ui:molecules/queue_list.dart|QueueList,*Queue*',
        'map||AgentMap',
        'settings||',
      ]);
      expect(got[0].matches('SidebarQueue'), isTrue);
      expect(got[0].matches('QueueListState'), isTrue);
      expect(got[0].matches('queue'), isFalse);
      expect(got[1].matches('AgentMapTip'), isFalse);
    });

    test('a bad owner in the registry fails', () {
      expect(
        check(pkg, const {}, const [
          Concept('x', 'ui:widgets/x.dart', ['X']),
          Concept('y', 'x.dart', ['Y']),
        ], const []),
        [
          'docs/ui-concepts.md: x: "ui:widgets/x.dart" is in no layer folder',
          'docs/ui-concepts.md: y: the Flutter owner "x.dart" is not ui:<layer>/<file>.dart or menubar:<layer>/<file>.dart',
        ],
      );
    });

    test('each owner in the registry is there and owns its concept', () {
      const rows = [
        Concept('pill', 'ui:atoms/status_pill.dart', ['StatusPill']),
        Concept('gone', 'ui:atoms/gone.dart', ['Gone']),
        Concept('wrong', 'ui:atoms/wrong.dart', ['Wrong', '_wrong*']),
        Concept('queue', 'ui:molecules/queue_list.dart', [
          'QueueList',
        ], built: false),
        Concept('later', 'ui:molecules/later.dart', ['Later'], built: false),
        Concept('menu', 'menubar:pages/menu.dart', ['Menu']),
        Concept('map', '', ['AgentMap']),
      ];
      final files = {
        'lib/src/atoms/status_pill.dart': 'class StatusPill {}',
        'lib/src/atoms/wrong.dart': 'class Right {}',
        'lib/src/molecules/queue_list.dart': 'class QueueList {}',
      };
      expect(checkOwners(pkg, files, rows), [
        'docs/ui-concepts.md: gone: ui:atoms/gone.dart is not there: point the row at the file that draws it, or mark it "(not built)"',
        'docs/ui-concepts.md: wrong: lib/src/atoms/wrong.dart declares none of Wrong, _wrong*',
        'docs/ui-concepts.md: queue: ui:molecules/queue_list.dart is there now: drop "(not built)"',
      ]);
      expect(
        parseConcepts('''
| concept | web | Flutter | Flutter names | board |
|---|---|---|---|---|
| queue | x | `ui:molecules/queue_list.dart` (not built) | `QueueList` | |
| pill | x | `ui:atoms/status_pill.dart` | `StatusPill` | |
''').map((c) => c.built),
        [false, true],
      );
    });

    test('finds declarations, not calls', () {
      const src = '''
class A extends StatelessWidget {
  // Widget _commented() {
  Widget _overview(AgentsState s) {
    return _permission(s);
  }
  static List<Widget> _rows<T>(T x) => [];
  Widget? _maybe() => null;
}
abstract final class DeckHud {}
extension _Pets on _State {}
typedef Opener = void Function();
String agentMetaLine(Agent a) => '';
''';
      expect(declarations(src).map((d) => d.$1), [
        'A',
        '_overview',
        '_rows',
        '_maybe',
        'DeckHud',
        '_Pets',
        'Opener',
        'agentMetaLine',
      ]);
    });
  });
}
