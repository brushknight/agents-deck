import 'dart:async';

import '../../flutter/agents_ui/test/support/deck_goldens.dart';

/// Runs before every test file here: the deck UI package's fonts, a pinned
/// clock and its golden comparator (deck_goldens.dart there).
Future<void> testExecutable(FutureOr<void> Function() testMain) async {
  await setUpDeckTests(fontsDir: '../flutter/agents_ui/fonts');
  await testMain();
}
