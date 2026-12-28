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
its owner written here first. The same test checks each owner in its package: the file exists and declares
one of the concept's names. "(not built)" after an owner means it has no file yet.

The **web** column is read by `TestConceptOwners` (`backend/internal/infrastructure/httpserver/web`):
each file named there exists, unless "(not built)" follows it, and exports its component (a `PascalCase`
file the function it is named after; a name written after the path, as `pages/hatching.js` `Hatching`,
that name).

| concept | web | Flutter | Flutter names | board |
|---|---|---|---|---|
| agent details | `organisms/AgentDetails.js` | `ui:organisms/agent_details.dart` | `AgentDetail, AgentDetails, _AgentDetailState, _topBar, _overview, _petsBuild, _PetsPage, _petHead, _petOverview` | AD-01b (browser), AD-01e (Flutter) |
| prompt panel (permission, question, input) | inside `organisms/AgentDetails.js` | `ui:organisms/prompt_panel.dart` | `PromptPanel, _permission, _question, _input, _petPermission, _petQuestion, _petInput` | AppMap-09, AppMap-10, AppMap-03 |
| answer options | `molecules/AnswerList.js` (not built) | `ui:molecules/answer_option.dart` | `AnswerOption, AnswerList, _permissionButton, _questionRow, _options` | AppMap-09, AppMap-10 |
| agent tile | `organisms/AgentTile.js` | `ui:organisms/agent_tile.dart` | `AgentTile, _AgentTileState` | AppMapV4-deck, Card-Compare |
| agent face and mascot | `atoms/AgentFace.js` | `ui:molecules/agent_mascot.dart` | `AgentMascot, AgentFace, _petZone, _PetDesignBox, _CritterIcon` | AppMapV4-faces-spec, Pets-Page |
| status words | `rules/words.js` | `ui:rules/status_words.dart` | `agentMetaLine, agentPillLabel, toolVerb` | the owner's pick per case (frontend audit 4.3) |
| status pill | `atoms/StatusPill.js` (not built) | `ui:atoms/status_pill.dart` | `StatusPill` | AppMapV4-deck-detail |
| needs you (the rule) | `rules/agent.js` | `ui:rules/needs_you.dart` | `NeedsYou, onNeedsYou, wantsAttention` | AppMap-11 |
| needs you screen | `organisms/NeedsYouList.js`, `templates/PanelLayout.js` | `ui:organisms/needs_you_grid.dart` | `NeedsYouGrid, AttentionScreen` | AppMap-11, AppMap-17 |
| queue | `molecules/QueueList.js` | `ui:molecules/queue_list.dart` (not built) | `QueueList, *Queue*, _queue*` | TG2-02-agent |
| segmented bar | `atoms/SegmentMeter.js` (not built) | `ui:atoms/segment_bar.dart` | `SegmentBar, SegmentMeter, TickBar, _TicksPainter, _ContextSegments, _Segments` | Sidebar-Proposal |
| level bar | `atoms/SegmentMeter.js` (not built) | `ui:molecules/level_bar.dart` | `LevelBar, _pBar` | Pets-Page |
| hat picker | `organisms/HatPicker.js` | `ui:organisms/hat_picker.dart` | `HatPicker, _hatPicker` | Pets-Hats, AD-01e |
| pet view | `organisms/PetView.js` | `ui:organisms/pet_view.dart` | `PetView, _petView, _levelBox, _petTiles, _petNext, _petPath` | Pets-Page, Pets-Unlocks |
| subagent rows | inside `organisms/AgentDetails.js` | `ui:molecules/subagent_rows.dart` | `SubagentRows, _SubagentLine, _Lead` | AppMapV4-deck-detail |
| usage corner | `organisms/UsageCorner.js` | `ui:organisms/usage_corner.dart` | `UsageCorner` | AppMapV4-home |
| usage rows | `molecules/LimitRow.js` | `ui:molecules/usage_row.dart` | `UsageRow, UsageContextRow, UsageOutLine, LimitRow` | AppMapV4-home |
| back button | `atoms/LinkButton.js` (not built) | `ui:atoms/back_button.dart` | `BackButton, CardBackButton, _ChevronPainter, _back, _petBack` | Pets-Page |
| eyebrow label | `atoms/Eyebrow.js` (not built) | `ui:atoms/eyebrow.dart` | `Eyebrow, _label, _pLabel` | AppMapNew-kit |
| card frame | `molecules/Card.js` | `ui:molecules/card_frame.dart` | `CardFrame, _card, _petCard, _DesignSquare` | Pets-Page |
| card morph (a card grows out of its tile) | none | `ui:templates/card_morph.dart` | `CardMorph, CardMorphState, AgentCardOpener` | |
| pairing card (desk panel setup) | none: the browser pairs on Network | `ui:organisms/pairing_card.dart` | `PairingCard, AgentsPairingCard` | AppMapV4-network |
| deck grid | `organisms/DeckGrid.js` | `ui:organisms/deck_grid.dart` | `DeckGrid` | AppMapV4-deck |
| free cell (an empty spot on the deck) | inside `organisms/DeckGrid.js` | `ui:atoms/empty_tile.dart` | `AgentsEmptyTile, EmptyTile` | AppMapV4-deck |
| page bars (the deck's pages, the "Needs you" mark) | `organisms/PageBars.js` | `ui:organisms/page_bars.dart` | `PageBars, _PageBars` | AppMapV4-home |
| deck frame (the pages, the bar row, the corner) | none | `ui:templates/deck_frame.dart` | `DeckFrame` | AppMapV4-home |
| offline chip ("offline · retrying") | none yet | `ui:atoms/offline_chip.dart` | `OfflineChip` | |
| command button | `atoms/Button.js` | `ui:atoms/agent_button.dart` | `AgentButton, ActionButton` | AppMapNew-kit |
| critter sprite | `atoms/sprite.js` | `ui:atoms/critter_sprite.dart` | `CritterSprite` | Pets-Page |
| pet sprite | `atoms/sprite.js` | `ui:atoms/pet_sprite.dart` | `PetSprite` | Pets-Page |
| pet hearts | `atoms/Hearts.js` | `ui:atoms/pet_hearts.dart` | `PetHearts, Hearts` | Pets-Page |
| hatching (a ready egg hatches) | `pages/hatching.js` `Hatching` | `ui:molecules/pet_hatcher.dart` | `PetHatcher` | Pets-Page |
| clock (HH:MM) | none | `ui:atoms/hud_clock.dart` | `HudClock` | AppMapV4-home |
| add a session | none yet | `ui:organisms/live_picker.dart` | `LivePicker` | |
| service status line | `templates/AppShell.js` (not built) | `menubar:organisms/status_line.dart` | `StatusLine` | AppMapV4-home |
| service not running (menu bar) | none: the browser is served by the service | `menubar:organisms/not_running_card.dart` | `NotRunningCard` | |
| menu bar deck | none | `menubar:pages/menu_bar_page.dart` | `MenuBarDeck` | |
| map | `organisms/AgentMap.js` (its legend `organisms/MapLegend.js`, its tooltip `organisms/MapTip.js`), on `pages/MapPage.js` | none | `AgentMap, MapTip` | MAP-01 to MAP-07 |
| settings | `pages/*` | none: the menu bar shows the web page | | AppMapV4-general and the other AppMapV4 settings boards |
| setting row (a picture, a title and its line, controls on the right) | `molecules/SettingRow.js` in a `molecules/Block.js` | none | | AppMapV4-general |
| page section (its rule, then its rows) | `molecules/Section.js` | none | | AppMapV4-general |
| page headline (eyebrow and title) | `atoms/PageHead.js` | none | | AppMapV4-general |
| switch | `atoms/Switch.js` | none | | AppMapV4-general |
| choice group (one of a few, side by side) | `molecules/ChoiceGroup.js` | none | | AppMapV4-general |
| status chip (Up to date, Offline) | `atoms/Chip.js` | none | | AppMapV4-general |
| terminal block (what agentctl prints) | `molecules/Terminal.js` | none | | AppMapV4-general |
| app update card | `organisms/UpdateCard.js` | none | | AppMapV4-general |
| board's screen picture | `atoms/BoardScreen.js` | none | | AppMapV4-network |
| job progress (a board's update as it runs) | `molecules/JobProgress.js` | none | | AppMapV4-network |
| log lines | `molecules/LogView.js` | none | | AppMapV4-general |
| copy button | `atoms/CopyButton.js` | none | | AppMapV4-agents |
| list choice (a styled select) | `atoms/Select.js` | none | | AppMapV4-agents |
| note (a line that explains) | `atoms/Note.js` | none | | AppMapV4-network |
| error box (a page that couldn't load) | `molecules/ErrorBox.js` | none | | AppMapV4-general |
| menu button (Linked and its menu) | `molecules/MenuButton.js` | none | | TG2-01 |
| board's Wi-Fi form | `molecules/WifiForm.js` | none | | AppMapV4-network |
| connection dots (USB, Wi-Fi, Bluetooth) | `molecules/LinkDots.js` | none | | AppMapV4-network |
| CPU guard (when the computer is busy) | `organisms/CpuGuard.js` | none | | AppMapV4-agents |
| CPU banner (on Home while the computer is busy) | `organisms/CpuBanner.js` | none | | |
| Telegram needs you card (a chat wants in, someone tries the bot) | `organisms/TelegramNeedCard.js` | none | | TG2-01 |
| Telegram held messages card | `organisms/TelegramHeldCard.js` | none | | |
| MCP access (tokens) | `organisms/McpAccess.js` | none | | AppMapV4-agents |
| board card (a board in the Boards grid) | `molecules/BoardCard.js` | none | | AppMapV4-network |
| connection chip (USB, Wi-Fi, Updating 40%, Offline) | `atoms/ConnChip.js` | none | | AppMapV4-network |
| board nearby over Bluetooth | `molecules/NearbyBoard.js` | none | | AppMapV4-network |
| adding a board over Bluetooth | `molecules/BluetoothAddFlow.js` | none | | AppMapV4-network |
| firmware file (choose, check, confirm) | `molecules/FileButton.js`, `molecules/FirmwareFile.js` | none | | AppMapV4-network |
| setup steps (a new board) | `molecules/SetupSteps.js` | none | | AppMapV4-network |
| board not answering (BOOT and RST) | `molecules/BootHelp.js` | none | | AppMapV4-network |
| magic trick | `organisms/MagicTrick.js` | none | | AppMapV4-network |
| machine letter | `atoms/MachineLetter.js` `MachineLetter` (on tiles, Needs you rows, By machine headers, Panel view's header, an agent's details, the Machines page; the colour is the service's) | `ui:atoms/machine_letter.dart` (on tiles, an agent's details; `MachineRow`: the letters in a row, in the deck's bottom-right corner) | `MachineLetter, MachineRow` | MN2P3-home, MN2P3-panel, MN2P3-wall-panel |
| machine out of reach and back | `organisms/MachineBanner.js` `MachineBanner` (over Home), grey tiles in `organisms/AgentTile.js`; the Machines page `pages/MachinesPage.js` `MachinesPage` | `ui:rules/machines.dart` (the rule; grey tiles in `organisms/agent_tile.dart`) | `machineAway, MachinesOf, DeckMachine` | MN2P3-home-drop, MN2P3-home-back, MN2P3-drawer, MN2P3-machines, MN2P3-machines-join |
| viewing another machine | `organisms/ViewSwitcher.js` `ViewSwitcher` (the menu's "Viewing" list, with why a machine can't be viewed), `molecules/ViewPrompt.js` `ViewPrompt` (the password prompt, a wrong password, locked out), `organisms/ViewBanner.js` `ViewBanner` (whose deck is on screen, with Leave view; another machine viewing this one, with End); the page's part is `pages/viewing.js` `Viewing` | none | | MN2VW-01 to MN2VW-09, MN2VW-11, MN2VW-12 |
| view password | `organisms/ViewPasswordCard.js` `ViewPasswordCard` (on the Machines page: off, the two fields, on, who views this machine, who is locked out); `atoms/PasswordField.js` `PasswordField` | none | | MN2VW-10, MN2VW-11 |

## Today

Where each concept is drawn before the 0.8.0 moves, from the frontend audit of 16 Dec 2026. **Twice**
marks a concept drawn more than once in the same stack: those copies are the first to go (the dedupe PRs,
UD01 to UD05). Both columns are kept up to date as concepts move.

| concept | web today | Flutter today (`lib/src/`) | same stack |
|---|---|---|---|
| agent details | `organisms/AgentDetails.js` `AgentDetails` (UD01: the sidebar and the page, narrow and wide; UB12: `templates/AgentSidebar.js` and `pages/AgentPage.js` draw it) | `organisms/agent_details.dart` `AgentDetail` (UD02: the pets layout; with no pet the critter stands in) | once |
| prompt panel | inside `organisms/AgentDetails.js`; the field is `molecules/PromptBox.js` | `organisms/prompt_panel.dart` `PromptPanel` | once |
| answer options | inside `organisms/AgentDetails.js` | `molecules/answer_option.dart` `AnswerOption`, `AnswerList` | once |
| agent tile | `organisms/AgentTile.js` `AgentTile` (deck, panel, map); `organisms/MiniDeck.js` cells; the free cell in `organisms/DeckGrid.js` | `organisms/agent_tile.dart` `AgentTile` | **twice** in web (`MiniDeck`) |
| agent face and mascot | `atoms/AgentFace.js` `AgentFace`, `setFace`; `spriteNode`, `setSprite`, `petNode`, `setPet`, `critter()` and `projectFace` in `atoms/sprite.js`, `tgFace` in `pages/TelegramPage.js`, `cpuFace` in `organisms/CpuGuard.js`, the face in `molecules/NeedsYouRow.js` | `atoms/critter_sprite.dart` `CritterSprite` (its painter in `art/critter_art.dart`), `atoms/pet_sprite.dart` `PetSprite`, `molecules/agent_mascot.dart` `AgentMascot` and the usage corner's `CritterIcon` | **ten entry points** in web, **four** in Flutter |
| status words | `rules/words.js` `tileMeta`, `pillText`, `mapWord` (the map's `tipLook`, in `rules/mapLook.js`, takes its word from it) | `rules/status_words.dart` `agentMetaLine`, `agentPillLabel`, `toolVerb` | once per stack; `testdata/ui/words.json` checks both say the same |
| needs you (the rule) | `rules/agent.js` `asksYou` (waiting or error: the orange count), `onNeedsYouScreen` (the grid); `testdata/ui/needs-you.json` checks both | `rules/needs_you.dart` `onNeedsYou`, `NeedsYou` (UF02) | once in web, a name for each rule |
| needs you screen | `pages/HomePage.js` (Panel view: `templates/PanelLayout.js`, `organisms/DeckGrid.js`, `PageBars.js`) and the side column (`organisms/NeedsYouList.js`) | `organisms/needs_you_grid.dart` `AttentionScreen` | once |
| queue | `molecules/QueueList.js` `QueueList` | not built | once |
| segmented bar | `meterEl` in `molecules/LimitRow.js`, the context ticks in `molecules/AgentNumbers.js`, `barFill` in `organisms/PetView.js` | `atoms/segment_bar.dart` `SegmentBar` (UD04: the context, a usage window, and `SegmentBar.ticks`; `TickBar` stays as its old name for the desk panel) | **three** in web |
| level bar | `barFill` in `organisms/PetView.js` | `molecules/level_bar.dart` `LevelBar` | once |
| hat picker | `organisms/HatPicker.js` `HatPicker` | `organisms/hat_picker.dart` `HatPicker` | once |
| pet view | `organisms/PetView.js` `PetView` (UB12: in `templates/AgentSidebar.js`), its hearts `atoms/Hearts.js` | `organisms/pet_view.dart` `PetView` | once ("What growing unlocks" is Flutter only) |
| subagent rows | inside `organisms/AgentDetails.js` | `molecules/subagent_rows.dart` `SubagentRows` | once |
| usage | `molecules/LimitRow.js` `LimitRow`, `organisms/UsageCorner.js` | `organisms/usage_corner.dart` `UsageCorner`, `molecules/usage_row.dart` `UsageContextRow`, `UsageOutLine` (which window each shows: `rules/usage.dart`) | once |
| back button | links in each page | `atoms/back_button.dart` `CardBackButton` (the only one: Flutter has no other back button to merge) | once |
| eyebrow label | `.eyebrow` in `atoms/PageHead.js`, `molecules/ReadyRow.js`, `molecules/Card.js`, and inline in other molecules and pages | `atoms/eyebrow.dart` `Eyebrow` | once |
| card frame | `molecules/Card.js` (Boards, a board's page, Telegram's held messages in `organisms/TelegramHeldCard.js`); the flash page's Done card (`pages/FlashPage.js`) and Telegram's own `tgCard` (`pages/TelegramPage.js`) | `molecules/card_frame.dart` `CardFrame` (the rounded card); the card growing out of its tile is `templates/card_morph.dart` `CardMorph` | **twice** in web |
| pairing card | Network's `phones` (`pages/NetworkPage.js`) and Telegram pairing (`pages/TelegramPage.js`) (different things) | `organisms/pairing_card.dart` `AgentsPairingCard` (the setup address from `pages/deck_page.dart`); menu bar `NotRunningCard` (different things) | once each |
| service status line | the bar on top `templates/PageFrame.js` (`drawTop` in `pages/shell.js` fills it), `organisms/SummaryStrip.js` | menu bar `organisms/status_line.dart` `StatusLine` (its words: `rules/status_parts.dart`; the pin and gear: `atoms/`) | once |
| service not running | none | menu bar `organisms/not_running_card.dart` `NotRunningCard` | once |
| menu bar deck | none | menu bar `pages/menu_bar_page.dart` `MenuBarDeck` (hosts `AgentsApp(menuBar: true)`, the same deck as the desk panel) | once |
| map | `organisms/AgentMap.js` `AgentMap`, `organisms/MapTip.js` `MapTip`, `organisms/MapLegend.js` (UB11: `pages/MapPage.js`; the lines' layout and geometry in `rules/map*.js`) | none | once |
| settings | every page in `pages/` (General, Updates, Troubleshoot, About in UB10; Agents, Start an agent, Telegram and Network in UB06 to UB08; Boards, a board's page, a new board and a flash in progress in UB09), drawn from the rows above; `pages/app.js` wires them, `pages/shell.js` keeps the menu and the bar on top current, and `main.js` hands them the browser (UB14). All shown in the menu bar's and tray's web view | none | once |
