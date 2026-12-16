/// The pixel hat an agent wears, picked by its working folder (or by hand).
library;

import 'dart:convert';

import 'json.dart';

class AgentHat {
  const AgentHat({required this.shape, required this.color, this.auto = true});

  /// One of [hatShapes].
  final String shape;

  /// One of [hatColors].
  final String color;

  /// Picked by the daemon's hash of the folder, not by hand.
  final bool auto;

  static AgentHat? fromJson(Object? j) {
    if (j is! Map<String, dynamic>) return null;
    final shape = jsonStr(j['shape']), color = jsonStr(j['color']);
    if (shape.isEmpty) return null;
    return AgentHat(shape: shape, color: color, auto: j['auto'] == true);
  }

  @override
  bool operator ==(Object other) =>
      other is AgentHat &&
      other.shape == shape &&
      other.color == color &&
      other.auto == auto;

  @override
  int get hashCode => Object.hash(shape, color, auto);
}

/// Every hat shape, in the daemon's order.
const hatShapes = [
  'hard hat',
  'cap',
  'beanie',
  'helmet',
  'wizard',
  'beret',
  'chef',
  'crown',
  'headphones',
  'propeller',
  'top hat',
  'cowboy',
  'bandana',
];

/// The daemon's automatic hat for a working folder: FNV-1a 32 of the path
/// picks the shape and (from the next byte) the colour. The daemon sends the
/// hat itself; this mirrors it for demos and tests.
AgentHat autoHatFor(String folder) {
  var f = folder;
  while (f.length > 1 && f.endsWith('/')) {
    f = f.substring(0, f.length - 1);
  }
  var h = 0x811C9DC5;
  for (final b in utf8.encode(f)) {
    h ^= b;
    h = (h * 0x01000193) & 0xFFFFFFFF;
  }
  return AgentHat(
    shape: hatShapes[h % hatShapes.length],
    color: hatColors[(h >> 8) % hatColors.length],
  );
}

/// Every hat colour (never the status orange).
const hatColors = [
  'teal',
  'blue',
  'yellow',
  'green',
  'purple',
  'pink',
  'sky',
  'ink',
];
