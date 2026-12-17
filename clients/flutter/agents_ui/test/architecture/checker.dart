// The checker behind architecture_test.dart, in the deck UI package and in
// the menu bar app (clients/macos/test/architecture_test.dart imports this
// file). It reads Dart source as text, so it needs nothing but dart:io: no
// analyzer, no pub package.
//
// The rules are in docs/frontend.md ("Flutter: the layers" and "The import
// rule"); the concepts and their owners are in docs/ui-concepts.md.

import 'dart:io';

/// The layers, from the bottom up. A file's layer is the first folder under
/// the package's layer root: `lib/src/atoms/pressable.dart` is an atom.
const layers = [
  'tokens',
  'art',
  'data',
  'rules',
  'atoms',
  'molecules',
  'organisms',
  'templates',
  'pages',
];

/// What each layer may import, besides the standard library, Flutter and
/// other packages. `data/model` is the model under `data/model/`,
/// `data/commands` is the commands interface `data/deck_commands.dart`, and
/// `data` is the rest of the data layer (queries, HTTP, the fake, the scope).
const mayImport = <String, Set<String>>{
  'tokens': {'tokens'},
  'art': {'art', 'tokens'},
  'data': {'data', 'data/model', 'data/commands'},
  'rules': {'rules', 'tokens', 'data/model'},
  'atoms': {'atoms', 'rules', 'art', 'tokens', 'data/model'},
  'molecules': {'molecules', 'atoms', 'rules', 'art', 'tokens', 'data/model'},
  'organisms': {
    'organisms',
    'molecules',
    'atoms',
    'rules',
    'art',
    'tokens',
    'data/model',
    'data/commands',
  },
  'templates': {
    'templates',
    'organisms',
    'molecules',
    'atoms',
    'rules',
    'art',
    'tokens',
  },
  'pages': {
    'pages',
    'templates',
    'organisms',
    'molecules',
    'atoms',
    'rules',
    'art',
    'tokens',
    'data',
    'data/model',
    'data/commands',
  },
};

/// Layers that draw nothing: they don't import Flutter's widget libraries.
const drawsNothing = {'data', 'rules'};
const widgetLibraries = [
  'package:flutter/widgets.dart',
  'package:flutter/material.dart',
  'package:flutter/cupertino.dart',
  'package:flutter/rendering.dart',
  'package:flutter/services.dart',
  'package:flutter/animation.dart',
  'package:flutter/gestures.dart',
  'package:flutter/scheduler.dart',
];

/// Layers where a colour may be written as a number (`Color(0x...)`).
const colourLayers = {'tokens', 'art'};

/// A Flutter package the checker reads.
class Package {
  const Package({
    required this.key,
    required this.name,
    required this.layerRoot,
    this.exempt = const {},
  });

  /// The prefix of this package's owners in docs/ui-concepts.md: `ui` or
  /// `menubar`.
  final String key;

  /// The name in pubspec.yaml, for `package:` imports of its own files.
  final String name;

  /// Where the layer folders are, from the package folder: `lib/src`.
  final String layerRoot;

  /// Files outside the layers on purpose: the public library, `main.dart`.
  /// They need no layer, but the other rules hold for them.
  final Set<String> exempt;
}

/// The deck UI package, clients/flutter/agents_ui.
const deckUi = Package(
  key: 'ui',
  name: 'agents_deck_ui',
  layerRoot: 'lib/src',
  exempt: {'lib/agents_deck_ui.dart'},
);

/// The menu bar app, clients/macos.
const menuBar = Package(
  key: 'menubar',
  name: 'agents_deck_menubar',
  layerRoot: 'lib',
  exempt: {'lib/main.dart'},
);

/// One row of the concept table in docs/ui-concepts.md.
class Concept {
  const Concept(this.name, this.owner, this.names, {this.built = true});

  /// "agent details".
  final String name;

  /// `ui:organisms/agent_details.dart`, or '' when Flutter has none.
  final String owner;

  /// Names that belong to the concept: exact, or with `*` for any letters.
  final List<String> names;

  /// False when the Flutter cell says "(not built)": the owner is named but
  /// its file does not exist yet.
  final bool built;

  bool matches(String declared) =>
      names.any((n) => _glob(n).hasMatch(declared));
}

RegExp _glob(String pattern) =>
    RegExp('^${pattern.split('*').map(RegExp.escape).join(r'\w*')}\$');

