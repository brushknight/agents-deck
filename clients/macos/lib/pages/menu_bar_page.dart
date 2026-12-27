import 'dart:math' as math;

import 'package:agents_deck_ui/agents_deck_ui.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';

import '../data/model/service_status.dart';
import '../data/service.dart';
import '../organisms/not_running_card.dart';
import '../organisms/status_line.dart';

/// The native side: the menu bar or tray icon, the deck's window and the
/// Settings window (macos/Runner/AppDelegate.swift,
/// linux/runner/my_application.cc).
const menuBarChannel = MethodChannel('agents_deck/menubar');

/// The deck exactly as the desk panel draws it: laid out at the panel's
/// 720×720 and scaled to the window's width, with the status line under it
/// when there is a [service].
class MenuBarDeck extends StatelessWidget {
  const MenuBarDeck({
    super.key,
    required this.source,
    required this.visible,
    this.service,
    this.onSettings,
    this.pinned,
    this.onPin,
    this.onDrag,
  });

  final AgentsSource source;
  final ValueListenable<bool> visible;

  /// The service behind the deck; null leaves out the status line.
  final DeckService? service;

  /// Opens Settings on a page (see [settingsPages]).
  final void Function(String page)? onSettings;

  /// Whether the deck is pinned: open above other windows until unpinned.
  final ValueListenable<bool>? pinned;

  /// Pins or unpins the deck; null leaves out the Pin button.
  final void Function(bool pinned)? onPin;

  /// Moves the pinned window with the pointer.
  final VoidCallback? onDrag;

  static const design = 720.0;

  @override
  Widget build(BuildContext context) {
    final service = this.service;
    return WidgetsApp(
      color: DeckHud.accent,
      debugShowCheckedModeBanner: false,
      builder: (context, _) => Focus(
        // Esc with no card open puts the deck away (a card takes Esc first).
        autofocus: true,
        onKeyEvent: (_, e) {
          if (e is KeyDownEvent && e.logicalKey == LogicalKeyboardKey.escape) {
            menuBarChannel.invokeMethod('hide').ignore();
            return KeyEventResult.handled;
          }
          return KeyEventResult.ignored;
        },
        child: ColoredBox(
          color: DeckHud.bg,
          child: service == null
              ? _deck(null)
              : ValueListenableBuilder<ServiceStatus>(
                  valueListenable: service.status,
                  builder: (context, status, _) => Column(
                    children: [
                      Expanded(child: _deck(status)),
                      ValueListenableBuilder<bool>(
                        valueListenable: pinned ?? const _Unpinned(),
                        builder: (context, on, _) =>
                            ValueListenableBuilder<AgentsSnapshot>(
                              valueListenable: source.snapshot,
                              builder: (context, snap, _) => StatusLine(
                                status: status,
                                onOpen: (page) => onSettings?.call(page),
                                pinned: on,
                                onPin: onPin,
                                onDrag: onDrag,
                                usage: usageStatus(snap.state),
                                away: snap.state?.awayMachines ?? const [],
                              ),
                            ),
                      ),
                    ],
                  ),
                ),
        ),
      ),
    );
  }

  Widget _deck(ServiceStatus? status) {
    final down = status != null && status.state == ServiceState.notRunning;
    // The deck is laid out at 720 and shown smaller: the grid snaps its
    // tiles to whole device pixels at that scale.
    return LayoutBuilder(
      builder: (context, box) => DeckPixels(
        devicePerDesign:
            math.min(box.maxWidth, box.maxHeight) /
            design *
            MediaQuery.devicePixelRatioOf(context),
        child: _fitted(down, status),
      ),
    );
  }

  Widget _fitted(bool down, ServiceStatus? status) {
    return FittedBox(
      child: SizedBox.square(
        dimension: design,
        child: down
            ? NotRunningCard(
                status: status,
                onStart: service!.start,
                command: serviceStartCommand(),
              )
            // An Overlay for drag-to-rearrange (there's no Navigator).
            : Overlay(
                initialEntries: [
                  OverlayEntry(
                    builder: (context) => AgentsApp(
                      source: source,
                      visible: visible,
                      backButton: true, // no edge swipe here
                      menuBar: true,
                      pairingCard: (problem) => NotRunningCard(
                        status: service?.status.value,
                        onStart: service?.start,
                        problem: problem,
                        command: serviceStartCommand(),
                      ),
                    ),
                  ),
                ],
              ),
      ),
    );
  }
}

/// Never pinned: for a deck without a [MenuBarDeck.pinned].
class _Unpinned implements ValueListenable<bool> {
  const _Unpinned();

  @override
  bool get value => false;

  @override
  void addListener(VoidCallback listener) {}

  @override
  void removeListener(VoidCallback listener) {}
}
