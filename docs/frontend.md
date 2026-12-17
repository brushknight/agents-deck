# Frontend architecture

This page says how the user interfaces are laid out: the web dashboard (served by `agentctl`), the
Flutter deck package (`clients/flutter/agents_ui`, used by the desk panel and the menu bar), and the menu
bar app (`clients/macos`). It names the layers, what may import what, how files and components are
named, and what a UI pull request has to show. Which component draws which thing is in
[ui-concepts.md](ui-concepts.md). The backend has its own page, [architecture.md](architecture.md).

**Flutter is on the layers; the web is moving.** Both Flutter packages follow this page, and their
allowlists are empty (see "The guards"). In 0.8.0 the web dashboard moves here PR by PR: until a file
has moved, it stays where it is, and the guard checks every file that has moved and lists the rest. New
code follows this page.

Nothing a user sees changes because of a move: a PR that moves code proves it with unchanged goldens or
screenshots.

## The layers (both stacks)

From the bottom up:

| layer | holds | may import | never |
|---|---|---|---|
| `tokens` | colours, type, spacing, radius, motion | nothing | |
| `art` | pixel art: critter, hats, pets, poses | `tokens` | widget state, the network |
| `data` | the model, queries, commands, the event stream, the fake | other `data` | widgets or the DOM, `tokens`, `rules` |
| `rules` | pure functions on the model: status words, needs you, looks, levels as the API gives them | `tokens`, the model (`data/model`) | widgets or the DOM, the network |
| `atoms` | one visual thing: props in, local UI state at most | `tokens`, `art`, `rules`, the model | molecules and up, the rest of `data` |
| `molecules` | a few atoms with one job, props only | atoms and below | organisms and up, the rest of `data` |
| `organisms` | a section with behaviour; gets its data and commands as arguments | molecules and below, the model, the commands interface | the HTTP client, queries, pages |
| `templates` | a layout with slots, no data | organisms and below | `data` |
| `pages` | one per route or screen: reads queries, passes commands down | everything | |

**Queries apart from commands**, as in the backend: one function per read (`deckState`,
`devicesList`...), one per write (`agentAnswer`, `agentPrompt`, `queueCancel`...). Pages call queries;
organisms get the command functions they need as arguments. That is what lets a test draw an organism
with a fake and no network.

### The import rule

1. A layer imports only the layers it may import in the table: down, never up or sideways into a layer
   it does not list. A layer may import its own files.
2. Only `data` talks to the service (HTTP, the event stream, the socket). Only pages read queries.
   Organisms get the commands interface, never the client.
3. `data` and `rules` draw nothing: in Flutter they don't import `package:flutter/widgets.dart`,
   `material`, `cupertino`, `rendering`, `services`, `animation`, `gestures` or `scheduler`
   (`foundation` and `painting` are fine); on the web they don't touch `document`.
4. A colour is written as a number only in `tokens` and `art`. Everywhere else it is a token.
5. One concept, one component: the name and file in [ui-concepts.md](ui-concepts.md). A second agent
   details, queue, prompt panel or segmented bar is a bug, even when it looks different.
6. One library per file: no Dart `part` or `part of`, no extension that holds half of another widget's
   state.

## Names

| what | Flutter | web (plain JS modules now, React later) |
|---|---|---|
| folder | the layer: `lib/src/atoms/` | the layer: `static/atoms/` |
| a component's file | `snake_case.dart`, after the widget: `segment_bar.dart` holds `SegmentBar` | `PascalCase.js`, after the component: `SegmentMeter.js` exports `SegmentMeter` |
| a component | a widget class, `PascalCase` | a function `PascalCase(props)`; see "Web: plain ES modules" |
| rules, art and data | `snake_case.dart`: `status_words.dart` | `camelCase.js`: `rules/words.js`, `art/petPoses.js`, `data/queries.js` |
| a helper file in `atoms/` | | `camelCase.js` when it holds helpers, not one component: `dom.js` (`h`, `put`), `icon.js`, `sprite.js`, `swatch.js` |
| a query | a method on `DeckQueries`: `snapshot`, `liveSessions` | a function in `data/queries.js`, named for what it reads: `agentQueue`, `job` |
| a command | a method on `DeckCommands`: `answer`, `setHat` | a function in `data/commands.js`, a verb: `agentAnswer`, `queueCancel` |
| a concept | one name for one thing in both stacks where the platforms allow (`AgentDetails`, `AgentTile`, `StatusPill`) | same |

