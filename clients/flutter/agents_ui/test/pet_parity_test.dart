// The pets and hats, cell for cell, against the web dashboard's art.
//
// testdata/ui/pet-golden.json (at the repo root) holds a hash of every
// frame the web draws: each pet stage, egg, mood and pose, bare-headed and
// in every hat, the hats in every colour, and every hat on its own (still
// and each working frame, on the critter and on the onigiri). This test
// draws the same cases from the Flutter art (petCellsAt for the pets, the
// hatArt grids for the hats) and hashes them the same way. The JSON is
// written by firmware/deck-link/tools/pet_golden.mjs --json from pets.js,
// pet-poses.js and deck-core.js; a node test checks it is up to date.
//
// The cases that differ today are on test/pet_parity_allowlist.txt, each
// with its reason. The list only shrinks: fix the art instead of adding a
// line (docs/frontend.md). To see one case drawn by Flutter:
//   PET_PARITY_DUMP='pet grown/fed/run/none' flutter test test/pet_parity_test.dart
import 'dart:convert';
import 'dart:io';

import 'package:agents_deck_ui/agents_deck_ui.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';

const _golden = '../../../testdata/ui/pet-golden.json';
const _allowlist = 'test/pet_parity_allowlist.txt';

/// The web's pose names (pet-poses.js) as critter poses.
const _poses = {
  'think': CritterPose.think,
  'read': CritterPose.read,
  'write': CritterPose.write,
  'bash': CritterPose.bash,
  'web': CritterPose.web,
  'plan': CritterPose.plan,
  'delegate': CritterPose.delegate,
  'compact': CritterPose.compact,
  'run': CritterPose.run,
  'wait': CritterPose.wait,
  'err': CritterPose.error,
  'idle': CritterPose.idle,
  'start': CritterPose.starting,
  'exit': CritterPose.exited,
  'celebrate': CritterPose.celebrate,
  'hungry': CritterPose.hungry,
};

/// FNV-1a, 32 bits, as pet_golden.mjs hashes.
String _fnv(String s) {
  var h = 0x811c9dc5;
  for (final c in s.codeUnits) {
    h ^= c;
    h = (h * 0x01000193) & 0xFFFFFFFF;
  }
  return h.toRadixString(16).padLeft(8, '0');
}

String _hex(Color c) =>
    '#${(c.toARGB32() & 0xFFFFFF).toRadixString(16).padLeft(6, '0').toUpperCase()}';

/// A number as JavaScript prints it: 2, -0.5.
String _num(num v) =>
    v == v.roundToDouble() ? v.toInt().toString() : v.toString();

/// One cell or rect: x, y, w, h, colour.
typedef _Rect = (num, num, num, num, String);

List<_Rect> _sorted(Iterable<_Rect> cells) => cells.toList()
  ..sort((a, b) {
    final y = a.$2.compareTo(b.$2);
    return y != 0 ? y : a.$1.compareTo(b.$1);
  });

/// The box and the colours (indices into [palette]) of [cells], as the
/// JSON describes a case's first frame.
(List<num>, List<int>) _describe(List<_Rect> cells, List<String> palette) {
  if (cells.isEmpty) return (const [], const []);
  num x0 = cells.first.$1, y0 = cells.first.$2, x1 = x0, y1 = y0;
  for (final (x, y, w, h, _) in cells) {
    if (x < x0) x0 = x;
    if (y < y0) y0 = y;
    if (x + w > x1) x1 = x + w;
    if (y + h > y1) y1 = y + h;
  }
  final pal = {for (final c in cells) palette.indexOf(c.$5)}.toList()..sort();
  return ([x0, y0, x1 - x0, y1 - y0], pal);
}

/// A pet case id: stage (egg-whole, egg-cracked, egg-ready), mood, pose,
/// and the hat as shape.colour or none.
(AgentPet, CritterPose) _pet(String id) {
  final [stagePart, mood, pose, hatPart] = id.split('/');
  final [stage, ...egg] = stagePart.split('-');
  final dot = hatPart.lastIndexOf('.');
  final hat = hatPart == 'none'
      ? null
      : AgentHat(
          shape: hatPart.substring(0, dot),
          color: hatPart.substring(dot + 1),
        );
  final eggKind = egg.isEmpty ? '' : egg.first;
  return (
    AgentPet(
      stage: stage,
      mood: mood,
      ate: stage == 'egg' ? (eggKind == 'cracked' ? 40000 : 100) : 1000000,
      ready: eggKind == 'ready',
      hat: hat,
    ),
    _poses[pose]!,
  );
}