/// Reads the concept table: the one whose header has the columns "concept",
/// "Flutter" and "Flutter names". The Flutter cell holds one owner in
/// backticks, or none when Flutter has no such thing; the names cell holds
/// names in backticks, separated by commas. "(not built)" after the owner
/// means its file does not exist yet.
List<Concept> parseConcepts(String markdown) {
  final out = <Concept>[];
  List<String>? header;
  for (final raw in markdown.split('\n')) {
    final line = raw.trim();
    if (!line.startsWith('|')) {
      header = null;
      continue;
    }
    final cells = line
        .substring(1, line.endsWith('|') ? line.length - 1 : line.length)
        .split('|')
        .map((c) => c.trim())
        .toList();
    if (header == null) {
      header = cells;
      continue;
    }
    if (cells.every((c) => RegExp(r'^:?-+:?$').hasMatch(c))) continue;
    final ci = header.indexOf('concept'),
        fi = header.indexOf('Flutter'),
        ni = header.indexOf('Flutter names');
    if (ci < 0 || fi < 0 || ni < 0 || cells.length != header.length) continue;
    final ticked = RegExp('`([^`]*)`');
    final owner = ticked.firstMatch(cells[fi])?.group(1) ?? '';
    final names = [
      for (final m in ticked.allMatches(cells[ni]))
        for (final n in m.group(1)!.split(','))
          if (n.trim().isNotEmpty) n.trim(),
    ];
    out.add(
      Concept(
        cells[ci],
        owner,
        names,
        built: !cells[fi].contains('(not built)'),
      ),
    );
  }
  return out;
}

/// One line of an allowlist.
class Entry {
  const Entry(this.key, this.line);
  final String key;
  final int line;
}

/// Reads an allowlist: one entry per line, `#` starts a comment.
List<Entry> parseAllowlist(String text) {
  final out = <Entry>[];
  final lines = text.split('\n');
  for (var i = 0; i < lines.length; i++) {
    final key = lines[i]
        .split('#')
        .first
        .trim()
        .split(RegExp(r'\s+'))
        .join(' ');
    if (key.isNotEmpty) out.add(Entry(key, i + 1));
  }
  return out;
}

