import '../data/model/service_status.dart';

/// One part of the line: its words, the Settings page it opens, and whether
/// it wants attention (accent).
typedef StatusPart = ({String text, String page, bool attention});

/// What the line says, in order: the service, the boards, then whatever
/// wants attention.
List<StatusPart> statusParts(ServiceStatus s) {
  final parts = <StatusPart>[];
  switch (s.state) {
    case ServiceState.checking:
      return [(text: 'checking', page: 'troubleshoot', attention: false)];
    case ServiceState.notRunning:
      return [
        (
          text: s.starting ? 'starting' : 'not running',
          page: 'troubleshoot',
          attention: !s.starting,
        ),
      ];
    case ServiceState.running:
      parts.add((text: 'running', page: 'troubleshoot', attention: false));
  }
  final sys = s.system;
  if (sys == null) return parts; // an older service: nothing more to say
  final online = sys.boardsOnline;
  final total = sys.boardsTotal;
  parts.add((
    text: total == 0
        ? 'no boards'
        : online == total
        ? '$online board${online == 1 ? '' : 's'}'
        : '$online of $total boards',
    page: 'boards',
    attention: false,
  ));
  if (sys.cpuBusy) {
    final machine = sys.platform.startsWith('darwin') ? 'Mac' : 'computer';
    parts.add((
      text: '$machine busy (${sys.cpuPercent}% CPU)',
      page: 'agents',
      attention: true,
    ));
  }
  // The version is on the Updates page; the line stays short.
  if (sys.updateState == 'ready') {
    parts.add((text: 'update ready', page: 'updates', attention: true));
  } else if (sys.updateState == 'available') {
    parts.add((text: 'update available', page: 'updates', attention: true));
  } else if (sys.updateState == 'installing') {
    parts.add((text: 'updating', page: 'updates', attention: false));
  }
  if (sys.newPorts > 0) {
    parts.add((
      text: sys.newPorts == 1
          ? 'new board on USB'
          : '${sys.newPorts} new boards on USB',
      page: 'boards',
      attention: true,
    ));
  }
  if (sys.boardsPending > 0) {
    parts.add((
      text: '${sys.boardsPending} to approve',
      page: 'boards',
      attention: true,
    ));
  }
  if (sys.firmwareUpdates > 0) {
    parts.add((
      text:
          '${sys.firmwareUpdates} firmware update'
          '${sys.firmwareUpdates == 1 ? '' : 's'}',
      page: 'updates',
      attention: true,
    ));
  }
  return parts;
}