Say what a thing is from the user's side: `NeedsYouGrid`, not `AttentionScreen`; `asksYou` for the rule
behind the orange count, not a second `needsYou`.

## Flutter: the layers

```
clients/flutter/agents_ui/lib/
  agents_deck_ui.dart     the public library; old names stay exported (the desk panel app builds on them)
  src/
    tokens/  art/  data/  rules/  atoms/  molecules/  organisms/  templates/  pages/
    tokens/
      deck_tokens.dart    generated from clients/tokens/tokens.json (see "Design tokens")
      deck_type.dart      the type styles: DeckType (rm, serif, mono)
      deck_hud.dart       DeckHud, the first names of colours and type, for the apps that build on them
      page_colors.dart    the agent page's names for tokens
    art/
      critter_art.dart    the critter's poses, frames and painter; hat colours
      hats.dart           the hats' pixel art
      pet_art.dart        the pets' pixel art, auras and painter, from plain values (PetTraits)
      pet_poses.dart      the critter's poses on a pet's grid
    data/
      model/              the /v1/state model
      deck_queries.dart   what a page reads: snapshot, liveSessions, accounts
      deck_commands.dart  what an organism may do: answer, focus, interrupt, setHat...
      http/  fake/        the client, and the fake and demo deck
    rules/
      agent_look.dart     what colour and state a tile and its critter show
      status_words.dart   a tile's second line, the agent page's pill
      needs_you.dart      who is on the "Needs you" screen, and in which spot
      levels.dart         a pet's level span and progress, from the API's numbers
      usage.dart          which usage windows the corner and an agent's row show, and their words
      agent_words.dart    words every screen shares: "open in terminal", subagent counts, a prompt's text
      formats.dart        counts, durations, paths and reset times, short
      press_flash.dart    how a pressed control answers: inverted when sent, orange on an error
    atoms/
      pressable.dart      a tap target with the deck's press feedback
      hud_clock.dart      HH:MM
      critter_sprite.dart CritterSprite, and the shared critter clock
      pet_sprite.dart     PetSprite; reads the model's pet and hat into the art's PetTraits
      pet_hearts.dart     a pet's hearts
      hungry_stripes.dart the stripes on a hungry tile
      context_ring_painter.dart  a tile's border as a context gauge
      agent_button.dart   the command button
      offline_chip.dart   "offline · retrying"
      deck_pixels.dart    design pixels to whole device pixels, when a host scales the deck
      empty_tile.dart     a free cell of the deck
      (and status_pill, eyebrow, segment_bar, fit_name, text_arrow, back_button)
    molecules/
      agent_mascot.dart   the pet, or the critter in its hat; the usage corner's tiny critter
      answer_option.dart  one answer to a prompt, and the list of them
      subagent_rows.dart  the subagents at work
      usage_row.dart      an agent's usage row, and the "out of usage" line
      level_bar.dart      a pet's level progress
      pet_hatcher.dart    hatches a ready egg: the shake, the burst, the new pet
      card_frame.dart     the rounded card an agent's page sits in, designed on 720 x 720
    organisms/
      agent_tile.dart     one agent on the deck
      deck_grid.dart      the 4 x 4 grid
      page_bars.dart      the page bars under the deck, and the "Needs you" mark
      needs_you_grid.dart the "Needs you" screen (AttentionScreen)
      agent_details.dart  an agent's page
      prompt_panel.dart   a permission, a question or the input
      pet_view.dart       the pet's page
      hat_picker.dart     the hat picker
      live_picker.dart    "add a session"
      usage_corner.dart   the usage readout in the deck's corner
      pairing_card.dart   the desk panel's pairing steps
    templates/
      deck_frame.dart     the deck's layout: the pages, the bar row, its corner; agentsOwnText
      card_morph.dart     CardMorph: a card grows out of its tile over the deck, and back
    pages/
      deck_scope.dart     gives pages the queries and commands
      agents_app.dart     AgentsApp, the public entry: puts the source in a DeckScope over the deck
      deck_page.dart      DeckPage: the board, its pages, drag to rearrange, the pairing card
      magic_flights.dart  MagicFlights: the tiles that fly off and back in the magic trick
      agent_page.dart     AgentPage: an agent's page (AgentDetail)
      attention_page.dart AttentionPage: the "Needs you" screen
      picker_page.dart    PickerPage: "add a session" (LivePicker)
```