/// The Dart files under `lib/` of the package at [dir], by their path from
/// [dir] (`lib/src/widgets.dart`), with their text.
Map<String, String> readLib(String dir) {
  final out = <String, String>{};
  final lib = Directory('$dir/lib');
  for (final f in lib.listSync(recursive: true).whereType<File>()) {
    if (!f.path.endsWith('.dart')) continue;
    final rel = f.path.substring(dir.length + 1).replaceAll(r'\', '/');
    out[rel] = f.readAsStringSync();
  }
  return out;
}

/// The layer of [path], or '' when it is in no layer folder.
String layerOf(Package p, String path) {
  if (!path.startsWith('${p.layerRoot}/')) return '';
  final rest = path.substring(p.layerRoot.length + 1);
  final slash = rest.indexOf('/');
  if (slash < 0) return '';
  final first = rest.substring(0, slash);
  return layers.contains(first) ? first : '';
}

/// What an import of [path] counts as in [mayImport].
String kindOf(Package p, String path) {
  final l = layerOf(p, path);
  if (l != 'data') return l;
  if (path.startsWith('${p.layerRoot}/data/model/')) return 'data/model';
  if (path == '${p.layerRoot}/data/deck_commands.dart') return 'data/commands';
  return 'data';
}

final _importLine = RegExp(
  r'''^\s*(import|export|part(?:\s+of)?)\s+['"]([^'"]+)['"]''',
  multiLine: true,
);

/// The files of the package that [path] imports or exports, by their path
/// from the package folder, and the other libraries it imports as written.
({List<String> local, List<String> other, bool part}) importsOf(
  Package p,
  String path,
  String text,
) {
  final local = <String>[], other = <String>[];
  var part = false;
  final dir = path.substring(0, path.lastIndexOf('/'));
  for (final m in _importLine.allMatches(text)) {
    final kind = m.group(1)!, uri = m.group(2)!;
    if (kind.startsWith('part')) {
      part = true;
      continue;
    }
    if (uri.startsWith('package:${p.name}/')) {
      local.add('lib/${uri.substring('package:${p.name}/'.length)}');
    } else if (uri.contains(':')) {
      other.add(uri);
    } else {
      local.add(_normalize('$dir/$uri'));
    }
  }
  return (local: local, other: other, part: part);
}

String _normalize(String path) {
  final out = <String>[];
  for (final s in path.split('/')) {
    if (s == '..') {
      if (out.isNotEmpty) out.removeLast();
    } else if (s != '.' && s.isNotEmpty) {
      out.add(s);
    }
  }
  return out.join('/');
}

const _notTypes = {
  'return',
  'await',
  'yield',
  'throw',
  'new',
  'const',
  'final',
  'var',
  'else',
  'case',
  'if',
  'for',
  'while',
  'switch',
  'assert',
  'super',
  'this',
  'late',
  'in',
  'is',
  'as',
  'do',
  'catch',
  'on',
  'when',
};
final _typeDecl = RegExp(
  r'^\s*(?:(?:abstract|sealed|base|final|interface|mixin)\s+)*(?:class|mixin|enum|extension|typedef)\s+(\w+)',
);
final _funcDecl = RegExp(
  r'^\s*(?:(?:static|external)\s+)*([A-Za-z_]\w*)(?:<[^()=;]*>)?\??\s+(\w+)\s*(?:<[^()=;]*>)?\(',
);

/// The classes, mixins, enums, extensions, typedefs, functions and methods
/// that [text] declares, by name, with their line.
List<(String, int)> declarations(String text) {
  final out = <(String, int)>[];
  final lines = text.split('\n');
  for (var i = 0; i < lines.length; i++) {
    final line = lines[i];
    final t = line.trimLeft();
    if (t.startsWith('//') || t.startsWith('*') || t.startsWith('/*')) continue;
    final type = _typeDecl.firstMatch(line);
    if (type != null) {
      out.add((type.group(1)!, i + 1));
      continue;
    }
    final f = _funcDecl.firstMatch(line);
    if (f != null && !_notTypes.contains(f.group(1))) {
      out.add((f.group(2)!, i + 1));
    }
  }
  return out;
}

/// How many times [text] writes a colour as a number, outside comments.
int colourLiterals(String text) {
  var n = 0;
  for (final line in text.split('\n')) {
    final code = line.split('//').first;
    n += 'Color(0x'.allMatches(code).length;
  }
  return n;
}

/// The owner path of [c] from the package folder, if [c]'s owner is in [p].
String? ownerIn(Package p, Concept c) {
  final colon = c.owner.indexOf(':');
  if (colon < 0 || c.owner.substring(0, colon) != p.key) return null;
  return '${p.layerRoot}/${c.owner.substring(colon + 1)}';
}

/// Everything in [files] that breaks a rule today, as allowlist keys, with
/// why. Colour counts are apart, by file.
({Map<String, String> broken, Map<String, int> colours}) findBroken(
  Package p,
  Map<String, String> files,
  List<Concept> concepts,
) {
  final broken = <String, String>{};
  final colours = <String, int>{};
  final paths = files.keys.toList()..sort();
  for (final path in paths) {
    final text = files[path]!;
    final layer = layerOf(p, path);
    if (layer == '' && !p.exempt.contains(path)) {
      broken['$path has no layer'] =
          'move it into a layer folder under ${p.layerRoot}: ${layers.join(', ')}';
    }
    final imps = importsOf(p, path, text);
    if (imps.part) {
      broken['$path uses part'] =
          'one library per file: no part or part of; make the piece its own widget';
    }
    if (layer != '') {
      for (final to in imps.local) {
        final kind = kindOf(p, to);
        // A file not moved yet has its own line.
        if (kind == '' || p.exempt.contains(to)) continue;
        if (!mayImport[layer]!.contains(kind)) {
          broken['$path -> $to'] =
              '$layer may import ${mayImport[layer]!.join(', ')}; not $kind';
        }
      }
      if (drawsNothing.contains(layer)) {
        for (final lib in imps.other) {
          if (widgetLibraries.contains(lib)) {
            broken['$path -> $lib'] =
                '$layer draws nothing: no Flutter widget libraries';
          }
        }
      }
    }
    final n = colourLiterals(text);
    if (n > 0 && !colourLayers.contains(layer)) colours[path] = n;
    for (final (name, line) in declarations(text)) {
      for (final c in concepts) {
        if (!c.matches(name)) continue;
        final owner = ownerIn(p, c);
        if (owner == path) continue;
        final where = c.owner.isEmpty
            ? 'Flutter has no ${c.name} yet: add its owner to docs/ui-concepts.md first'
            : 'its one place is ${c.owner}';
        broken['${c.name}: $name in $path'] = 'line $line; $where';
      }
    }
  }
  return (broken: broken, colours: colours);
}

final _colourEntry = RegExp(r'^(\S+) has (\d+) Color\(0x$');

/// One message per problem: a rule broken and not on the allowlist, an
/// allowlist line that is wrong or no longer needed, a colour count that
/// went up or down. [file] names the allowlist in messages.
List<String> check(
  Package p,
  Map<String, String> files,
  List<Concept> concepts,
  List<Entry> allow, {
  String file = 'test/architecture_allowlist.txt',
}) {
  final problems = <String>[];
  for (final c in concepts) {
    if (c.owner.isNotEmpty &&
        !RegExp(
          r'^(ui|menubar):[a-z_]+/[a-z0-9_/]+\.dart$',
        ).hasMatch(c.owner)) {
      problems.add(
        'docs/ui-concepts.md: ${c.name}: the Flutter owner "${c.owner}" is not ui:<layer>/<file>.dart or menubar:<layer>/<file>.dart',
      );
    } else if (c.owner.isNotEmpty &&
        !layers.contains(c.owner.split(':')[1].split('/').first)) {
      problems.add(
        'docs/ui-concepts.md: ${c.name}: "${c.owner}" is in no layer folder',
      );
    }
  }
  final found = findBroken(p, files, concepts);
  final allowed = <String>{}, seen = <String>{};
  final colourAllowed = <String, int>{};
  for (final e in allow) {
    final colour = _colourEntry.firstMatch(e.key);
    final path = e.key.split(' ').first;
    if (seen.contains(colour?.group(1) ?? e.key)) {
      problems.add(
        '$file:${e.line}: "${e.key}" is listed twice: delete this line',
      );
      continue;
    }
    seen.add(colour?.group(1) ?? e.key);
    final subject =
        colour?.group(1) ??
        (e.key.contains(': ') ? e.key.split(' in ').last : path);
    if (layerOf(p, subject) != '') {
      problems.add(
        '$file:${e.line}: "${e.key}": files in the layer folders get no lines; fix it instead',
      );
      continue;
    }
    if (colour != null) {
      final want = int.parse(colour.group(2)!),
          have = found.colours[colour.group(1)] ?? 0;
      if (have == 0) {
        problems.add(
          '$file:${e.line}: "${e.key}" is no longer needed: delete this line',
        );
        continue;
      }
      if (have < want) {
        problems.add(
          '$file:${e.line}: ${colour.group(1)} now has $have Color(0x, not $want: change the number to $have',
        );
      }
      colourAllowed[colour.group(1)!] = want;
      continue;
    }
    if (!found.broken.containsKey(e.key)) {
      problems.add(
        '$file:${e.line}: "${e.key}" is no longer needed: delete this line',
      );
      continue;
    }
    allowed.add(e.key);
  }
  for (final k in found.broken.keys.toList()..sort()) {
    if (!allowed.contains(k)) {
      problems.add(
        '$k: ${found.broken[k]} (docs/frontend.md; the allowlist only shrinks)',
      );
    }
  }
  for (final path in found.colours.keys.toList()..sort()) {
    final have = found.colours[path]!, may = colourAllowed[path];
    if (may == null || have > may) {
      problems.add(
        '$path has $have Color(0x${may == null ? '' : ', the allowlist says $may'}: '
        'colours come from tokens (or art, for pixel art); docs/frontend.md',
      );
    }
  }
  return problems;
}

/// One message per row of docs/ui-concepts.md whose owner is in [p] and is
/// wrong: its file is not in [files], or it declares none of the concept's
/// names (so it does not own that concept), or it exists while the row still
/// says "(not built)".
List<String> checkOwners(
  Package p,
  Map<String, String> files,
  List<Concept> concepts,
) {
  final problems = <String>[];
  for (final c in concepts) {
    final path = ownerIn(p, c);
    if (path == null) continue;
    final text = files[path];
    if (!c.built) {
      if (text != null) {
        problems.add(
          'docs/ui-concepts.md: ${c.name}: ${c.owner} is there now: drop "(not built)"',
        );
      }
      continue;
    }
    if (text == null) {
      problems.add(
        'docs/ui-concepts.md: ${c.name}: ${c.owner} is not there: point the row at the file that draws it, or mark it "(not built)"',
      );
      continue;
    }
    if (c.names.isEmpty) continue;
    final declared = declarations(text).map((d) => d.$1);
    if (!declared.any(c.matches)) {
      problems.add(
        'docs/ui-concepts.md: ${c.name}: $path declares none of ${c.names.join(', ')}',
      );
    }
  }
  return problems;
}
