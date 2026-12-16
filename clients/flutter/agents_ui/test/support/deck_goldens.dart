import 'dart:io';
import 'dart:ui' as ui;

import 'package:agents_deck_ui/agents_deck_ui.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

/// What every test in both Flutter packages starts with (each package's
/// test/flutter_test_config.dart calls it): the bundled fonts, a pinned
/// clock, and a golden comparator with a small tolerance.
///
/// [fontsDir] is this package's fonts folder, from where `flutter test` runs.
Future<void> setUpDeckTests({required String fontsDir}) async {
  // The test binding answers every HTTP request with a 400; the client's
  // tests talk to real local servers, so keep the platform's client.
  final http = HttpOverrides.current;
  TestWidgetsFlutterBinding.ensureInitialized();
  HttpOverrides.global = http;
  await loadDeckFonts(fontsDir);
  deckNow = () => deckTestNow;
  final base = (goldenFileComparator as LocalFileComparator).basedir;
  goldenFileComparator = DeckGoldenComparator(base.resolve('golden_test.dart'));
}

/// The time every test sees: a Tuesday afternoon, local time, so "14:12" and
/// "resets thu 09:00" read the same in every time zone.
final deckTestNow = DateTime(2026, 11, 24, 14, 12);

/// The deck's three fonts, from the files the app bundles, so text renders
/// the same on every machine (a family nobody loads falls back to the test
/// font, which is the same everywhere too).
Future<void> loadDeckFonts(String fontsDir) async {
  for (final (family, file) in [
    ('RobotoMono', 'RobotoMono.ttf'),
    ('ShareTechMono', 'ShareTechMono-Regular.ttf'),
    ('InstrumentSerif', 'InstrumentSerif-Regular.ttf'),
  ]) {
    final data = File('$fontsDir/$file').readAsBytesSync();
    await (FontLoader(
      'packages/agents_deck_ui/$family',
    )..addFont(Future.value(ByteData.view(data.buffer)))).load();
  }
}

/// Compares a golden with a small tolerance, for anti-aliasing that differs
/// between machines and nothing more.
///
/// A pixel counts as changed when one of its channels (red, green, blue,
/// alpha) is off by more than [channelTolerance] out of 255. The test fails
/// when more than [pixelTolerance] pixels changed, or the size differs.
/// Moving a widget by 1 px changes every pixel along its edges, which is far
/// more than that: a 1 px shift always fails.
class DeckGoldenComparator extends LocalFileComparator {
  DeckGoldenComparator(super.testFile);

  static const channelTolerance = 8;
  static const pixelTolerance = 16;

  @override
  Future<bool> compare(Uint8List imageBytes, Uri golden) async {
    final goldenBytes = Uint8List.fromList(await getGoldenBytes(golden));
    final result = await GoldenFileComparator.compareLists(
      imageBytes,
      goldenBytes,
    );
    if (result.passed) {
      result.dispose();
      return true;
    }
    final changed = await changedPixels(imageBytes, goldenBytes);
    if (changed != null && changed <= pixelTolerance) {
      result.dispose();
      return true;
    }
    final error = await generateFailureOutput(result, golden, basedir);
    result.dispose();
    throw FlutterError(
      '$error\n'
      '${changed == null ? 'The size differs.' : '$changed pixels changed by more than $channelTolerance/255 (up to $pixelTolerance may).'}',
    );
  }

  /// How many pixels differ by more than [channelTolerance] in a channel;
  /// null when the two images are not the same size.
  static Future<int?> changedPixels(Uint8List a, Uint8List b) async {
    final (pa, wa, ha) = await _rgba(a);
    final (pb, wb, hb) = await _rgba(b);
    if (wa != wb || ha != hb) return null;
    var changed = 0;
    for (var i = 0; i < pa.length; i += 4) {
      for (var c = 0; c < 4; c++) {
        if ((pa[i + c] - pb[i + c]).abs() > channelTolerance) {
          changed++;
          break;
        }
      }
    }
    return changed;
  }

  static Future<(Uint8List, int, int)> _rgba(Uint8List png) async {
    final codec = await ui.instantiateImageCodec(png);
    final frame = await codec.getNextFrame();
    final image = frame.image;
    final data = await image.toByteData(format: ui.ImageByteFormat.rawRgba);
    final out = (data!.buffer.asUint8List(), image.width, image.height);
    image.dispose();
    codec.dispose();
    return out;
  }
}
