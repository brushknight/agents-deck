import 'package:flutter/widgets.dart';

import '../tokens/deck_hud.dart';
import '../tokens/deck_tokens.dart';

/// One rounded bar per page under the deck: the current one wide and bright,
/// another page's orange when an agent there needs you. Tap one to go there.
/// At the far left, an outlined mark for the "Needs you" screen, with how
/// many agents are on it while you are elsewhere.
class PageBars extends StatelessWidget {
  const PageBars({
    super.key,
    required this.pages,
    required this.current,
    required this.hot,
    required this.attention,
    required this.onTap,
    required this.onAttention,
  });

  final int pages;

  /// The page shown; -1 = the "Needs you" screen.
  final int current;
  final Set<int> hot;

  /// Agents on the "Needs you" screen.
  final int attention;
  final ValueChanged<int> onTap;
  final VoidCallback onAttention;

  @override
  Widget build(BuildContext context) {
    final here = current < 0;
    final lit = here || attention > 0;
    return Semantics(
      label: here ? 'needs you' : 'page ${current + 1} of $pages',
      child: Row(
        key: const Key('agents-pager'),
        mainAxisAlignment: MainAxisAlignment.center,
        children: [
          Semantics(
            button: true,
            label: attention == 0 ? 'needs you' : '$attention need you',
            child: GestureDetector(
              key: const Key('agents-page-attention'),
              behavior: HitTestBehavior.opaque,
              onTap: onAttention,
              child: Padding(
                padding: const EdgeInsets.fromLTRB(6, 6, 12, 6),
                child: Row(
                  children: [
                    if (!here && attention > 0) ...[
                      Text(
                        '$attention',
                        key: const Key('agents-attention-count'),
                        style: DeckHud.rm(15, DeckHud.accent, weight: 600),
                      ),
                      const SizedBox(width: 7),
                    ],
                    AnimatedContainer(
                      duration: const Duration(milliseconds: 200),
                      width: here ? 56 : 30,
                      height: 10,
                      decoration: BoxDecoration(
                        color: here ? DeckHud.accent : null,
                        border: Border.all(
                          color: lit ? DeckHud.accent : DeckHud.dim,
                          width: 2,
                        ),
                        borderRadius: BorderRadius.circular(5),
                      ),
                    ),
                  ],
                ),
              ),
            ),
          ),
          for (var p = 0; p < pages; p++)
            GestureDetector(
              key: Key('agents-page-$p'),
              behavior: HitTestBehavior.opaque,
              onTap: () => onTap(p),
              child: Padding(
                padding: const EdgeInsets.symmetric(
                  horizontal: 6,
                  vertical: 12,
                ),
                child: AnimatedContainer(
                  duration: const Duration(milliseconds: 200),
                  width: p == current ? 56 : 30,
                  height: 8,
                  decoration: BoxDecoration(
                    // Where you are is always bright; other pages turn
                    // orange when an agent there needs you.
                    color: p == current
                        ? DeckHud.ink
                        : (hot.contains(p)
                              ? DeckHud.accent
                              : DeckTokens.ringTrack),
                    borderRadius: BorderRadius.circular(4),
                  ),
                ),
              ),
            ),
        ],
      ),
    );
  }
}
