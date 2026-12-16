import 'package:flutter/widgets.dart';

/// A slim bar: [value] of it filled (the pet's level, how far an egg is).
class LevelBar extends StatelessWidget {
  const LevelBar(
    this.value, {
    super.key,
    required this.width,
    required this.height,
    required this.fill,
    required this.track,
  });

  final double value;
  final double width;
  final double height;
  final Color fill;
  final Color track;

  @override
  Widget build(BuildContext context) => SizedBox(
    width: width,
    height: height,
    child: ColoredBox(
      color: track,
      child: FractionallySizedBox(
        alignment: Alignment.centerLeft,
        widthFactor: value.clamp(0.0, 1.0),
        child: ColoredBox(color: fill),
      ),
    ),
  );
}