The pets' own art (`art/pet_art.dart`) takes plain values (`PetTraits`: stage, mood, what it ate,
its hat's shape and colour), as the critter's painter does; `PetSprite` and `PetLook` in
`atoms/pet_sprite.dart` read the model into them.

Only pages read `DeckScope`. `AgentPage` and `PickerPage` read it and build `AgentDetail.parts` and
`LivePicker.parts` with the live state, the commands and the reads they make, one by one; a card
`DeckPage` opens gets the same scope, wherever the host draws it. The old constructors that take the whole
`AgentsSource` still work (the desk panel's names): they read the same parts from the source. The
pairing card gets its setup address from `DeckPage` (`agentsSetupUrl`, which reads the host name).
The pet's page and the hat picker stay inside the agent's page: `AgentDetail` switches between them in
place, with one note and one busy state.

The new pages and templates are not in the public library (the desk panel has its own `DeckPage`);
`AgentsApp`, `agentsOwnText`, `CardMorph` and the pairing names are, as before.

The pet's level numbers come from the API (`levelFrom`, `nextAt`). `rules/levels.dart` still holds the
service's defaults and stage levels for an older service that sends none, and names the backend
constant each one copies.

`DeckScope` is a widget, so it sits with the pages: the data layer draws nothing. `AgentsSource` (the
desk panel's name for a deck) is both `DeckQueries` and `DeckCommands`; it stays in
`deck_commands.dart` while the old constructors take the whole source.

The menu bar app (`clients/macos`) has the same folders directly under `lib/`, and builds on the deck
UI package:

```
clients/macos/lib/
  main.dart                 starts the app: the channel to the native shell, the deck, the service;
                            exports the names below, as before the layers
  data/
    model/service_status.dart  what the service says about itself: ServiceStatus, DeckSystem
    service.dart            the service on this computer: its socket, Start (agentctl install), the
                            Settings login link (DeckService, LocalDeckService)
  rules/
    status_parts.dart       what the status line says, in order
  atoms/
    pin_painter.dart        the pushpin on the Pin button
    gear_painter.dart       the gear on the Settings button
  organisms/
    status_line.dart        the row under the deck: the service, the boards, Pin, Settings
    not_running_card.dart   "the service isn't running", with Start or the command to run
  pages/
    menu_bar_page.dart      MenuBarDeck: the desk panel's deck, scaled to the window, and the status line
```

`MenuBarDeck` (the page) reads the service and hands the status line and the "not running" card what
they show; neither touches the service or `dart:io`.

## Web: plain ES modules, no build step (0.8.0)

In 0.8.0 the dashboard stays plain JavaScript modules served as they are: no npm, no bundler; `agentctl`
embeds the files with no build step. The one npm package is Playwright, for the screenshot tests in
`clients/web` (dev only: nothing shipped depends on it). Right after 0.8.0 the dashboard moves to React
and npm. So every rule below is written to map one to one onto a React
file, and the port becomes a translation, not a redesign.

```
backend/internal/infrastructure/httpserver/web/static/
  tokens/     tokens.css (generated), base.css (the fonts, the reset, the body, the type)
  art/        critter.js, hats.js, pets.js, petPoses.js, hearts.js (pixel art as SVG markup),
              colors.js (the colours a script sets: a tile's corner, a face's body),
              mapArt.js (the map's colours, comet motion and icons as SVG parts)
  data/       client.js (the one fetch), events.js (the event streams), queries.js, commands.js
  rules/      words.js (status words), agent.js (needs you, an agent's words), look.js (its pose),
              levels.js (a pet's stages and levels), clock.js (the server's clock), formats.js, time.js,
              boards.js (a board's picture), updates.js (the app's update), deckPages.js (pages of 16,
              the "Needs you" spots), projectGroups.js (Home by project), limits.js (usage limits),
              ready.js (updates and boards waiting), telegram.js (a bridge's and its chats' names and
              states), scopes.js (what a paired device may do), links.js (USB, Wi-Fi, Bluetooth),
              projects.js (a project's folders), firmware.js (a board's firmware: its words, what fits a
              new board, where a file goes), magic.js (the magic trick's parts),
              mapRouter.js (the map's lines), mapPipes.js (a line's path, traffic routes, comets,
              dropping a tile on the grid), mapLinks.js (links being drawn, what both agents are
              told), mapLook.js (an agent's look and tag on the map, its tooltip), halfChroma.js (an
              idle agent's colours at half chroma)
  atoms/  molecules/  organisms/
  templates/  Sidebar.js (the menu), PageFrame.js (the bar on top, the notices, the sections),
              Toasts.js, SessionEnded.js ("Your session ended"), PanelLayout.js (Panel view),
              AgentSidebar.js (an agent beside Home and the map)
  pages/      router.js (the addresses and the pages), HomePage.js (Home and Panel view), KitPage.js,
              GeneralPage.js, UpdatesPage.js, TroubleshootPage.js, AboutPage.js, AgentsPage.js,
              StartPage.js, TelegramPage.js, NetworkPage.js, BoardsPage.js, BoardPage.js,
              NewBoardPage.js, FlashPage.js, MapPage.js, AgentPage.js (an agent's page),
              hatching.js (a ready egg hatching while you look)
```

What has moved so far: the agent details (`organisms/AgentDetails.js`, the first component, used by
the sidebar and the agent's page) and what it needs: `atoms/` (`dom.js`, the DOM builders; `icon.js`;
`sprite.js`, the critter and the pet; `swatch.js`, an account's colour; `TwoStepButton.js`),
`molecules/` (`QueueList.js`, `PromptBox.js`, `AgentNumbers.js`, `LimitRow.js`),
`organisms/HatPicker.js`, `rules/` and `art/` (the tree above). Every request goes through
`data/`: `client.js` sends them (and tells the page when the service stops answering or the session
ends), `queries.js` holds the reads, `commands.js` the writes, and `events.js` the two event streams
(`/v1/events`: state, traffic, map; `/admin/v1/events`: system, telegram, job), which the page
subscribes to. `pages/KitPage.js` is the kit (see "Proof for UI pull requests").

The shell has moved too: the menu (`templates/Sidebar.js`), the column beside it with the bar on top,
the two notices and the pages' sections (`templates/PageFrame.js`), the toasts (`templates/Toasts.js`)
and "Your session ended" (`templates/SessionEnded.js`). Their markup stays in `settings.html`, so the
menu shows before the scripts run: each of these templates takes its element from the page as `el`
and returns `{ el, update(props) }`, where `update` changes only the props it is given. The router
(`pages/router.js`) holds the addresses (`parseHash`: what `#board/x` opens) and the pages: each page
registers with `router.add(name, { body, draw, needs, extras, ... })`, and `router.show` shows its
section, lights its menu entry and names the window.

Pages move out of `settings.js` one or two per pull request. General, Updates, Troubleshoot and About
have (`pages/GeneralPage.js`, `UpdatesPage.js`, `TroubleshootPage.js`, `AboutPage.js`): each takes its
section's body from `settings.html` as `el` and returns `{ el, update(props) }`, and `update` redraws
the body with `swap` (`atoms/dom.js`: the same control keeps the focus, and nothing redraws while you
type). Such a page registers with `view` and `props` in place of `draw`:
`router.add('general', { body, view: generalPage, props: generalProps, needs: ['settings'], still: true })`.
`settings.js` still reads the data (`needs`, through `data/queries.js`; the admin stream's `system` and
`job` through `data/events.js`) and keeps what the pages share in its state; `props` hands a page what
it read and the commands it may run (`onPatch`, `onCheck`, `onRestart`...), each a function that
writes through `data/commands.js`. What needs the browser stays in `settings.js` behind a command:
the clipboard (`onCopyReport`), the app's bridge and the address (`onOpenBrowser`). The pages are
built from components (`settings.js` keeps short calls to some: `btn`, `row`, `head`):
`atoms/Button.js`, `Chip.js`, `Switch.js`, `PageHead.js`,
`BoardScreen.js`, `molecules/SettingRow.js`, `Block.js`, `Section.js`, `ChoiceGroup.js`,
`Terminal.js`, `JobProgress.js`, `LogView.js` and `organisms/UpdateCard.js`.

Agents, Start an agent, Telegram and Network have moved the same way (`pages/AgentsPage.js`,
`StartPage.js`, `TelegramPage.js`, `NetworkPage.js`). A page keeps the forms only it uses (a project
being edited and a project's day, a new MCP token, the CPU schedule being edited; the start form;
pairing and the Wi-Fi being changed) and gives `settings.js` `leave()` (another page opened) and
`editing()` (a form is open, so the timer leaves the page alone). What other pages share stays in
`settings.js` and goes in as props: the Telegram flow (`S.tg`: an agent's page and Home open Telegram
at a step or a row), the board whose Wi-Fi form is open. The clipboard (`copy`), the address (`go`)
and the folders you said aren't projects (`localStorage`) stay in `settings.js` behind commands. These
pages may write through `data/commands.js` themselves; reads still go through `settings.js`
(`reload`). Their parts: `organisms/CpuGuard.js` (When the Mac is busy), `McpAccess.js` (MCP tokens),
`molecules/MenuButton.js` (Telegram's Linked menu; an agent's page uses it too), `WifiForm.js` (a
board's Wi-Fi, also on a board's page), `LinkDots.js`, `ErrorBox.js`, `atoms/CopyButton.js` (every
Copy button), `Select.js`, `Note.js`, `tgParts.js`, `dot` in `icon.js` and `projectFace` in
`sprite.js`.

The Boards pages have moved the same way: `pages/BoardsPage.js` (the list and its tabs: Your boards,
Add a board with the boards Bluetooth hears, Magic trick, USB ports), `BoardPage.js` (a board's page,
and a phone's or panel's), `NewBoardPage.js` (setting up a board on a USB port) and `FlashPage.js` (a
firmware install or update as it runs). The last two share the new-board section: its title and its
steps (`molecules/SetupSteps.js`) are in `settings.html`, and both pages get them as `heading` and
`steps`. Their parts: `organisms/MagicTrick.js`; `molecules/Card.js` (the card for something ready or
waiting; Telegram's held messages use it too), `BoardCard.js`, `NearbyBoard.js`,
`BluetoothAddFlow.js`, `FileButton.js` and `FirmwareFile.js` (a firmware file of your own),
`BootHelp.js`, `ErrorBox.js`, `WifiForm.js` and `LinkDots.js` (Network has them too);
`atoms/ConnChip.js`, `Note.js`, `Select.js` and `dot` in `icon.js`. What their buttons do stays in
`settings.js` and goes in as commands, since it toasts, redraws and moves to another address
(`deviceAction`, `portAction`, `updateDevice`, `uploadFile`, `installFile`, the Bluetooth add, the
new board's look and install, `go(address)`); so does the state other pages share: the open Wi-Fi
form, a file on its way (`S.file`), the Bluetooth adds and the new-board flow (`S.nb`).

Home has moved: `pages/HomePage.js` draws the deck, By project and Panel view, and holds Home's keys
(Esc leaves Panel view, ← → turn the pages) and its drag to rearrange. It returns what
`router.add('home', ...)` takes. Its parts: `organisms/AgentTile.js` (one agent's tile; the map uses
it too), `DeckGrid.js` (a page of 16, and the free cell), `ProjectGroups.js`, `PageBars.js`,
`NeedsYouList.js` (Home's "Needs you", and "Next waiting" on an agent's page), `ReadyList.js`,
`UsageCorner.js`, `SummaryStrip.js`, `PanelHead.js`, `MiniDeck.js` (the deck in small, on an
agent's page and in Start an agent); `molecules/NeedsYouRow.js`, `ReadyRow.js`; `atoms/AgentFace.js`
(an agent's small face); `templates/PanelLayout.js` (Panel view, and fitting its screen to the
window). The page still reads what `settings.js` has read (`load`, through `data/queries.js`) and gets
it with the browser it may not touch as one argument: the window's size, taking `?panel` off the
address, what this browser remembers for Home (`localStorage`), and the pieces other pages still own
(the CPU banner, Telegram's cards, a board's screen). Those go as their pages move. Its buttons, choices,
sections and rows are the shared components (`Button`, `ChoiceGroup`, `Section`, `Block`,
`SettingRow`).

The map has moved: `pages/MapPage.js` reads the map (`deckMap`), writes through
`data/commands.js` (`mapPositions`, `linkAdd`, `linkRemove`, `agentPrompt` for what both agents are
told) and draws each agent's tile with `AgentTile`, at half chroma when it is idle. The map itself is
`organisms/AgentMap.js` (the canvas, the tiles, dragging, zoom and pan, the wall, editing links), with
`organisms/MapLegend.js` and `MapTip.js` (the hover tooltip), `molecules/MapLegendLine.js` (a sample
line) and `MapTipCard.js` (what the tooltip says). How the lines are laid out, routed and drawn is
pure functions in `rules/` (`mapRouter.js`, `mapPipes.js`, `mapLinks.js`, `mapLook.js`,
`halfChroma.js`); the canvas painting is `atoms/mapPaint.js`, the icons `atoms/mapIcons.js` (built
with `sv`, never from a string), half chroma on an element `atoms/halfTint.js`, and every colour the
map paints is in `art/mapArt.js`. What needs the browser stays in `settings.js` and goes in as one
argument: the address (`go`), the window's pixel ratio and reduced motion (`screen`), and the light
wall this browser remembers (`prefs`).

The agent's page and the agent sidebar have moved. `pages/AgentPage.js` draws an agent's page
(`#agent/<id>`): `AgentDetails` wide, the deck in small (`MiniDeck`), "Next waiting" or "Needs you"
(`NeedsYouList`), the agents before and after, and Telegram here. It also builds what
`AgentDetails` draws an agent from, for the page and the sidebar alike: the queue (read again when it
changes), the answers on their way, and the commands, which write through `data/commands.js`.
`templates/AgentSidebar.js` is the orange column beside Home and over the map: `AgentDetails`
narrow, and its pet's view (`organisms/PetView.js`, with `atoms/Hearts.js`) widened over the deck.
`pages/hatching.js` keeps the eggs bursting while you look and asks the service to hatch them. What
needs the browser stays in `settings.js`: the address (which agent the sidebar shows, opening the pet
from the page, closing the sidebar, ← → to the agent before or after) and the keyboard listener,
which hands a digit to the page (`agentPage.key`) or the sidebar. Components hand the page no DOM
nodes: Send now in the queue (`QueueList`) calls `onRelease()`, which resolves once asked, and marks
its own button busy until then.

The guard keeps every layered file off the browser beyond the document, the router and the templates
too: `settings.js` reads and writes the browser for them. It hands the router `location.hash`, listens
for `hashchange`, and keeps the folded menu in `localStorage`; the templates get plain values.

The rest of the page is still at the top of `static/` in `settings.js`, which imports the moved
files. They load as native ES modules
(`<script type="module">`), served as `text/javascript` under the dashboard's CSP.

`settings.html` links the stylesheets in this order, since the CSP allows no style element:
`tokens/tokens.css` (the custom properties), `tokens/base.css` (the fonts, the reset, the body and
the type every page uses), `settings.css` (the rest of the page), then each component's own
(`organisms/AgentDetails.css`, `pages/KitPage.css`).

| rule | plain JS now | React later |
|---|---|---|
| one component per file, named after it | `atoms/StatusPill.js` exports `StatusPill` | `atoms/StatusPill.tsx` |
| props in, one object | `StatusPill({ status, since })` | the same props |
| what it returns | `{ el, update(props) }`: the element, and a function that redraws it from new props | the element; React redraws |
| local UI state | a variable inside the function (open, hover) | `useState` |
| no state shared between components | a component reads only its props; the one store is in `data/` | the query cache |
| reads | pages call `data/queries/*`, and pass the result down | `useQuery` in pages |
| writes | organisms get the command functions as props (`onAnswer`) | the same props |
| the event stream | `data/events.js` alone opens the streams; pages subscribe and keep what comes | writes into the query cache |
| styles | the component's own rules in `<Name>.css` beside it, on tokens; no inline styles (the CSP) | CSS Modules on the same tokens |
| no globals | no `window` state, no global `S`; imports only | the same |
| imports | relative, with the `.js` extension, down the layer table | the same paths, without the extension |

A component never reaches into another's DOM, never calls `fetch`, and never reads the global state
directly. That is the part that hurts today (one 5 400-line `settings.js`, one global `S`, `api()` calls
in click handlers), and the part the React port needs to be mechanical.

## Design tokens

`clients/tokens/tokens.json` is the one place a token's value is written: colours, font faces, and the
sizes and spacing the stacks name today. `gentokens` writes it into both stacks:

- the dashboard's `static/tokens/tokens.css`, a `:root` block with one custom property per token
  with `css`;
- `clients/flutter/agents_ui/lib/src/tokens/deck_tokens.dart`, the `DeckTokens` class (a token with
  `dart`). `DeckType` (the type styles, `tokens/deck_type.dart`), `DeckHud` and `PageColors` point at
  it, and so does every colour outside `tokens/` and the art.

To change a token, edit `tokens.json`, then run:

```
cd backend && go run ./cmd/gentokens
```

Never edit the generated files by hand: a Go test (`backend/cmd/gentokens`) runs the generator in memory
and fails when the committed files differ from what it gives. Where the web and Flutter differ today,
each stack keeps its value under its own name (`face-label-web` and `face-label-flutter`, for example),
and the `mismatches` list in `tokens.json` says what differs. A design board settles them, and one
`look: tokens` pull request applies its values before the first release candidate.

CSS files use the custom properties (`var(--ink)`), never a new colour written as a number. A colour
that equals a token exactly is always written as the token: `TestColoursUseTokens` fails otherwise.
The colours no token has yet (a token at another opacity, the map's light wall, a few greys) stay as
numbers until the `look: tokens` pull request gives them tokens.

## The guards

**Flutter.** `test/architecture_test.dart` in `clients/flutter/agents_ui` and in `clients/macos` reads
the package's `lib/` and checks:

- every file is in a layer folder (the public library and the menu bar's `main.dart` excepted);
- a layered file imports only what its layer may (the table above), and `data` and `rules` import no
  widget library;
- no `Color(0x` outside `tokens/` and `art/`;
- no `part` files;
- each name in [ui-concepts.md](ui-concepts.md) is declared only in its owner file;
- each owner in ui-concepts.md that is in this package exists and declares one of its concept's names
  (a row marked "(not built)" has no file yet).

What breaks a rule today is listed in that package's `test/architecture_allowlist.txt`, one line each.
**That list only shrinks.** Never add a line: fix the code instead. The test fails on a line that is no
longer needed and says which to delete, and when a file has fewer colour literals than its line says,
it asks for the lower number. A file inside a layer folder never gets a line. In CI,
`.github/scripts/ui-allowlist-shrinks.sh` fails a pull request that adds a line or raises a count.

**Web.** `TestLayers` in `backend/internal/infrastructure/httpserver/web/modules_test.go` reads every
script in `static/`, comments left out, and checks:

- every import, with names or without (`import './x.js'`), in either quote style and over several
  lines, is relative with its `.js`; a file in a layer folder imports only what its layer may (the
  table above, so `rules/` may not import `art/`), never `settings.js`; no script uses `import()`;
- only `data/` talks to the service, in any script: `fetch` only in `data/client.js`, `EventSource`
  only in `data/events.js`, no `XMLHttpRequest`, `WebSocket` or `sendBeacon` anywhere else;
- no file in a layer folder touches `window`, `globalThis`, `location`, `localStorage`,
  `sessionStorage`, `indexedDB` or `document.cookie`; `rules/` and `data/` never touch `document`;
- a `PascalCase` file exports the function it is named after; files in `molecules/`, `organisms/`
  and `templates/` are all components.

A script outside the layer folders is listed in `web/layers_allowlist.txt` ("has no layer") until it
moves, and so is a file that still builds HTML from a string ("uses innerHTML", checked by
`TestNoInlineCode`: `innerHTML`, `outerHTML`, `insertAdjacentHTML`, `createContextualFragment`,
`document.write`). The map's files (any script named for the map, and the half chroma files) get no
such line at all: no markup from a string, not even the deck's own drawings parsed (`DOMParser`,
`svgNode`), and no tag written in a string. That list only shrinks, as the Flutter ones do: the tests fail on a line that is
no longer needed, and `.github/scripts/ui-allowlist-shrinks.sh` fails a pull request that adds one.
What `settings.js` does inside itself holds by review until it moves; after the React port, ESLint
boundaries do it. `TestModulesServed` checks that every import names a file that is there, and that
each script and stylesheet is served with its content type and the CSP.

## Proof for UI pull requests

- **A move changes nothing on screen.** Moving or splitting code keeps every Flutter golden and every
  web screenshot as it is; the description says "no visual change, goldens unchanged". A PR either moves
  code or changes what you see, never both. A PR that changes what you see says so in its title
  (`look: ...`).
- **Any visible change is shown side by side**: the canvas board, before, after, for every screen it
  touches, in the PR description (those images go in the description, never in the repo; only the
  baselines below are committed). It lists every
  golden or screenshot that changed, names the variant that won when two copies merge and why, and lists
  where it differs from the board.
- **Goldens and screenshots are the baseline.** Flutter goldens live in `test/goldens/` and every
  `flutter test` checks them. Web screenshots live in `clients/web/e2e/baselines` and the `web` job in
  CI checks them (see "Web screenshots"). A changed baseline is regenerated in its own commit
  (`flutter test --update-goldens`; for the web, on CI), so the review sees the images change on their
  own.
- **How the Flutter goldens compare.** `test/flutter_test_config.dart` in both packages runs
  `test/support/deck_goldens.dart` in the deck UI package before every test file: it loads the three
  bundled fonts, pins the clock (`deckNow`, a Tuesday at 14:12 local time) and sets the comparator. A
  pixel counts as changed when a channel is off by more than 8 of 255; a golden fails when more than
  16 pixels changed or the size differs. That absorbs anti-aliasing that differs between machines;
  moving a widget by 1 px changes every pixel along its edges and always fails. Failure images go to
  `test/failures/` (not committed).
- **The kit golden** (`test/goldens/kit.png`) draws every reusable widget of the deck UI package once,
  outside any screen. A move that changes one widget shows there even when no screen golden covers it.
  A new reusable widget gets a place in the kit. The web has the same: `#kit` (`pages/KitPage.js`,
  not in the sidebar) draws every atom and molecule once with fixed values, and the screenshot tests
  shoot it at the three sizes. A new atom or molecule gets a place there.
- **Screenshots come from the demo deck only**: `agentctl serve --demo` in a fresh data folder, never a
  real deck or real sessions.
- Run `flutter analyze && flutter test` in both Flutter packages, and `go vet ./... && go test ./...` in
  `backend/` for the web dashboard.

## Web screenshots

`clients/web/e2e/dashboard.spec.mjs` shoots every view of the dashboard: each page in the sidebar, Start
an agent, a board's page, setting up a new board, the agent sidebar, the agent's page, the pet view, the
panel view, the map with and without the sidebar, and the kit (`#kit`). Each at three sizes: 1440 and 1024 wide, and the
menu bar app's Settings window (960 by 660, the page as it shows in the app). The `web` job in CI
compares them with `clients/web/e2e/baselines`, and not one pixel may differ.

Each test starts its own demo deck (`e2e/deck.mjs`): `agentctl serve --demo --still` with its own data
folder, HOME, temp folder and tmux server name, a tmux that always fails first in PATH, no device
listener, and the dashboard on 127.0.0.1 on a free port. It never sees your deck or your sessions.
The browser's clock is set to the deck's time and stands still, so relative times and the pets' frames
come out the same; times of day, temporary folders, the log and the free port are masked.

The baselines are made on the CI image (Linux), because fonts render differently on a Mac. To run the
tests on your machine, for a quick look:

```
cd clients/web
npm ci && npx playwright install chromium
npx playwright test --update-snapshots   # then look at the images in e2e/baselines
git checkout e2e/baselines               # never commit images made on a Mac
```

When a pull request changes what you see on purpose, make the new baselines on CI: add a step that runs
`npx playwright test --update-snapshots` and uploads `e2e/baselines` as an artifact, download it with
`gh run download`, commit the images in their own commit, and remove the step. When a check fails, the
job uploads the report with the expected, actual and difference images.

## Status words

The web dashboard and the Flutter deck say the same status words: `rules/words.js` (`tileMeta`,
`pillText`, and `mapWord` for the map's tooltip) and `rules/status_words.dart` (`agentMetaLine`,
`agentPillLabel`). `testdata/ui/words.json` holds what each agent in `testdata/ui/agents.json` shows,
and a Node test (`clients/web/unit`) and a Dart test (`status_words_test.dart`) check both stacks
against it; `firmware/panel-core/tests/test_words.cpp` checks the boards' copy
(`firmware/panel-core/src/deck_ui.h`, and the card pills in `layout_big.h` and `layout_square.h`)
against it too, with a list of what the boards can't say. A change to a status word changes both
stacks, the boards' copy and `words.json` in one pull request (see `testdata/ui/README.md`).
`testdata/ui/needs-you.json` holds who asks you (`asksYou`) and who is on the "Needs you" screen
(`onNeedsYouScreen`, both in `rules/agent.js`) for the same agents, checked by a Node test.

## Pixel art in both stacks

The pets and hats are drawn twice: `art/pets.js`, `art/petPoses.js` and `art/hats.js` for the
browser, `art/pet_art.dart`, `art/pet_poses.dart` and `art/hats.dart` for Flutter (and a third time in C for the
boards). `firmware/deck-link/tools/pet_golden.mjs` hashes every frame the browser draws into
`testdata/ui/pet-golden.json`: each stage, egg, mood and pose, bare-headed and in every hat, every hat
colour, and every hat on its own, still and in each working frame. `test/pet_parity_test.dart` draws
the same cases in Flutter and compares. A Node test (`clients/web/unit`) checks the JSON and the
boards' `pet_golden.h` are up to date with the browser's art, so a change to the art writes both files
again and changes the Dart art to match in the same pull request. What differs on purpose goes on
`test/pet_parity_allowlist.txt`, a line and a reason each; that list only shrinks too.
