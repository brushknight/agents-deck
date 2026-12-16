import 'dart:math' as math;

import 'package:flutter/widgets.dart';

import '../atoms/segment_bar.dart';
import '../data/model/limits.dart';
import '../rules/formats.dart';
import '../rules/usage.dart';
import '../tokens/deck_hud.dart';
import '../tokens/deck_tokens.dart';

const _muted = DeckTokens.muted;
const _orange2 = DeckTokens.orange2;
const _ink = DeckTokens.term;

/// An agent's page, one row: its account's week (label, segments, percent,
/// reset time) and its context at the end, "ctx 41%".
class UsageContextRow extends StatelessWidget {
  const UsageContextRow({
    super.key,
    required this.limits,
    required this.context,
    this.size = 15,
  });

  final AgentLimits limits;

  /// "41%", "--" (not known).
  final String context;
  final double size;

  @override
  Widget build(BuildContext ctx) {
    final w = weekOf(limits);
    final model = w == null || w.model.isEmpty ? '' : ' ${w.model}';
    final label = 'USAGE · ${limits.name}$model'.toUpperCase();
    final reset = w?.resetsAt == null ? '' : resetText(w!.resetsAt!);
    final value = w == null ? '' : (w.out ? 'OUT' : limitValue(w));
    return LayoutBuilder(
      builder: (_, box) {
        // Roboto Mono: every character is 0.6 em, so the row can tell what
        // fits. Narrow (the menu bar): the reset time goes first, then
        // segments, down to 8.
        final ch = size * 0.6, gap = size * 0.8;
        final labelW = math.min(size * 11, label.length * (ch + size * 0.1));
        // Three gaps: after the label, after the segments, before "ctx".
        final fixed =
            labelW + 3 * gap + value.length * ch + ('ctx $context'.length) * ch;
        var showReset = reset.isNotEmpty;
        int fit(double room) =>
            ((room + size * 0.6 / 4.5) / (size * 0.6 * (1 + 1 / 4.5))).floor();
        var n = 26;
        if (w != null) {
          var room =
              box.maxWidth - fixed - (showReset ? gap + reset.length * ch : 0);
          if (fit(room) < 26 && showReset) {
            showReset = false;
            room = box.maxWidth - fixed;
          }
          n = fit(room).clamp(8, 26);
        }
        return _row(w, label, showReset ? reset : '', n);
      },
    );
  }

  Widget _row(LimitWindow? w, String label, String reset, int n) {
    return Row(
      key: const Key('agent-usage'),
      children: [
        // A long account name is cut; the bar keeps its place.
        ConstrainedBox(
          constraints: BoxConstraints(maxWidth: size * 11),
          child: Text(
            label,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            softWrap: false,
            style: DeckHud.rm(size, _muted, weight: 700, spacing: size * 0.1),
          ),
        ),
        if (w != null) ...[
          SizedBox(width: size * 0.8),
          // Square segments: ink while fine, orange from the window's hot.
          SegmentBar(
            w.reset ? 0 : w.used / 100,
            segments: n,
            hot: w.hot,
            segmentWidth: size * 0.6,
            gap: size * 0.6 / 4.5,
            height: size * 0.8,
          ),
          SizedBox(width: size * 0.8),
          _value(w),
          if (reset.isNotEmpty) ...[
            SizedBox(width: size * 0.8),
            Text(
              reset,
              maxLines: 1,
              softWrap: false,
              style: DeckHud.rm(size, _muted),
            ),
          ],
        ],
        const Spacer(),
        SizedBox(width: size * 0.8),
        Text(
          'ctx $context',
          key: const Key('agent-context'),
          maxLines: 1,
          softWrap: false,
          style: DeckHud.rm(size, _muted),
        ),
      ],
    );
  }

  Widget _value(LimitWindow w) {
    if (w.out) {
      return Container(
        key: Key('agent-usage-${w.id}'),
        padding: EdgeInsets.symmetric(horizontal: size * 0.3, vertical: 1),
        color: DeckHud.accent,
        child: Text('OUT', style: DeckHud.rm(size, _ink, weight: 700)),
      );
    }
    return Text(
      limitValue(w),
      key: Key('agent-usage-${w.id}'),
      style: DeckHud.rm(
        size,
        w.hot ? DeckHud.accent : (w.reset ? DeckHud.dim : DeckHud.ink),
        weight: 700,
      ),
    );
  }
}

/// While an agent is out of usage: until when, and what it does meanwhile.
class UsageOutLine extends StatelessWidget {
  const UsageOutLine({
    super.key,
    required this.until,
    this.moveTo,
    this.size = 15,
  });

  final DateTime until;

  /// Another account it could continue on ("" or null: none).
  final String? moveTo;
  final double size;

  @override
  Widget build(BuildContext context) => Text(
    'out of usage until ${resetText(until)}'
    '${moveTo == null || moveTo!.isEmpty ? ' · it waits until then' : ' · it can continue on $moveTo'}',
    key: const Key('agent-usage-out'),
    maxLines: 1,
    overflow: TextOverflow.ellipsis,
    style: DeckHud.rm(size, _orange2, weight: 700),
  );
}
