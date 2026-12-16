import 'package:flutter/foundation.dart';

@immutable
class SseEvent {
  const SseEvent(this.event, this.data, {this.id});

  /// Event type (`message` when the frame had no `event:` field).
  final String event;
  final String data;
  final String? id;
}

/// Incremental `text/event-stream` parser (WHATWG rules): feed decoded
/// chunks as they arrive — split anywhere, even inside a CRLF — and get
/// back the events they complete. Comment lines (`: ping`) are dropped,
/// multi-line `data:` fields join with `\n`, a frame without data is not
/// dispatched.
class SseParser {
  final _line = StringBuffer();
  final _data = StringBuffer();
  bool _hasData = false;
  String _event = '';
  String? _id;
  bool _skipLf = false;

  List<SseEvent> add(String chunk) {
    final out = <SseEvent>[];
    for (var i = 0; i < chunk.length; i++) {
      final c = chunk.codeUnitAt(i);
      if (_skipLf) {
        _skipLf = false;
        if (c == 0x0A) continue; // second half of a CRLF split across chunks
      }
      if (c == 0x0D || c == 0x0A) {
        _skipLf = c == 0x0D;
        final ev = _endLine(_line.toString());
        _line.clear();
        if (ev != null) out.add(ev);
      } else {
        _line.writeCharCode(c);
      }
    }
    return out;
  }

  SseEvent? _endLine(String line) {
    if (line.isEmpty) return _dispatch();
    if (line.startsWith(':')) return null; // comment / keep-alive
    final colon = line.indexOf(':');
    final field = colon < 0 ? line : line.substring(0, colon);
    var value = colon < 0 ? '' : line.substring(colon + 1);
    if (value.startsWith(' ')) value = value.substring(1);
    switch (field) {
      case 'event':
        _event = value;
      case 'data':
        if (_hasData) _data.write('\n');
        _data.write(value);
        _hasData = true;
      case 'id':
        if (!value.contains('\u0000')) _id = value;
      default:
        break; // retry / unknown fields: ignored
    }
    return null;
  }

  SseEvent? _dispatch() {
    final ev = _hasData
        ? SseEvent(
            _event.isEmpty ? 'message' : _event,
            _data.toString(),
            id: _id,
          )
        : null;
    _data.clear();
    _hasData = false;
    _event = '';
    return ev;
  }
}
