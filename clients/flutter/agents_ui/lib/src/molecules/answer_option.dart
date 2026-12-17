import 'package:flutter/widgets.dart';

import '../data/model/agent.dart';
import '../rules/agent_look.dart';
import '../atoms/agent_button.dart';
import '../rules/press_flash.dart';
import '../tokens/deck_hud.dart';
import '../tokens/page_colors.dart';
import '../atoms/pressable.dart';

/// One answer to a prompt. A permission's answers are buttons on the orange
/// card: a tap answers at once. A question's are rows: a tap picks one, and
/// "send" sends it.
class AnswerOption extends StatelessWidget {
  /// A permission's answer: the primary one filled, the others outlined.
  /// Once one answer is out, the others step back.
  const AnswerOption.permission({
    super.key,
    required this.option,
    required this.flash,
    required this.busy,
    required this.closing,
    required this.onTap,
  }) : selected = false,
       _permission = true;

  /// A question's answer: its key, title and the line under it; ink when
  /// picked, and "✓" on a ticked answer of a pick-any question.
  const AnswerOption.question({
    super.key,
    required this.option,
    required this.selected,
    required this.busy,
    required this.onTap,
  }) : flash = const FlashState(),
       closing = false,
       _permission = false;

  final AgentOption option;
  final FlashState flash;
  final bool busy;
  final bool closing;
  final bool selected;
  final VoidCallback onTap;
  final bool _permission;

  @override
  Widget build(BuildContext context) => _permission ? _button() : _row(context);

  Widget _button() {
    final o = option;
    final colors = flash.colors(o.key, onAccent: true);
    final sent = flash.sent(o.key);
    final fill = colors?.$1 ?? (o.primary ? DeckHud.bg : PageColors.clear);
    final ink = colors?.$2 ?? (o.primary ? DeckHud.accent : DeckHud.bg);
    final button = AgentButton(
      key: Key('agent-option-${o.key}'),
      label: '${o.key}  ${sent ? 'sent' : o.label}',
      onTap: busy ? null : onTap,
      fill: fill,
      ink: ink,
      outline: colors?.$1 ?? DeckHud.bg,
      pressedFill: o.primary ? DeckHud.ink : DeckHud.bg,
      pressedInk: o.primary ? DeckHud.bg : DeckHud.accent,
      height: 64,
      fontSize: 20,
      alignLeft: true,
      square: true,
    );
    return Opacity(opacity: closing && !sent ? 0.4 : 1, child: button);
  }

  Widget _row(BuildContext context) {
    final o = option;
    final (title, sub) = o.titleAndSub;
    return Pressable(
      key: Key('agent-option-${o.key}'),
      onTap: busy ? null : onTap,
      builder: (context, pressed) {
        final ink = selected || pressed;
        final fg = ink ? DeckHud.bg : DeckHud.ink;
        return Container(
          constraints: const BoxConstraints(minHeight: 74),
          padding: const EdgeInsets.symmetric(horizontal: 20, vertical: 12),
          decoration: BoxDecoration(
            color: ink ? DeckHud.ink : DeckHud.panel,
            border: Border.all(color: ink ? DeckHud.ink : agentsRowOutline),
          ),
          child: Row(
            children: [
              SizedBox(
                width: 22,
                child: Text(o.key, style: DeckHud.rm(22, fg, weight: 700)),
              ),
              const SizedBox(width: 18),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Text(
                      title,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: DeckHud.rm(18, fg, weight: 700),
                    ),
                    if (sub.isNotEmpty) ...[
                      const SizedBox(height: 4),
                      Text(
                        sub,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: DeckHud.rm(
                          16,
                          ink ? agentsRowSubOnInk : DeckHud.dim,
                        ),
                      ),
                    ],
                  ],
                ),
              ),
              if (o.selected) ...[
                const SizedBox(width: 14),
                Text(
                  '✓', // ticked answer of a pick-any question
                  key: Key('agent-option-${o.key}-ticked'),
                  style: DeckHud.rm(22, fg, weight: 700),
                ),
              ],
            ],
          ),
        );
      },
    );
  }
}

/// The answers of a prompt, one under the other: natural height, scrolls
/// only if a prompt brings more answers than fit.
class AnswerList extends StatelessWidget {
  const AnswerList(this.children, {super.key, this.bottom = false});

  final List<Widget> children;

  /// Sit at the bottom of the room it gets (else at the top).
  final bool bottom;

  @override
  Widget build(BuildContext context) {
    final column = Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (final (i, c) in children.indexed) ...[
          if (i > 0) const SizedBox(height: 10),
          c,
        ],
      ],
    );
    return LayoutBuilder(
      builder: (context, constraints) => SingleChildScrollView(
        physics: const ClampingScrollPhysics(),
        child: ConstrainedBox(
          constraints: BoxConstraints(minHeight: constraints.maxHeight),
          child: Align(
            alignment: bottom ? Alignment.bottomCenter : Alignment.topCenter,
            child: column,
          ),
        ),
      ),
    );
  }
}
