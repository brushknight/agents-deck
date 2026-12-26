import 'package:flutter/widgets.dart';

import '../data/model/agent.dart';
import '../atoms/agent_button.dart';
import '../atoms/back_button.dart';
import '../atoms/eyebrow.dart';
import '../molecules/answer_option.dart';
import '../rules/agent_words.dart';
import '../rules/press_flash.dart';
import '../tokens/deck_hud.dart';
import '../tokens/page_colors.dart';
import '../atoms/pressable.dart';

/// What an agent waits on, on its page: a permission (the orange card, one
/// button per answer, a tap answers at once), a question (its answers as
/// rows: pick one, then send) or free text (asked here, typed at the
/// terminal). [head] is the page's head, drawn above it.
class PromptPanel extends StatelessWidget {
  const PromptPanel({
    super.key,
    required this.agent,
    required this.prompt,
    required this.head,
    required this.onAnswer,
    required this.onSelect,
    required this.onSend,
    required this.onFocus,
    this.flash = const FlashState(),
    this.busy = false,
    this.closing = false,
    this.selected,
    this.note,
    this.onBack,
  });

  final Agent agent;
  final AgentPrompt prompt;
  final Widget head;

  /// A permission's answer: sent at once.
  final ValueChanged<String> onAnswer;

  /// A question's answer picked (not sent yet).
  final ValueChanged<String> onSelect;

  /// The picked answer sent.
  final ValueChanged<String> onSend;

  /// Raise the agent's terminal.
  final VoidCallback onFocus;

  /// Which control flashes after a command.
  final FlashState flash;

  /// A command is on its way: the controls wait.
  final bool busy;

  /// An answer went out and the card is about to close.
  final bool closing;

  /// The question's answer picked now (its key).
  final String? selected;

  /// One line of feedback ("prompt changed", "timed out").
  final String? note;

  /// A back button that closes the card (hosts without an edge swipe).
  final VoidCallback? onBack;

  /// The card's fill and edge for a prompt of [kind]: orange for a
  /// permission, dark with an orange edge for the others.
  static (Color, Color?) frameOf(PromptKind kind) => switch (kind) {
    PromptKind.permission => (DeckHud.accent, null),
    _ => (DeckHud.bg, DeckHud.accent),
  };

  @override
  Widget build(BuildContext context) => switch (prompt.kind) {
    PromptKind.permission => _permission(agent, prompt),
    PromptKind.question => _question(agent, prompt),
    PromptKind.input => _input(agent, prompt),
  };

