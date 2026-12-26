import 'package:agents_deck_ui/agents_deck_ui.dart';
import 'package:flutter/widgets.dart';

import '../atoms/gear_painter.dart';
import '../atoms/pin_painter.dart';
import '../data/model/service_status.dart';
import '../rules/status_parts.dart';

/// The status line's height under the deck, in window points. The native
/// shells make the popover this much taller than it is wide.
const statusLineHeight = 32.0;

/// The row under the deck: is the service running, how many boards are
/// online, and what wants attention. Each part opens Settings on its page;
/// the Settings button at the end opens Settings. While the service isn't
/// running there is no Settings button (Settings comes from the service).
///
/// With [onPin], a Pin button keeps the deck open above other windows; while
/// [pinned], dragging the line moves the window ([onDrag]).
class StatusLine extends StatelessWidget {
  const StatusLine({
    super.key,
    required this.status,
    required this.onOpen,
    this.pinned = false,
    this.onPin,
    this.onDrag,
    this.usage,
    this.away = const [],
  });

  final ServiceStatus status;

  /// The machines out of reach ([MachinesOf.awayMachines]): "home-1 out of
  /// reach" after "running", in the accent, while it lasts; it opens the
  /// Machines page.
  final List<String> away;

  /// The account closest to running out of its week ([usageStatus]): after
  /// the boards, in the accent from 80%.
  final ({String text, bool attention})? usage;

  /// Opens Settings on a page (see [settingsPages]).
  final void Function(String page) onOpen;

  /// The deck stays open above other windows until it is unpinned.
  final bool pinned;

  /// Pins or unpins the deck; null where the shell can't (no Pin button).
  final void Function(bool pinned)? onPin;

  /// Starts moving the window with the pointer (while pinned).
  final VoidCallback? onDrag;

  @override
  Widget build(BuildContext context) {
    final running = status.state == ServiceState.running;
    final parts = statusParts(status);
    if (usage case final u? when running && parts.length >= 2) {
      parts.insert(2, (text: u.text, page: 'general', attention: u.attention));
    }
    if (running && away.isNotEmpty && parts.isNotEmpty) {
      parts.insert(1, (
        text: '${away.join(', ')} $machineAwayWord',
        page: 'machines',
        attention: true,
      ));
    }
    final onPin = this.onPin;
    final onDrag = this.onDrag;
    final line = Container(
      key: const Key('status-line'),
      height: statusLineHeight,
      color: DeckHud.bg,
      padding: const EdgeInsets.fromLTRB(8, 0, 8, 6),
      child: Container(
        padding: const EdgeInsets.only(left: 10, right: 3),
        decoration: BoxDecoration(
          color: DeckHud.panel,
          borderRadius: BorderRadius.circular(8),
        ),
        child: Row(
          children: [
            _Dot(state: status.state, starting: status.starting),
            const SizedBox(width: 4),
            Expanded(
              child: LayoutBuilder(
                builder: (context, c) => Row(
                  children: [
                    for (final (i, p) in _fit(parts, c.maxWidth).indexed)
                      _Part(
                        text: i == 0 ? p.text : '· ${p.text}',
                        color: p.attention
                            ? DeckHud.accent
                            : (i == 0 ? DeckHud.ink : DeckHud.dim),
                        onTap: running ? () => onOpen(p.page) : null,
                      ),
                  ],
                ),
              ),
            ),
            if (onPin != null) ...[
              const SizedBox(width: 4),
              _PinButton(
                key: const Key('status-pin'),
                pinned: pinned,
                onTap: () => onPin(!pinned),
              ),
            ],
            if (running) ...[
              const SizedBox(width: 4),
              _SettingsButton(
                key: const Key('status-gear'),
                onTap: () => onOpen('general'),
              ),
            ],
          ],
        ),
      ),
    );
    if (!pinned || onDrag == null) return line;
    // Pinned, the deck stays where you put it: the line is its handle.
    return GestureDetector(
      key: const Key('status-drag'),
      behavior: HitTestBehavior.translucent,
      onPanStart: (_) => onDrag(),
      child: line,
    );
  }
}

/// "Pin" with a pushpin: keeps the deck open above other windows. Filled
/// while pinned.
class _PinButton extends StatelessWidget {
  const _PinButton({super.key, required this.pinned, required this.onTap});

