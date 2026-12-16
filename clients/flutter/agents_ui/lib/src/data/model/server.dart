class AgentsServer {
  const AgentsServer({this.name = '', this.version = '', this.time});

  final String name;
  final String version;
  final DateTime? time;
}

/// This screen's part in the magic trick (docs/features.md): the giver (its
/// agents are taken) or the receiver, whether they are taken now, and the
/// corners its tiles fly in from ([arrive]) and out to ([leave]): top-left,
/// top-right, bottom-left or bottom-right.
class AgentsMagic {
  const AgentsMagic({
    required this.role,
    required this.taken,
    required this.arrive,
    required this.leave,
  });

  final String role; // giver | receiver
  final bool taken;
  final String arrive, leave;

  bool get giver => role == 'giver';
}