List<_Rect> _petCells(AgentPet pet, CritterPose pose, int ms) => _sorted([
  for (final MapEntry(key: (x, y), value: c) in petCellsAt(
    pet,
    PetDraw(pose: pose),
    ms,
  ).entries)
    (x, y, 1, 1, _hex(c)),
]);

String _petHash(List<_Rect> cells) =>
    _fnv([for (final (x, y, _, _, c) in cells) '$x,$y,$c;'].join());

/// A hat frame's rects as the critter paints them: rows, then extras, then
/// (headphones) the ear cups; a later cell covers an earlier one.
List<_Rect> _hatCells(String shape, String color, bool onigiri, HatFrame f) {
  final (main, shade) = hatColor(color);
  final fill = {
    'a': _hex(main),
    'b': _hex(shade),
    'c': '#F7F4EC',
    'd': '#0A0A0A',
  };
  final out = <String, _Rect>{};
  void put(num x, num y, num w, num h, String? c) {
    if (c != null) out['$x,$y,$w,$h'] = (x, y, w, h, c);
  }

  for (final (r, row) in f.rows.indexed) {
    for (var c = 0; c < row.length; c++) {
      put(f.x + c, f.top + r, 1, 1, fill[row[c]]);
    }
  }
  for (final (x, y, k) in f.extras) {
    put(x, y, 1, 1, fill[k]);
  }
  if (shape == 'headphones') {
    for (final x in onigiri ? const [2, 11] : const [0, 13]) {
      put(x, onigiri ? -0.5 : 0, 1, 2, fill['b']);
    }
  }
  return _sorted(out.values);
}

String _hatHash(List<_Rect> cells) => _fnv(
  [
    for (final (x, y, w, h, c) in cells)
      '${_num(x)},${_num(y)},${_num(w)},${_num(h)},$c;',
  ].join(),
);

/// Every hat case Flutter has: id -> its cells.
Map<String, List<_Rect>> _flutterHats() => {
  for (final MapEntry(key: shape, value: art) in hatArt.entries)
    for (final color in hatColors)
      for (final oni in [false, true]) ...{
        '$shape/$color/${oni ? 'onigiri' : 'critter'}/still': _hatCells(
          shape,
          color,
          oni,
          oni ? art.onigiriStill : art.critterStill,
        ),
        for (final (i, f) in (oni ? art.onigiri : art.critter).indexed)
          '$shape/$color/${oni ? 'onigiri' : 'critter'}/$i': _hatCells(
            shape,
            color,
            oni,
            f,
          ),
      },
};

/// The allowlist: one glob per line ("*" is any run of characters), a
/// "#" and the reason after it.
class _Entry {
  _Entry(this.line, this.pattern, this.reason)
    : re = RegExp('^${pattern.split('*').map(RegExp.escape).join('.*')}\$');
  final String line;
  final String pattern;
  final String reason;
  final RegExp re;
}

List<_Entry> _readAllowlist() => [
  for (final raw in File(_allowlist).readAsLinesSync())
    if (raw.trim().isNotEmpty && !raw.trimLeft().startsWith('#'))
      _Entry(
        raw,
        raw.split('#').first.trim().replaceAll(RegExp(r'\s+'), ' '),
        raw.contains('#') ? raw.substring(raw.indexOf('#') + 1).trim() : '',
      ),
];

