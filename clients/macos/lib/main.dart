import 'dart:async';
import 'dart:io' show Platform;

import 'package:agents_deck_ui/agents_deck_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';

import 'data/service.dart';
import 'pages/menu_bar_page.dart';

// The app's names, as they were before the layers (the tests import this
// file).
export 'data/model/service_status.dart';
export 'data/service.dart';
export 'organisms/not_running_card.dart';
export 'organisms/status_line.dart';
export 'pages/menu_bar_page.dart' show MenuBarDeck;
export 'rules/status_parts.dart';

void main() {
  WidgetsFlutterBinding.ensureInitialized();
  final visible = ValueNotifier(false);
  final pinned = ValueNotifier(false);
  final source = HttpAgentsClient(loadConfig: localAgentsConfig);
  final service = LocalDeckService();
  menuBarChannel.setMethodCallHandler((call) async {
    switch (call.method) {
      case 'visible':
        visible.value = call.arguments == true;
      case 'pinned':
        // "Keep the Deck on Top" in the icon's menu.
        pinned.value = call.arguments == true;
      case 'openSettings':
        // "Settings…" in the icon's menu. False tells the shell to show the
        // deck instead, which says why (the service isn't running).
        final page = call.arguments is String
            ? call.arguments as String
            : 'general';
        return openSettings(service, page);
    }
    return null;
  });
  visible.addListener(() => service.visible = visible.value);
  var link = source.snapshot.value.link;
  source.snapshot.addListener(() {
    final snap = source.snapshot.value;
    _report(snap);
    // The event stream came up or went down: ask the service right away.
    if (snap.link != link) {
      link = snap.link;
      unawaited(service.refresh());
    }
  });
  // Pinning is in the macOS shell (AppDelegate.swift); the Linux tray app
  // has no Pin button yet.
  final canPin = Platform.isMacOS;
  if (canPin) {
    menuBarChannel
        .invokeMethod<bool>('isPinned')
        .then((on) => pinned.value = on == true)
        .ignore();
  }
  runApp(
    MenuBarDeck(
      source: source,
      visible: visible,
      service: service,
      onSettings: (page) => unawaited(openSettings(service, page)),
      pinned: pinned,
      onPin: canPin
          ? (on) {
              pinned.value = on;
              menuBarChannel.invokeMethod('pin', on).ignore();
            }
          : null,
      onDrag: canPin
          ? () => menuBarChannel.invokeMethod('drag').ignore()
          : null,
    ),
  );
}

/// Opens the Settings window on [page]: a fresh login link from the service,
/// handed to the shell (`settings(url)`). False when the service didn't
/// answer.
Future<bool> openSettings(DeckService service, String page) async {
  final url = await service.settingsUrl(page);
  if (url == null) return false;
  try {
    await menuBarChannel.invokeMethod('settings', url.toString());
    return true;
  } on MissingPluginException {
    return false;
  } on PlatformException {
    return false;
  }
}

/// Tells the menu bar or tray icon how many agents need you (0 = plain icon).
int _lastReported = -1;
void _report(AgentsSnapshot snap) {
  final n = snap.state?.waitingCount ?? 0;
  if (n == _lastReported) return;
  _lastReported = n;
  menuBarChannel.invokeMethod('attention', n).ignore();
}
