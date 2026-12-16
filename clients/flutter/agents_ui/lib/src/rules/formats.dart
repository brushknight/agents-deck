/// Short texts the screens share: counts, durations, paths and reset times.
library;

import '../data/model/clock.dart';

/// Compact counts: 900, 1.5k, 84k, 410k, 1m, 3.1m.
String compactCount(int n) {
  String fmt(double v, String unit) {
    final s = v < 10 ? v.toStringAsFixed(1) : v.round().toString();
    return '${s.endsWith('.0') ? s.substring(0, s.length - 2) : s}$unit';
  }

  if (n < 1000) return '$n';
  if (n < 999500) return fmt(n / 1000, 'k');
  return fmt(n / 1000000, 'm');
}

/// Short elapsed time: 45s, 12m, 3h, 2d.
String shortDuration(Duration d) {
  if (d.inMinutes < 1) return '${d.inSeconds}s';
  if (d.inHours < 1) return '${d.inMinutes}m';
  if (d.inDays < 1) return '${d.inHours}h';
  return '${d.inDays}d';
}

/// Home directory folded to `~` (macOS and Linux homes).
String tildePath(String path) {
  final m = RegExp(r'^/(?:Users|home)/[^/]+').firstMatch(path);
  return m == null ? path : '~${path.substring(m.end)}';
}

/// When a limit comes back, short: "16:40" today, "thu 09:00" within the
/// week, "26 nov" later (local time).
String resetText(DateTime t, [DateTime? now]) {
  const days = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'];
  const months = [
    'jan',
    'feb',
    'mar',
    'apr',
    'may',
    'jun',
    'jul',
    'aug',
    'sep',
    'oct',
    'nov',
    'dec',
  ];
  final l = t.toLocal();
  final n = (now ?? deckNow()).toLocal();
  String two(int v) => v.toString().padLeft(2, '0');
  final hm = '${two(l.hour)}:${two(l.minute)}';
  if (l.year == n.year && l.month == n.month && l.day == n.day) return hm;
  if (l.difference(n) < const Duration(hours: 156)) {
    return '${days[l.weekday - 1]} $hm';
  }
  return '${l.day} ${months[l.month - 1]}';
}