void main() {
  final golden =
      jsonDecode(File(_golden).readAsStringSync()) as Map<String, dynamic>;
  final ms = (golden['ms'] as List).cast<int>();
  final palette = (golden['palette'] as List).cast<String>();
  final pets = (golden['pets'] as List).cast<Map<String, dynamic>>();
  final hats = (golden['hats'] as List).cast<Map<String, dynamic>>();

  // Every case that differs: "pet <id>" or "hat <id>" -> what differs.
  final differ = <String, String>{};
  var compared = false;

  test('the JSON covers every stage, mood, pose, hat and colour', () {
    expect(pets.length, greaterThan(2000));
    final hatShapesThere = {
      for (final h in hats) (h['id'] as String).split('/').first,
    };
    expect(hatShapesThere, hatArt.keys.toSet(), reason: 'the same hats');
    expect(
      (golden['hatColors'] as Map).keys.toSet(),
      hatColors.toSet(),
      reason: 'the same hat colours',
    );
  });

  void compare() {
    if (compared) return;
    compared = true;
    for (final c in pets) {
      final id = c['id'] as String;
      final (pet, pose) = _pet(id);
      final want = (c['hash'] as List).cast<String>();
      final frames = [for (final t in ms) _petCells(pet, pose, t)];
      final bad = [
        for (var i = 0; i < ms.length; i++)
          if (_petHash(frames[i]) != want[i]) ms[i],
      ];
      if (bad.isEmpty) continue;
      final (box, pal) = _describe(frames.first, palette);
      final first =
          jsonEncode(box) == jsonEncode(c['box']) &&
              jsonEncode(pal) == jsonEncode(c['pal'])
          ? ''
          : '; frame 0 box/pal web ${jsonEncode(c['box'])} ${jsonEncode(c['pal'])}, '
                'flutter ${jsonEncode(box)} ${jsonEncode(pal)}';
      differ['pet $id'] = 'at ${bad.join(', ')} ms$first';
    }
    final mine = _flutterHats();
    final web = {for (final h in hats) h['id'] as String: h};
    for (final id in {...web.keys, ...mine.keys}) {
      final c = web[id], cells = mine[id];
      if (c == null) {
        differ['hat $id'] = 'only in Flutter';
      } else if (cells == null) {
        differ['hat $id'] = 'only on the web';
      } else if (_hatHash(cells) != c['hash']) {
        final (box, pal) = _describe(cells, palette);
        differ['hat $id'] =
            'web box ${jsonEncode(c['box'])} pal ${jsonEncode(c['pal'])}, '
            'flutter box ${jsonEncode(box)} pal ${jsonEncode(pal)}';
      }
    }
  }

  test('pets and hats draw as on the web, but for the allowlist', () {
    compare();
    final entries = _readAllowlist();
    for (final e in entries) {
      expect(e.reason, isNotEmpty, reason: '"${e.line}" needs a reason');
    }
    final unlisted = [
      for (final MapEntry(key: id, value: why) in differ.entries)
        if (!entries.any((e) => e.re.hasMatch(id))) '$id: $why',
    ]..sort();
    final stale = [
      for (final e in entries)
        if (!differ.keys.any(e.re.hasMatch)) e.line,
    ];
    expect(
      unlisted,
      isEmpty,
      reason:
          '${unlisted.length} cases draw differently from the web '
          '(make the art match; see the header of this test):\n'
          '${unlisted.take(60).join('\n')}',
    );
    expect(
      stale,
      isEmpty,
      reason:
          'these lines of $_allowlist match nothing that differs any '
          'more: delete them',
    );
  });

  final dump = Platform.environment['PET_PARITY_DUMP'];
  if (dump != null) {
    test('dump $dump', () {
      final [kind, id] = [dump.substring(0, 3), dump.substring(4)];
      final frames = kind == 'pet'
          ? [
              for (final t in ms)
                () {
                  final (pet, pose) = _pet(id);
                  return _petCells(pet, pose, t);
                }(),
            ]
          : [_flutterHats()[id] ?? const <_Rect>[]];
      for (final (i, cells) in frames.indexed) {
        final (box, _) = _describe(cells, palette);
        if (box.isEmpty) continue;
        final at = {for (final c in cells) '${_num(c.$1)},${_num(c.$2)}': c.$5};
        final sb = StringBuffer('$dump, frame $i, box $box\n');
        for (var y = box[1]; y < box[1] + box[3]; y++) {
          for (var x = box[0]; x < box[0] + box[2]; x++) {
            final c = at['${_num(x)},${_num(y)}'];
            sb.write(
              c == null
                  ? '.'
                  : String.fromCharCode(65 + palette.indexOf(c) % 58),
            );
          }
          sb.writeln();
        }
        // ignore: avoid_print
        print(sb);
      }
    });
  }
}