  final bool pinned;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    return Semantics(
      button: true,
      toggled: pinned,
      label: pinned ? 'Unpin the deck' : 'Pin the deck above other windows',
      excludeSemantics: true,
      child: MouseRegion(
        cursor: SystemMouseCursors.click,
        child: Pressable(
          onTap: onTap,
          builder: (context, pressed) {
            final filled = pinned != pressed;
            final ink = filled ? DeckHud.bg : DeckHud.ink;
            return Container(
              height: 22,
              padding: const EdgeInsets.only(left: 6, right: 8),
              decoration: BoxDecoration(
                color: filled ? DeckHud.ink : null,
                borderRadius: BorderRadius.circular(6),
                border: Border.all(color: filled ? DeckHud.ink : DeckHud.dim),
              ),
              child: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  CustomPaint(
                    size: const Size.square(11),
                    painter: PinPainter(ink),
                  ),
                  const SizedBox(width: 4),
                  Text(pinned ? 'Pinned' : 'Pin', style: _partStyle(ink)),
                ],
              ),
            );
          },
        ),
      ),
    );
  }
}

const _partPadding = 4.0;

TextStyle _partStyle(Color color) => DeckHud.mono(size: 11, color: color);

double _partWidth(String text) {
  final tp = TextPainter(
    text: TextSpan(text: text, style: _partStyle(DeckHud.ink)),
    textDirection: TextDirection.ltr,
    maxLines: 1,
  )..layout();
  final w = tp.width + 2 * _partPadding;
  tp.dispose();
  return w;
}

/// The parts that fit in [width], whole: when some don't, the last one that
/// fits makes room for "+N", which opens the first left out.
List<StatusPart> _fit(List<StatusPart> parts, double width) {
  String label(int i, StatusPart p) => i == 0 ? p.text : '· ${p.text}';
  final widths = [for (final (i, p) in parts.indexed) _partWidth(label(i, p))];
  if (widths.fold(0.0, (a, b) => a + b) <= width) return parts;
  for (var keep = parts.length - 1; keep >= 1; keep--) {
    final rest = parts.length - keep;
    final more = (
      text: '+$rest',
      page: parts[keep].page,
      attention: parts.skip(keep).any((p) => p.attention),
    );
    final used =
        widths.take(keep).fold(0.0, (a, b) => a + b) +
        _partWidth(label(keep, more));
    if (used <= width) return [...parts.take(keep), more];
  }
  return parts.take(1).toList();
}

class _Dot extends StatelessWidget {
  const _Dot({required this.state, required this.starting});

  final ServiceState state;
  final bool starting;

  @override
  Widget build(BuildContext context) {
    final color = switch (state) {
      ServiceState.running => DeckHud.ink,
      ServiceState.notRunning when !starting => DeckHud.accent,
      _ => DeckHud.dim,
    };
    return Container(
      width: 7,
      height: 7,
      decoration: BoxDecoration(color: color, shape: BoxShape.circle),
    );
  }
}

class _Part extends StatelessWidget {
  const _Part({required this.text, required this.color, this.onTap});

  final String text;
  final Color color;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final label = Pressable(
      onTap: onTap,
      builder: (context, pressed) => Container(
        height: 22,
        alignment: Alignment.center,
        padding: const EdgeInsets.symmetric(horizontal: _partPadding),
        decoration: BoxDecoration(
          color: pressed ? agentsFocusedFill : null,
          borderRadius: BorderRadius.circular(5),
        ),
        child: Text(
          text,
          maxLines: 1,
          softWrap: false,
          overflow: TextOverflow.ellipsis,
          style: _partStyle(color),
        ),
      ),
    );
    if (onTap == null) return label;
    return MouseRegion(cursor: SystemMouseCursors.click, child: label);
  }
}

/// "Settings" with a gear: a button that says what it does.
class _SettingsButton extends StatelessWidget {
  const _SettingsButton({super.key, required this.onTap});

  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    return Semantics(
      button: true,
      label: 'Settings',
      excludeSemantics: true,
      child: MouseRegion(
        cursor: SystemMouseCursors.click,
        child: Pressable(
          onTap: onTap,
          builder: (context, pressed) => Container(
            height: 22,
            padding: const EdgeInsets.only(left: 7, right: 8),
            decoration: BoxDecoration(
              color: pressed ? DeckHud.ink : null,
              borderRadius: BorderRadius.circular(6),
              border: Border.all(color: pressed ? DeckHud.ink : DeckHud.dim),
            ),
            child: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                CustomPaint(
                  size: const Size.square(11),
                  painter: GearPainter(pressed ? DeckHud.bg : DeckHud.ink),
                ),
                const SizedBox(width: 5),
                Text(
                  'Settings',
                  style: _partStyle(pressed ? DeckHud.bg : DeckHud.ink),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}
