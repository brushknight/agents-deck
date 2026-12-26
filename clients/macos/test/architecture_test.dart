import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

// The same checker as the deck UI package, with its own tests there.
import '../../flutter/agents_ui/test/architecture/checker.dart';

/// Keeps the menu bar app's layers apart (docs/frontend.md) and each UI
/// concept in its one place (docs/ui-concepts.md). What breaks a rule today
/// is on test/architecture_allowlist.txt, and that list only shrinks.
void main() {
  test('the layers, the concepts and the allowlist', () {
    final files = readLib(Directory.current.path);
    expect(
      files.keys,
      contains('lib/main.dart'),
      reason: 'run from clients/macos',
    );
    final concepts = parseConcepts(
      File('../../docs/ui-concepts.md').readAsStringSync(),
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
      ...check(menuBar, files, concepts, allow),
      ...checkOwners(menuBar, files, concepts),
    ];
    expect(problems, isEmpty, reason: '\n${problems.join('\n')}\n');
  });
}
