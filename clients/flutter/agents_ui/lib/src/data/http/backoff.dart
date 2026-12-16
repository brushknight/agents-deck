/// Reconnect delays: 1 s, 2 s, 4 s, 8 s, then 10 s flat; [reset] after a
/// connection actually delivered state.
class Backoff {
  Backoff({
    this.initial = const Duration(seconds: 1),
    this.max = const Duration(seconds: 10),
  });

  final Duration initial;
  final Duration max;
  int _attempt = 0;

  Duration next() {
    final ms = initial.inMilliseconds * (1 << _attempt.clamp(0, 20));
    if (ms < max.inMilliseconds) _attempt++;
    return Duration(
      milliseconds: ms < max.inMilliseconds ? ms : max.inMilliseconds,
    );
  }

  void reset() => _attempt = 0;
}
