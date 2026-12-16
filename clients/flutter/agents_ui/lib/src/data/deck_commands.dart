import 'deck_queries.dart';
import 'model/command_result.dart';

/// What an organism may ask the deck to do: one method per write
/// (docs/frontend.md, "Queries apart from commands").
abstract interface class DeckCommands {
  /// `POST /v1/agents/{id}/answer {"promptId", "key"}`.
  Future<AgentsResult> answer(String agentId, String promptId, String key);

  /// `POST /v1/agents/{id}/focus` — brings its terminal to the front.
  Future<AgentsResult> focus(String agentId);

  /// `POST /v1/agents/{id}/interrupt` — Esc (stops the current turn).
  Future<AgentsResult> interrupt(String agentId);

  /// `POST /v1/agents/{id}/dismiss` — stops the agent if still alive and
  /// removes it from the fleet.
  Future<AgentsResult> dismiss(String agentId);

  /// `POST /v1/agents/{id}/resume` — restarts an exited Claude agent on its
  /// previous conversation.
  Future<AgentsResult> resume(String agentId);

  /// `POST /v1/agents/{id}/pet/hatch`: hatches the agent's pet egg that is
  /// ready ([AgentPet.ready]); a conflict when it isn't (or has hatched, or
  /// Agent pets is off).
  Future<AgentsResult> hatch(String agentId);

  /// `POST /v1/agents/{id}/move` — puts the agent at board position [slot]
  /// (free or not; an agent already there swaps into the old position).
  Future<AgentsResult> move(String agentId, int slot);

  /// `POST /v1/live/{session}/add` — puts one on the deck, at [slot] if given.
  Future<AgentsResult> addLive(String sessionId, {int? slot});

  /// `POST /v1/agents/{id}/hat` — picks the hat of the agent's working
  /// folder ([shape] + optional [color]), or back to the automatic one.
  Future<AgentsResult> setHat(
    String agentId, {
    String? shape,
    String? color,
    bool auto = false,
  });

  /// `POST /v1/agents/{id}/handoff {"account"}` — continues the agent's
  /// conversation in another Claude account. A deck agent stops and comes
  /// back in the same tile; a watched session gets a new agent and keeps
  /// running in its terminal. On success [AgentsResult.message] is the id of
  /// the agent now running the conversation.
  Future<AgentsResult> handoff(String agentId, String account);

  /// `POST /v1/magic/view {"ids"}`: as the magic trick's giver, the agents
  /// this screen shows now, in order (what the next take takes).
  Future<AgentsResult> magicView(List<String> ids);
}

/// The agents app's only dependency: a live fleet state plus the three
/// commands the daemon accepts. [HttpAgentsClient] talks to `agentctl serve`;
/// `FakeAgentsSource` serves the protocol fixture (tests, demo mode).
///
/// It is both [DeckQueries] and [DeckCommands]. It stays here, beside the
/// commands, while widgets still take the whole source.
abstract class AgentsSource implements DeckQueries, DeckCommands {
  void dispose();
}
