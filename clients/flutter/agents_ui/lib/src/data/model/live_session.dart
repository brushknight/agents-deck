import 'json.dart';

/// A Claude session started by hand in another terminal (`GET /v1/live`),
/// which can be added to the deck (watched).
class LiveSession {
  const LiveSession({
    required this.sessionId,
    required this.title,
    required this.folder,
    this.started,
    this.onBoard = false,
    this.background = false,
  });

  final String sessionId;
  final String title;
  final String folder;
  final DateTime? started;
  final bool onBoard;

  /// Runs without a terminal (`claude --bg`, or one the desktop app runs).
  final bool background;

  static LiveSession fromJson(Map<String, dynamic> j) => LiveSession(
    sessionId: jsonStr(j['sessionId']),
    title: jsonStr(j['title']),
    folder: jsonStr(j['folder']),
    started: jsonTime(j['started']),
    onBoard: j['onBoard'] == true,
    background: j['background'] == true,
  );
}
