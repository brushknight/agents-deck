# UI concepts: one component each

Every thing you see in agents deck (an agent's details, a tile, the queue, a segmented bar) is one
**concept**, and each concept has exactly one component per stack: one in the browser and one in
Flutter. This page names that component and the canvas board it is drawn from. The rules for the layers
it lives in are in [frontend.md](frontend.md).

**This is the target, not today's code.** In 0.8.0 the frontend moves here PR by PR. The second table
says where each concept is today, and marks the ones drawn more than once.

## The registry

`ui:` is `clients/flutter/agents_ui/lib/src/`, `menubar:` is `clients/macos/lib/`. Web paths are under
`backend/internal/infrastructure/httpserver/web/static/`. Boards are on the design canvas
(`#artboard-<name>`).

The Flutter columns are read by `test/architecture_test.dart` in both Flutter packages: a class, mixin,
enum, extension, typedef, function or method whose name is in **Flutter names** fails the test anywhere
but in the file in **Flutter**, unless it is on that package's `test/architecture_allowlist.txt`. A name
may end or start with `*` (any letters). When Flutter has none, the names still guard: a first one needs
its owner written here first.

| concept | web | Flutter | Flutter names | board |
|---|---|---|---|---|
| agent details | `organisms/AgentDetails.js` | `ui:organisms/agent_details.dart` | `AgentDetail, AgentDetails, _AgentDetailState, _topBar, _overview, _petsBuild, _PetsPage, _petHead, _petOverview` | AD-01 (to draw), from Sidebar-Proposal, Pets-Page, AppMapV4-deck-detail |
| prompt panel (permission, question, input) | inside `organisms/AgentDetails.js` | `ui:organisms/prompt_panel.dart` | `PromptPanel, _permission, _question, _input, _petPermission, _petQuestion, _petInput` | AppMap-09, AppMap-10, AppMap-03 |
| answer options | `molecules/AnswerList.js` | `ui:molecules/answer_option.dart` | `AnswerOption, AnswerList, _permissionButton, _questionRow, _options` | AppMap-09, AppMap-10 |
| agent tile | `organisms/AgentTile.js` | `ui:organisms/agent_tile.dart` | `AgentTile, _AgentTileState` | AppMapV4-deck, Card-Compare |
| agent face and mascot | `atoms/AgentFace.js` | `ui:molecules/agent_mascot.dart` | `AgentMascot, AgentFace, _petZone, _PetDesignBox, _CritterIcon` | AppMapV4-faces-spec, Pets-Page |
| status words | `rules/status.js` | `ui:rules/status_words.dart` | `agentMetaLine, agentPillLabel` | the owner's pick per case (frontend audit 4.3) |
| status pill | `atoms/StatusPill.js` | `ui:atoms/status_pill.dart` | `StatusPill` | AppMapV4-deck-detail |
| needs you (the rule) | `rules/needsYou.js` | `ui:rules/needs_you.dart` | `NeedsYou, onNeedsYou, wantsAttention` | AppMap-11 |
| needs you screen | `organisms/NeedsYouList.js`, `templates/PanelLayout.js` | `ui:organisms/needs_you_grid.dart` | `NeedsYouGrid, AttentionScreen` | AppMap-11, AppMap-17 |
| queue | `molecules/QueueList.js` | `ui:molecules/queue_list.dart` (not built) | `QueueList, *Queue*, _queue*` | TG2-02-agent |
| segmented bar | `atoms/SegmentMeter.js` | `ui:atoms/segment_bar.dart` | `SegmentBar, SegmentMeter, TickBar, _TicksPainter, _ContextSegments, _Segments` | Sidebar-Proposal |
| level bar | `atoms/SegmentMeter.js` | `ui:molecules/level_bar.dart` | `LevelBar, _pBar` | Pets-Page |
| hat picker | `organisms/HatPicker.js` | `ui:organisms/hat_picker.dart` | `HatPicker, _hatPicker` | Pets-Hats |
| pet view | `organisms/PetView.js` | `ui:organisms/pet_view.dart` | `PetView, _petView, _levelBox, _petTiles, _petNext, _petPath` | Pets-Page, Pets-Unlocks |
| subagent rows | inside `organisms/AgentDetails.js` | `ui:molecules/subagent_rows.dart` | `SubagentRows, _SubagentLine, _Lead` | AppMapV4-deck-detail |
| usage corner | `molecules/LimitRow.js` | `ui:organisms/usage_corner.dart` | `UsageCorner` | AppMapV4-home |
| usage rows | `molecules/LimitRow.js` | `ui:molecules/usage_row.dart` | `UsageRow, UsageContextRow, UsageOutLine, LimitRow` | AppMapV4-home |
| back button | `atoms/LinkButton.js` | `ui:atoms/back_button.dart` | `BackButton, CardBackButton, _ChevronPainter, _back, _petBack` | Pets-Page |
| eyebrow label | `atoms/Eyebrow.js` | `ui:atoms/eyebrow.dart` | `Eyebrow, _label, _pLabel` | AppMapNew-kit |
| card frame | `molecules/Card.js` | `ui:templates/card_frame.dart` | `CardFrame, CardMorph, CardMorphState, _card, _petCard` | Pets-Page |
| pairing card (desk panel setup) | none: the browser pairs on Network | `ui:organisms/pairing_card.dart` | `PairingCard, AgentsPairingCard` | AppMapV4-network |
| service status line | `templates/AppShell.js` | `menubar:organisms/status_line.dart` | `StatusLine` | AppMapV4-home |
| service not running (menu bar) | none: the browser is served by the service | `menubar:organisms/not_running_card.dart` | `NotRunningCard` | |
| menu bar deck | none | `menubar:pages/menu_bar_page.dart` | `MenuBarDeck` | |
| map | `organisms/AgentMap.js` | none | `AgentMap, MapTip` | MAP-01 to MAP-07 |
| settings | `pages/*` | none: the menu bar shows the web page | | AppMapV4-general and the other AppMapV4 settings boards |

## Today

Where each concept is drawn before the 0.8.0 moves, from the frontend audit of 16 Dec 2026. **Twice**
marks a concept drawn more than once in the same stack: those copies are the first to go (the dedupe PRs,
UD01 to UD05). Line numbers are from that day.

| concept | web today (`settings.js` unless named) | Flutter today (`lib/src/`) | same stack |
|---|---|---|---|
| agent details | `drawAgent` :1698, `agentHead` :1742, `buildAgent` :1838 (the page); `buildBar` :2187 (the sidebar) | `agent_detail.dart` `_topBar`, `_overview` (pets off); `agent_detail_pets.dart` `_petHead`, `_petOverview` (pets on) | **twice** in each |
| prompt panel | `buildAgent` :1953; sidebar `ownRow` :2274, :2303 | `agent_detail.dart` `_permission`, `_question`, `_input`; `agent_detail_pets.dart` `_petPermission`, `_petQuestion`, `_petInput` | **twice** in each |
| answer options | page and sidebar answer lists | `_permissionButton`, `_questionRow` and the pet versions inline | **twice** in each |
| agent tile | `tileIn` :1070 (deck, panel, map); `miniDeck` cells :1678; `freeSpot` :1121 | `agents_app.dart` `AgentTile` | **twice** in web (`miniDeck`) |
| agent face and mascot | `setFace` :973, `spriteNode` :920, `setSprite` :931, `petNode` :946, `setPet` :961, `critter()` :295, `tgFace` :4534, `cpuFace` :610, `projectFace` :2446, the face in `qrow` :1276 | `CritterSprite`, `PetSprite`, `_petZone`, `_PetDesignBox` (`agent_detail_pets.dart`), `_CritterIcon` (`usage_limits.dart`) | **ten entry points** in web, **four** in Flutter |
| status words | `deck-core.js` `tileMeta` :98, `pillText` :119; `map.js` `tipLook` :674 | `agents_model.dart` `agentMetaLine`, `agentPillLabel` | **twice** in web (the map); 8 cases differ across stacks |
| needs you (the rule) | `deck-core.js` `needsYou` :85 and again `settings.js` :537; `onNeedsYou` :1488 means the grid | `attention.dart` `onNeedsYou`, `NeedsYou` | **twice** in web, and one word for two rules |
| needs you screen | `drawPanel` :1571 and the side column | `attention_screen.dart` `AttentionScreen` | once |
| queue | `queueBlock` :1796; the sidebar's `showQ` :2226 | not built | **twice** in web |
| segmented bar | `meterEl` :1341, sidebar ticks :2396, page `.prog` :1943, `barFill` :2122 | `widgets.dart` `TickBar`, `agent_detail_pets.dart` `_ContextSegments` (hot from 85%), `usage_limits.dart` `_Segments` (hot from the window's flag) | **four** in web, **three** in Flutter |
| level bar | `barFill` :2122 | `agent_detail_pets.dart` `_pBar` | once |
| hat picker | `hatPicker` :1652 | `agent_detail.dart` `_hatPicker` | once |
| pet view | `fillPet` :2047 | `agent_detail_pets.dart` `_petView`, `_levelBox`, `_petTiles`, `_petNext`, `_petPath` | once ("What growing unlocks" is Flutter only) |
| subagent rows | inline in the page and the sidebar | `agent_detail.dart` `SubagentRows` | **twice** in web |
| usage | `limitRow` :1347, `usageSec` :1363 | `usage_limits.dart` `UsageCorner`, `UsageContextRow`, `UsageOutLine` | once |
| back button | links in each page | `agent_detail.dart` `CardBackButton`, `_back`; `agent_detail_pets.dart` `_petBack` | **twice** in Flutter |
| eyebrow label | `.eyebrow` in `head` :365, `rrow` :1288 and inline | `agent_detail.dart` `_label`; `agent_detail_pets.dart` `_pLabel` | **twice** in Flutter |
| card frame | `rcard`, and Telegram's own `tgCard` :4550 | `widgets.dart` `CardMorph`; `agent_detail.dart` `_card`; `agent_detail_pets.dart` `_petCard` | **twice** in each |
| pairing card | Network `phones` :4179 and Telegram pairing :4616 (different things) | `agents_app.dart` `AgentsPairingCard`; menu bar `NotRunningCard` (different things) | once each |
| service status line | `drawTop` :564, `summaryStrip` :1373 | menu bar `status_line.dart` `StatusLine` | once |
| service not running | none | menu bar `main.dart` `NotRunningCard` | once |
| menu bar deck | none | menu bar `main.dart` `MenuBarDeck` (hosts `AgentsApp(menuBar: true)`, the same deck as the desk panel) | once |
| map | `map.js` `AgentMap` :975, `MapTip` :700 | none | once |
| settings | `settings.js`, shown in the menu bar's and tray's web view | none | once |
