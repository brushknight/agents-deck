import 'package:flutter/widgets.dart';

/// Matches the morph card's landed corner radius (the morph lerps to 26).
const _cardRadius = 26.0;

/// The card an agent's page sits in: rounded, filled with [fill] (orange
/// for a permission, dark otherwise), with an optional [border]. It is
/// designed on a 720 x 720 square; a host that gives it less room gets the
/// same page scaled down evenly, never reflowed into cut text.
///
/// Only the card is rounded; buttons, chips and boxes inside are square.
class CardFrame extends StatelessWidget {
  const CardFrame({
    super.key,
    required this.fill,
    this.border,
    required this.child,
  });

  final Color fill;
  final Color? border;
  final Widget child;

  @override
  Widget build(BuildContext context) => _DesignSquare(
    child: DecoratedBox(
      key: const Key('agent-card'),
      decoration: BoxDecoration(
        color: fill,
        borderRadius: BorderRadius.circular(_cardRadius),
        border: border == null ? null : Border.all(color: border!, width: 3),
      ),
      child: Padding(
        padding: const EdgeInsets.fromLTRB(36, 32, 36, 30),
        child: child,
      ),
    ),
  );
}

/// The page is designed on a 720 x 720 card. A host that gives it less room
/// gets the same page scaled down evenly, never reflowed into cut text.
class _DesignSquare extends StatelessWidget {
  const _DesignSquare({required this.child});

  final Widget child;

  @override
  Widget build(BuildContext context) => LayoutBuilder(
    builder: (context, box) {
      const design = 720.0;
      if (!box.hasBoundedWidth ||
          !box.hasBoundedHeight ||
          (box.maxWidth >= design && box.maxHeight >= design)) {
        return child;
      }
      return FittedBox(
        child: SizedBox.square(dimension: design, child: child),
      );
    },
  );
}
