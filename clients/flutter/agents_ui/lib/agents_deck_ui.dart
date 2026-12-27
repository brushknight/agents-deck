/// The agents deck board: pixel critters for every coding agent, their cards,
/// and answering prompts. Shared by the desk panel and the macOS menu bar app.
library;

export 'src/art/critter_art.dart' hide CritterPainter;
export 'src/art/hats.dart';
export 'src/art/machine_colors.dart';
export 'src/art/pet_art.dart'
    hide
        PetArtLook,
        PetTraits,
        PetPainter,
        petCells,
        petFlames,
        petMoves,
        petReach,
        petSignature;
export 'src/art/pet_poses.dart';
export 'src/atoms/agent_button.dart';
export 'src/atoms/back_button.dart';
export 'src/atoms/context_ring_painter.dart';
export 'src/atoms/critter_sprite.dart';
export 'src/atoms/deck_pixels.dart';
export 'src/atoms/empty_tile.dart';
export 'src/atoms/hud_clock.dart';
export 'src/atoms/hungry_stripes.dart';
export 'src/atoms/machine_letter.dart';
export 'src/atoms/pet_hearts.dart';
export 'src/atoms/pet_sprite.dart' hide petTraitsOf;
export 'src/atoms/pressable.dart';
export 'src/atoms/segment_bar.dart' show TickBar;
export 'src/data/deck_commands.dart';
export 'src/data/deck_queries.dart';
export 'src/data/fake/demo_state.dart';
export 'src/data/fake/fake_agents_source.dart';
export 'src/data/http/backoff.dart';
export 'src/data/http/client.dart';
export 'src/data/http/config.dart';
export 'src/data/http/sse.dart';
export 'src/data/model/account.dart';
export 'src/data/model/agent.dart';
export 'src/data/model/clock.dart';
export 'src/data/model/command_result.dart';
export 'src/data/model/hat.dart';
export 'src/data/model/limits.dart';
export 'src/data/model/live_session.dart';
export 'src/data/model/pet.dart';
export 'src/data/model/server.dart';
export 'src/data/model/snapshot.dart';
export 'src/data/model/state.dart';
export 'src/molecules/pet_hatcher.dart';
export 'src/molecules/subagent_rows.dart';
export 'src/molecules/usage_row.dart';
export 'src/organisms/agent_details.dart';
export 'src/organisms/agent_tile.dart';
export 'src/organisms/deck_grid.dart';
export 'src/organisms/live_picker.dart';
export 'src/organisms/needs_you_grid.dart';
export 'src/organisms/pairing_card.dart';
export 'src/organisms/usage_corner.dart';
export 'src/pages/agents_app.dart';
export 'src/pages/deck_page.dart' show agentsSetupUrl, debugAgentsSetupHostname;
export 'src/pages/deck_scope.dart';
export 'src/rules/agent_look.dart';
export 'src/rules/agent_words.dart' show openLabel, subagentCount;
export 'src/rules/formats.dart';
export 'src/rules/levels.dart';
export 'src/rules/machines.dart';
export 'src/rules/needs_you.dart';
export 'src/rules/status_words.dart';
export 'src/rules/usage.dart';
export 'src/tokens/deck_hud.dart';
export 'src/templates/card_morph.dart';
export 'src/templates/deck_frame.dart' show agentsOwnText;
export 'src/tokens/deck_type.dart';
