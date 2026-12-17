import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';

import '../tokens/deck_hud.dart';

/// Opens an agent's card from its tile. The desk panel passes its own
/// tile-to-card morph (with the shell's back gesture); [CardMorph] is the
/// built-in one.
typedef AgentCardOpener =
    void Function(
      BuildContext tileContext,
      GlobalKey tileKey, {
      required String id,
      required Color fill,
      required Widget Function(VoidCallback close) builder,
    });

/// The built-in card opener: the card grows out of its tile to fill this
/// widget, and shrinks back into it on close.
class CardMorph extends StatefulWidget {
  const CardMorph({super.key, required this.child});

  final Widget child;

  static CardMorphState? of(BuildContext context) =>
      context.findAncestorStateOfType<CardMorphState>();

  /// An [AgentCardOpener] that uses the nearest [CardMorph].
  static void open(
    BuildContext tileContext,
    GlobalKey tileKey, {
    required String id,
    required Color fill,
    required Widget Function(VoidCallback close) builder,
  }) => of(tileContext)?.open(tileKey, fill: fill, builder: builder);

  @override
  State<CardMorph> createState() => CardMorphState();
}

class CardMorphState extends State<CardMorph>
    with SingleTickerProviderStateMixin {
  // Created in initState, not lazily: a lazy controller would be built for
  // the first time inside dispose() when no card was ever opened.
  late final AnimationController _t;
  final _area = GlobalKey();
  // The open card takes keyboard focus (Esc closes it); whatever had it
  // before (the deck, for its arrow keys) gets it back on close.
  final _cardFocus = FocusNode(debugLabel: 'card');
  FocusNode? _focusBefore;
  Rect? _from;
  Color _fill = DeckHud.bg;
  Widget Function(VoidCallback close)? _card;

  bool get isOpen => _card != null;

  @override
  void initState() {
    super.initState();
    _t = AnimationController(
      vsync: this,
      duration: const Duration(milliseconds: 260),
    );
  }

  void open(
    GlobalKey tileKey, {
    required Color fill,
    required Widget Function(VoidCallback close) builder,
  }) {
    if (isOpen) return;
    final tile = tileKey.currentContext?.findRenderObject() as RenderBox?;
    final area = _area.currentContext?.findRenderObject() as RenderBox?;
    if (tile != null && area != null && tile.hasSize) {
      final topLeft = tile.localToGlobal(Offset.zero, ancestor: area);
      _from = topLeft & tile.size;
    } else {
      _from = null;
    }
    setState(() {
      _fill = fill;
      _card = builder;
    });
    _focusBefore = FocusManager.instance.primaryFocus;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted && isOpen) _cardFocus.requestFocus();
    });
    _t.forward(from: 0);
  }

  void close() {
    final before = _focusBefore;
    _focusBefore = null;
    if (before != null && before.context != null) before.requestFocus();
    _t.reverse().whenComplete(() {
      if (mounted) setState(() => _card = null);
    });
  }

  @override
  void dispose() {
    _t.dispose();
    _cardFocus.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final card = _card;
    return LayoutBuilder(
      key: _area,
      builder: (context, box) {
        final full = Offset.zero & Size(box.maxWidth, box.maxHeight);
        return Stack(
          fit: StackFit.expand,
          children: [
            widget.child,
            if (card != null)
              AnimatedBuilder(
                animation: _t,
                builder: (context, child) {
                  if (_t.isDismissed) return const SizedBox.shrink(); // closed
                  final v = Curves.easeOutCubic.transform(_t.value);
                  final r = Rect.lerp(_from ?? full.deflate(40), full, v)!;
                  return Positioned.fromRect(
                    rect: r,
                    child: ClipRRect(
                      borderRadius: BorderRadius.circular(6 + 20 * v),
                      child: ColoredBox(
                        color: _fill,
                        child: Opacity(
                          opacity: ((v - 0.35) / 0.65).clamp(0.0, 1.0),
                          child: child,
                        ),
                      ),
                    ),
                  );
                },
                // Esc closes the card (keyboard hosts: the menu bar app).
                child: Focus(
                  focusNode: _cardFocus,
                  onKeyEvent: (_, e) {
                    if (e is KeyDownEvent &&
                        e.logicalKey == LogicalKeyboardKey.escape) {
                      close();
                      return KeyEventResult.handled;
                    }
                    return KeyEventResult.ignored;
                  },
                  child: SizedBox.fromSize(
                    size: full.size,
                    child: FittedBox(
                      fit: BoxFit.cover,
                      alignment: Alignment.topLeft,
                      child: SizedBox.fromSize(
                        size: full.size,
                        child: card(close),
                      ),
                    ),
                  ),
                ),
              ),
          ],
        );
      },
    );
  }
}
