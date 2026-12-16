import 'dart:async';

import 'support/deck_goldens.dart';

/// Runs before every test file here: fonts, a pinned clock, the golden
/// comparator (test/support/deck_goldens.dart).
Future<void> testExecutable(FutureOr<void> Function() testMain) async {
  await setUpDeckTests(fontsDir: 'fonts');
  await testMain();
}