  /// "It asks · permission", the question in a serif, the command box and
  /// the answers right under it.
  Widget _permission(Agent a, AgentPrompt p) {
    const ink = PageColors.inkOnOrange;
    final bash = p.context.toLowerCase().startsWith('bash');
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        head,
        const SizedBox(height: 20),
        Eyebrow(
          'it asks',
          ink,
          tail: 'permission',
          tailColor: ink.withValues(alpha: 0.62),
        ),
        const SizedBox(height: 6),
        Text(
          sentenceCase(p.title.isEmpty ? 'allow this?' : p.title),
          key: const Key('agent-question'),
          maxLines: 2,
          overflow: TextOverflow.ellipsis,
          style: DeckHud.serif(44, ink).copyWith(height: 48 / 44),
        ),
        if (p.detail.isNotEmpty || p.context.isNotEmpty) ...[
          const SizedBox(height: 10),
          Container(
            key: const Key('agent-command'),
            color: ink,
            padding: const EdgeInsets.symmetric(horizontal: 18, vertical: 14),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                if (p.detail.isNotEmpty)
                  Text.rich(
                    TextSpan(
                      children: [
                        if (bash)
                          const TextSpan(
                            text: r'$ ',
                            style: TextStyle(color: PageColors.orange2),
                          ),
                        TextSpan(text: p.detail),
                      ],
                    ),
                    maxLines: 3,
                    overflow: TextOverflow.ellipsis,
                    style: DeckHud.rm(
                      21,
                      DeckHud.ink,
                      weight: 500,
                    ).copyWith(height: 28 / 21),
                  ),
                if (p.context.isNotEmpty) ...[
                  const SizedBox(height: 8),
                  Text(
                    p.context,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: DeckHud.rm(16, PageColors.muted),
                  ),
                ],
              ],
            ),
          ),
        ],
        const SizedBox(height: 18),
        Expanded(
          child: AnswerList([
            for (final o in p.options)
              AnswerOption.permission(
                option: o,
                flash: flash,
                busy: busy,
                closing: closing,
                onTap: () => onAnswer(o.key),
              ),
          ]),
        ),
        const SizedBox(height: 12),
        Row(
          children: [
            ..._leadingBack(
              ink: ink,
              outline: ink,
              pressedFill: ink,
              pressedInk: DeckHud.accent,
              size: 52,
            ),
            Expanded(
              child: note != null
                  ? Text(
                      note!,
                      key: const Key('agent-note'),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: DeckHud.rm(16, ink, weight: 700),
                    )
                  : Eyebrow('or answer at the terminal', ink),
            ),
            _focusLink(a, ink: ink, surface: DeckHud.accent),
          ],
        ),
      ],
    );
  }

  /// A question: the same head and serif, its answers as square rows.
  Widget _question(Agent a, AgentPrompt p) {
    final picked = p.options.where((o) => o.key == selected).firstOrNull;
    final sendFlash = flash.colors('send', onAccent: false);
    final sent = flash.sent('send');
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        head,
        const SizedBox(height: 18),
        Eyebrow(
          'it asks',
          PageColors.muted,
          tail: p.context.isNotEmpty ? p.context : 'question',
        ),
        const SizedBox(height: 6),
        Text(
          sentenceCase(p.title.isEmpty ? 'question' : p.title),
          key: const Key('agent-question'),
          maxLines: 2,
          overflow: TextOverflow.ellipsis,
          style: DeckHud.serif(40, DeckHud.ink).copyWith(height: 44 / 40),
        ),
        if (p.detail.isNotEmpty) ...[
          const SizedBox(height: 6),
          Text(
            p.detail,
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
            style: DeckHud.rm(16, PageColors.muted).copyWith(height: 1.35),
          ),
        ],
        const SizedBox(height: 14),
        Expanded(
          child: AnswerList([
            for (final o in p.options)
              AnswerOption.question(
                option: o,
                selected: o.key == selected,
                busy: busy,
                onTap: () => onSelect(o.key),
              ),
          ]),
        ),
        if (note != null) ...[
          const SizedBox(height: 10),
          Text(
            note!,
            key: const Key('agent-note'),
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: DeckHud.rm(16, DeckHud.accent),
          ),
        ],
        const SizedBox(height: 14),
        Row(
          children: [
            ..._leadingBack(
              ink: DeckHud.ink,
              outline: PageColors.rule,
              pressedFill: DeckHud.ink,
              pressedInk: DeckHud.bg,
            ),
            Expanded(
              child: AgentButton(
                key: const Key('agent-send'),
                square: true,
                height: 64,
                fontSize: 18,
                label: sent
                    ? 'sent'
                    : (picked == null ? 'send' : 'send ${picked.key}'),
                onTap: busy || picked == null ? null : () => onSend(picked.key),
                fill:
                    sendFlash?.$1 ??
                    (picked == null ? DeckHud.panel : DeckHud.accent),
                ink:
                    sendFlash?.$2 ??
                    (picked == null ? DeckHud.dim : DeckHud.bg),
                outline:
                    sendFlash?.$1 ??
                    (picked == null ? DeckHud.panel : DeckHud.accent),
                pressedFill: DeckHud.ink,
                pressedInk: DeckHud.bg,
              ),
            ),
            const SizedBox(width: 14),
            SizedBox(width: 260, child: _terminalButton(a, openLabel(a))),
          ],
        ),
      ],
    );
  }

  /// A free-text answer: asked here, typed at the terminal.
  Widget _input(Agent a, AgentPrompt p) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        head,
        const SizedBox(height: 18),
        Eyebrow('it asks', PageColors.muted, tail: 'input'),
        const SizedBox(height: 6),
        Text(
          sentenceCase(p.title.isEmpty ? 'needs input' : p.title),
          key: const Key('agent-question'),
          maxLines: 2,
          overflow: TextOverflow.ellipsis,
          style: DeckHud.serif(40, DeckHud.ink).copyWith(height: 44 / 40),
        ),
        if (p.detail.isNotEmpty) ...[
          const SizedBox(height: 12),
          Container(
            color: DeckHud.panel,
            padding: const EdgeInsets.symmetric(horizontal: 18, vertical: 14),
            child: Text(
              p.detail,
              maxLines: 6,
              overflow: TextOverflow.ellipsis,
              style: DeckHud.rm(18, PageColors.text).copyWith(height: 1.4),
            ),
          ),
        ],
        if (p.context.isNotEmpty) ...[
          const SizedBox(height: 10),
          Text(
            p.context,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: DeckHud.rm(16, DeckHud.dim),
          ),
        ],
        const Spacer(),
        Text(
          note ?? 'type the answer at the terminal',
          key: note == null ? null : const Key('agent-note'),
          maxLines: 1,
          overflow: TextOverflow.ellipsis,
          style: DeckHud.rm(16, note == null ? DeckHud.dim : DeckHud.accent),
        ),
        const SizedBox(height: 16),
        Row(
          children: [
            ..._leadingBack(
              ink: DeckHud.ink,
              outline: PageColors.rule,
              pressedFill: DeckHud.ink,
              pressedInk: DeckHud.bg,
            ),
            Expanded(child: _terminalButton(a, openLabel(a))),
          ],
        ),
      ],
    );
  }

  /// "OPEN IN TERMINAL" as an underlined link (the permission card's
  /// footer).
  Widget _focusLink(Agent a, {required Color ink, required Color surface}) {
    final colors = flash.colors('focus', onAccent: surface == DeckHud.accent);
    return Pressable(
      key: const Key('agent-focus'),
      onTap: closing ? null : onFocus,
      builder: (context, pressed) {
        final fill = colors?.$1 ?? (pressed ? ink : null);
        final color = colors?.$2 ?? (pressed ? surface : ink);
        return Container(
          padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 6),
          decoration: fill == null ? null : BoxDecoration(color: fill),
          child: Text(
            flash.sent('focus') ? 'OPENED' : openLabel(a).toUpperCase(),
            style: DeckHud.rm(16, color, weight: 700, spacing: 1.92).copyWith(
              decoration: TextDecoration.underline,
              decorationColor: color,
              decorationThickness: 2,
            ),
          ),
        );
      },
    );
  }

  /// An outlined [openLabel] button (the dark prompt cards).
  Widget _terminalButton(Agent a, String label) {
    final colors = flash.colors('focus', onAccent: false);
    return AgentButton(
      key: const Key('agent-focus'),
      label: flash.sent('focus') ? 'opened' : label,
      onTap: busy ? null : onFocus,
      fill: colors?.$1 ?? PageColors.clear,
      ink: colors?.$2 ?? DeckHud.ink,
      outline: colors?.$1 ?? PageColors.rule,
      pressedFill: DeckHud.ink,
      pressedInk: DeckHud.bg,
      square: true,
      height: 64,
      fontSize: 18,
    );
  }

  /// The back button at the start of the bottom row (hosts without an edge
  /// swipe).
  List<Widget> _leadingBack({
    required Color ink,
    required Color outline,
    required Color pressedFill,
    required Color pressedInk,
    double size = 64,
  }) => [
    if (onBack != null) ...[
      CardBackButton(
        onTap: onBack!,
        ink: ink,
        outline: outline,
        pressedFill: pressedFill,
        pressedInk: pressedInk,
        square: true,
        size: size,
      ),
      const SizedBox(width: 14),
    ],
  ];
}
