import 'dart:io';

import 'package:flutter/widgets.dart';

import 'tokens/deck_tokens.dart';

/// Question option rows: resting outline, and the sub-line on a selected
/// (ink) row.
const agentsRowOutline = DeckTokens.ringTrack;
const agentsRowSubOnInk = DeckTokens.rule;

/// Hostname for the pairing card's setup address. Tests/goldens set it so
/// screenshots never bake in the developer machine's name.
@visibleForTesting
String? debugAgentsSetupHostname;

/// The panel's setup page address, as the settings card prints it.
String agentsSetupUrl() {
  final h = debugAgentsSetupHostname ?? Platform.localHostname;
  final host = h.isEmpty ? 'panel' : (h.contains('.') ? h : '$h.local');
  return 'https://$host:8443';
}
