# Features

Everything the deck shows and does, in one place. The [README](../README.md) is the short version.

## The board

One tile per agent, on a 4×4 deck: the same board in the menu bar, on the desk panel and in the browser's panel view.

- **The critter** is Claude's pixel mascot (Codex threads get an onigiri) and shows what the agent is doing: thinking, reading, editing, running a command, searching the web, planning, delegating to subagents. A finished turn waves a checkered flag; an error throws both arms up; while Claude compacts the conversation it gets squeezed flat and springs back.
- **Hats.** Every agent wears a pixel hat picked by its working folder, so agents of one project look alike at a glance: 13 shapes (hard hat, cap, beanie, helmet, wizard, beret, chef, crown, headphones, propeller, top hat, cowboy, bandana) in 8 colours, chosen by a stable hash of the folder. Tap the critter on an agent's card (or click it on the agent's page in the browser) to pick another shape or colour for that folder, or go back to automatic. While an agent works its hat animates too, a pixel at a time (the propeller spins, the bandana's tails flutter on the left, the wizard's tip sways…); otherwise it stays still. From the terminal: `agentctl hats`, `agentctl set hat <agent|folder> <shape> [colour]`, `agentctl set hat <agent|folder> auto`. The hats were inspired by the hatted pixel Claudes in [“9 NEW Claude Mods that can truly change how you work”](https://www.youtube.com/watch?v=lDrAZ1wAyVs) by Jay E (RoboNuggets).
- **Agent pets** (always on for now: Settings has no switch, and an `"on": false` in `config.json` is kept but not used). Every agent gets a pet that hatches from an egg and eats the agent's tokens: input and output, not cache reads. Pets never spend tokens themselves: everything about them is counted from the agent's token numbers and the clock, without asking a model. At 50k tokens the egg is ready to hatch, but it waits for you: it wobbles and glows a little on its tile, the tile reads "ready to hatch" and **Ready for you** says an egg is ready. It hatches, with a little burst, when you open that agent (its sidebar or its pet's view), or when a board or another screen confirms it. Food keeps counting while it waits. Then it is level 1 and gets a name (kept for later: for now screens show its agent's name instead), and each level after needs 1.25 times the tokens of the one before: a baby up to level 4, a kid from level 5, grown up from 10, then strong (20), mighty (30) and legend (40). Levels never go down. Both numbers can be changed in `config.json`: `"pets": {"firstLevel": 50000, "step": 1.25}` (1,000 to 100,000,000 tokens, and 1.05 to 3). Every pet hatches with a mystery hat, picked by chance from the deck's hat shapes plus devil horns (a hat only pets wear); it stays hidden until the pet becomes a kid (level 5). It has 4 hearts: one drops every 12 hours while its agent sits idle with nothing asked (the clock stops while the agent works or waits on you, and while the service is stopped), and every 20k tokens bring one back. With 2 hearts or fewer it is hungry, with none for 3 days it is weak, and after a week without food it hibernates. Any new food wakes it with 2 hearts. Nothing ever dies. In the browser the pet takes the critter's place on the agent's tile, in its own colours, drawn in whole pixels with a black outline that keeps it readable on orange and inside its aura, and does everything the critter did: it thinks with a hand on its chin, reads with a magnifier, types ">_" on quick feet, waves a checkered flag when a turn ends, eyes a cookie until you look at the result, asks "?", throws its arms up at an error and sleeps with "z z" (an egg rocks while its agent works and shows the same bubbles; [docs/pet-poses.md](pet-poses.md) has the details). On an agent's own page the pet stands in the critter's place too, and its hat can't be changed there while pets are on (the pet wears its own). Its mouth stays open when hungry, it is pale and slumped when weak, in a block of ice when it hibernates (the ice cracks off when it eats again). From strong on it glows: a pale yellow aura, then blue for mighty, then gold with stars for legend. In an agent's sidebar the pet sits in the top-left corner, with two lines beside it (the tool and branch; its stage and level) and a slim bar to its next level ("12.7k to Lv 4", or for an egg "38k tokens to hatch"). Click the pet for its view: the sidebar widens over the deck and shows the pet big and moving on a square stage, its agent's name and what it is ("Strong Builder"), a level bar with the numbers (tokens now, tokens for the next level, how many to go), its hearts, how much it ate, its hat (a "?" until level 5) and when it hatched, the stages it grows through, each as this pet looks there (its hat from a kid on, the glow from strong on; the ones still ahead as dark shapes) and what comes next. **Back to the chat** or Esc goes back. The pets live in `pets.json` in the data folder; the API has each one as the agent's `pet`.
  On the desk panel and in the menu bar the pet takes the critter's place on its agent's tile, at the critter's size and in its own colours with a black outline (on an orange tile too), and does every pose the critter does, as in the browser ([docs/pet-poses.md](pet-poses.md)): it thinks, reads with a magnifier, types ">_" on quick feet, waves a flag when a turn ends, eyes a cookie until you look, asks "?" and sleeps with "z z"; an egg rocks while its agent works. It wears its own hat from kid on. Its mouth stays open when hungry, it is pale and slumped when weak, in a block of ice when it hibernates, and an egg that is ready to hatch wobbles: tap it on the agent's page and it shakes, bursts and hatches (the same call the browser makes when you open the agent). While pets are on, the agent's hat can't be changed on its page: the pet wears its own. From strong on it glows (pale yellow, then blue for mighty, then gold with stars for legend); the glow moves gently and holds still when the system's reduce motion setting is on. While pets are on, an agent's page has one mascot, its pet: it stands at the top left, doing its pose, next to the status, the agent's name and its session; its hearts, level and a slim bar to the next level sit in the top-right corner, so the name gets the full width (the page has no clock). Under it: what the agent does now (the command in a dark box, one line per subagent) or how it finished, up to five lines of its last prompt, its context as a row of squares (orange from 85%), where it runs, and the back button and two more (open in terminal, and interrupt or stop); with a second Claude account, the account it runs in shows beside the status, with a square in the account's colour (on a working agent, at the end of the last prompt's row); a line over the buttons, **continue on <account>**, moves the conversation to the other account (a second tap confirms). With no pet, the critter stands in the pet's place: tap it to pick a hat. A long name shrinks to fit, onto two lines if it has to. When it needs you the page turns orange, the pet sits in a dark box with a white "?", and the question, the command and the answers come right under it. A ready egg sits in an outlined box that says "tap to hatch". Questions and free-text prompts get the same boxed pet and serif question. Tap the pet for its own page: the pet big and moving, under its agent's name (pets go by their agent's name on the deck for now), what it is and its level, a level bar with the numbers (tokens now, tokens for the next level), its strength (hearts and mood), what it ate, its hat (rolled when it hatched, for good; a "?" until level 5) and when it hatched, and the next stage as a dark shape with the tokens it takes. Under it the whole path it grows along, egg to legend: the stages it has reached in their real look (its hat from kid on, the strong, mighty and legend glows), the ones ahead as dark shapes. An egg's page says how far it is to hatching, and a ready one has **Hatch it**. Every page that is not the deck (an agent, a question, the pet's page) has a back button at the start of its buttons, on the desk panel too (a swipe still goes back). In the menu bar app the same pages show at the window's size, with no text smaller than it can be read there.
- **Claude accounts.** If you use more than one Claude account (say personal and work, each its own Claude config folder), name them once: `agentctl account add personal ~/.claude sky`, `agentctl account add work ~/.claude-work yellow`. Each agent then shows a small square in its account's colour: on its tile, next to its name on the card, and in its terminal's header. Sessions you started by hand are found in every account. `agentctl new -a work` starts an agent in a given account (`agentctl account default work` changes the default). When one account runs out of usage, **continue on…** on the agent's card (or `agentctl handoff <agent> <account>`) copies the conversation into the other account and resumes it there: an agent the deck started comes back in the same tile, and a session you started by hand keeps its own terminal while the copy starts as a new agent. The original conversation stays in the first account.
- **Colour.** Orange means working; a solid orange tile means the agent needs you (a permission prompt or a question).
- **The border** fills clockwise with the agent's context window.
- **Hungry.** An agent that finished but whose result you haven't reviewed gets sliding orange stripes and a critter chomping at a cookie, until you focus its terminal or give it a new task.
- **Subagents.** A small critter in the tile's top-left corner means subagents are at work too, with a count when there are several. With Agent pets on, the corner shows only how many ("2 SUB"), and the pet tows a mini pet while its agent delegates; the pet stands at the bottom of its tile and is drawn smaller when its glow, hat or bubble would leave the tile. The agent's card lists them under "doing now", one to a row: a small critter posed by what it's doing, then its task and its type.
- **Background subagents keep the agent working.** When Claude finishes its turn but subagents it started in the background (or a workflow run) are still at work, the agent stays working: the tile reads "N subagents working" and the agent stays on the Needs you screen and the boards. A question or permission prompt from a subagent still shows as "needs you", and an error still shows. When the last one is done and Claude starts no turn of its own, the agent is done and hungry ("feed me") until you look at it. A subagent counts as working from its launch until Claude Code reports it finished, failed, killed or stopped, however quiet it is meanwhile. Subagents end with the Claude Code session: once its terminal closes, or a session is restarted or resumed, none of the earlier ones count. As a last resort, one with no sign of life for 6 hours is over. Background shell commands are not subagents and don't keep the agent working.
- **Pages.** The deck holds 16 agents per page (page = slot ÷ 16). With more, the tiles get a little shorter (they keep their width) and a row of bars appears under the grid, in the same square: the current page bright, another page orange when an agent there needs you. Swipe left and right (touch or trackpad), use ← / →, or tap a bar.
- **Needs you.** One extra screen to the left of the first page holds only the agents at work or asking you something, and the ones that finished and you haven't checked yet (hungry): those stay until you check them. An agent leaves 5 seconds after it stops needing you. The service keeps this screen as one grid of 16 spots (4×4) and tells every screen who is in which spot, so the panel, the menu bar app, the browser and the boards show the same agents in the same spots. An agent keeps its spot: nobody moves up when another leaves, a newcomer takes the lowest free spot, and an agent that comes back gets its old spot if it is free (else a random free one). The old spots are kept when the service restarts. With more than 16, the rest wait for a spot, the one waiting longest first (the count on the mark includes them). It looks like any page of the deck; the mark at the left of the page bars turns solid orange while you are on it. The deck always opens on the normal view; scroll or swipe left, press ←, or tap the mark (it shows how many agents are there) to go to it, and swipe back, press → or tap a page bar to return. The agents stay on the deck too. Screens with fewer than 16 cells (a phone, the smaller boards) show the agents in order of their spot, lowest first, as many as fit; the first spots fill first, so this rarely leaves anyone out. The square boards have it too: on the 4″ it is the page left of the first, with the same 16 spots (swipe right on the first page, tap the mark at the left of the page bars, or press BOOT after the last page), on the 1.8″ AMOLED and the T4-S3 a screen of 2×2 or 2×3 left of the list (swipe right, or press BOOT; two small marks at the top say where you are), and on the 1.47″ the mini-board while you hold BOOT. A board always starts on the normal view. Boards need the new firmware for the shared spots; older firmware keeps placing the agents by itself. The round boards don't have it yet.
- **Arranging.** Drag a tile onto any free spot to move it there, or onto another tile to swap them (long-press on touch screens). The layout is shared by every view. `agentctl move <agent> <n>` does the same from the terminal.

<p align="center"><img src="images/critters-v2.png" alt="every pose of the Claude critter and the Codex onigiri" width="80%"><br><sub>Every pose, for the Claude critter and the Codex onigiri.</sub></p>

## Agent cards

Tap a tile for its card (in the browser, the agent's own page, with a box to send it a prompt):

- **Overview.** What it's doing now, context used, tokens, estimated cost, turns and the last prompt; once it has finished, its last answer in place of the prompt. With **open in terminal**, **interrupt** and **stop** (or **resume** / **remove** once it has exited).
- **Permission prompts** show the exact command with Claude's own options; **questions** show their choices; a question with several parts goes one question at a time (pick-any ones tick, then **next**), then **submit answers**. Your answer is typed into the agent's terminal, and a prompt that has already changed is refused.
- **Your own answer.** In the browser, an agent's page also has **Type your own answer** under the choices: the deck presses Esc on the question and types your text in as the next prompt, so it reaches the agent as your reply. Agents in another app's terminal (a session started by hand) don't get it. On the other screens, free-text input sends you to the terminal.
- **Queue the next task.** While an agent works, the prompt box on its page says **Queue**: the deck keeps your prompt and types it in the moment the turn ends (**Stop and send** stops the turn first instead). One thing Claude Code decides, not the deck: if you typed ahead into a working agent (`type` mode) and it hasn't read that text yet, Stop and send stops the turn, Claude Code then runs what you typed ahead as its next turn, and your new prompt comes after that turn. Queued prompts go in one per turn, in order; the tile shows how many wait (`+2` in its corner), and the agent's page lists them, each with **Cancel**. An agent waiting on a question keeps its queue until you answer and that turn ends: nothing is answered for you. The queue survives a restart of the service. Agents whose status the deck can't see (Codex or a shell started here) get the prompt at once.
- **Last active** says when the agent last sent or got a message ("last active 3h ago"), also after a
  crash or a restart. `agentctl ls` shows it as ACTIVE, and `agentctl ls --sort active` puts the most
  recently active first.

<p align="center"><img src="images/web-permission-v5.png" alt="answering a permission prompt from the web" width="80%"></p>

## Where it shows up

| | |
|---|---|
| **Menu bar** | A critter icon that turns orange when an agent needs you; the deck drops down in the top-right corner. Esc, the ‹ button or a click elsewhere hides it; right-click opens the web dashboard. **Pin** under the deck keeps it open above other windows, where you drag it. |
| **System tray (Linux)** | The same app and critter icon in the system tray. A click opens the deck next to the icon; Esc or a click elsewhere hides it; the icon's menu has the deck, the web dashboard and Quit. Details in [clients/macos/README.md](../clients/macos/README.md#linux). |
| **Browser** | `agentctl web` opens the app with a one-time login link; `agentctl web --end-sessions` logs every browser out. Home is the deck: the agents as tiles in pages of 16, what needs you and what is ready for you, and **Panel view**, the page as the 720×720 desk panel draws it, with the Needs you screen left of the first page (the mark at the left of the page buttons, or ←), as on the panel and in the menu bar app; an agent's pet view there takes the whole width. The rest of the sidebar is its settings ([The app in the browser](#the-app-in-the-browser)). |
| **Wall panel** | A 4″ 720×720 touch panel ([Wall Panel](https://github.com/dotstartech/wall-panel): Raspberry Pi CM4, Flutter) talking to the daemon over Wi-Fi: TLS 1.3 with its own client certificate (`agentctl pair desk-panel --bundle -`). Cards close with an edge swipe. |
| **Serial boards** | ESP32 boards on USB with Deck Link: see below. |
| **Terminal** | `agentctl ls`, `sessions`, `resume`… Agent terminals are tmux sessions you attach to with `agentctl attach`, or jump to with **open in terminal**. |

## Codex sessions

Threads from the Codex app (and Codex CLI) active in the last 6 hours appear on the board automatically, drawn as an onigiri, with no wrapper and no login. agents deck reads Codex's local files read-only: names, folder, branch and model from `~/.codex/state_*.sqlite` (opened with `sqlite3 -readonly`, and as immutable while it has no `-wal` file, which a read-only open can't create), live status from the end of each thread's `rollout-*.jsonl`. If that read fails, the board keeps the Codex threads it already shows.

| | Claude Code agents | Codex threads |
|---|---|---|
| started by | `agentctl new` / `resume` | the Codex app, as usual |
| status, activity, context, tokens | yes | yes |
| cost estimate | yes | — (Codex reports no prices) |
| answer prompts from the deck | yes | no, answer in the Codex app |
| focus | the agent's iTerm tab | opens the thread in the Codex app |
| interrupt / stop | yes | no |
| remove from the board | **stop** | **hide**, until the thread is active again |

`config.json`: `"codex": false` turns it off; `"codexWindowHours": 12` widens the window.

## Agents in other harnesses

The deck doesn't need to start your agents. If you run them in a harness, it reads that harness and
shows its agents alongside agentctl's own. Each one is found by itself while the harness runs; only cmux
needs a setting changed before you can answer from the deck. To add another harness, see
[harnesses.md](harnesses.md).

### Orca

Agents you run in [Orca](https://github.com/stablyai/orca) (Claude Code, Codex and others, each in its
own worktree) show up on the deck by themselves while Orca is open. Their status comes from Orca, which
reads the agents' own hooks: working, waiting for you, done. Tokens, context and cost come from the
agent's transcript when it's a Claude session.

From the deck, **open in orca** switches Orca to the agent's terminal and brings Orca forward; answers
and **interrupt** are typed into that terminal; **hide** takes the agent off the deck until it's active
again. The daemon talks to Orca through its `orca` CLI only (`worktree ps`, `terminal list`, `read`,
`send`, `switch`). `config.json`: `"orca": false` turns it off.

### herdr

Agents you run in [herdr](https://herdr.dev) (Claude Code, Codex and the other agents it knows) show up
on the deck while herdr runs, from every herdr session: the default one and named ones
(`herdr --session work`). Their status is herdr's own: working, blocked (waiting for you) and done
(hungry until you look at it, in herdr or from the deck). A Claude agent's tokens, context, cost and
account come from its transcript, matched through the agent's process, so herdr's Claude integration is
optional.

When an agent is blocked, the deck reads the dialog off its screen: the question and its options, which
you answer from the deck. **open in herdr** switches herdr to the agent's pane and brings up the
terminal tab herdr is open in; **interrupt** presses Esc in the pane; **hide** takes the agent off the
deck until its state changes. The daemon talks to herdr through its socket API only
(`session.snapshot`, `pane.read`, `pane.send_text`, `pane.send_keys`, `pane.process_info`,
`agent.focus`). `config.json`: `"herdr": false` turns it off.

**Machines you added to herdr.** With `"herdrMachines": true` in `config.json` (off by default), the
agents on the machines you added to herdr (`herdr machine add`) show on the deck too, with that
machine's name after their title (`review · Build machine`). Prompts, answers and interrupts go
through herdr's own SSH: the deck runs your herdr command, `herdr --machine <id> …`, and opens no
connection of its own. Each enabled machine is read every 5 seconds; one that doesn't answer is tried
again after 30 seconds, and its agents stay on the deck for 30 seconds after its last good read.
**open in herdr** marks the agent seen there but brings up no tab on this computer, and their tokens
and cost aren't shown (the transcript is on the other machine). Anyone who may prompt agents on this
deck (its other machines, boards, MCP tokens) can then prompt these too, which is why it is opt-in.
Other machines of your deck see them as this machine's agents. `agentctl doctor` prints a
`herdr machine` line for each, from the deck's last read. A test deck never reads them.

### cmux

Claude Code sessions you run in [cmux](https://cmux.com)'s terminals show up on the deck by themselves
while cmux is open. Their status comes from cmux's Claude hooks, which it installs in every Claude it
starts: working, waiting for you, and hungry when a turn finishes. The deck reads them from the file
cmux keeps (`~/.cmuxterm/claude-hook-sessions.json`), so showing them needs no setup. Tokens, context,
cost and account come from the session's transcript.

Answering, **interrupt** and **open in cmux** go through cmux's control socket, which by default only
takes programs started inside cmux. To use them from the deck, in cmux set **Settings › Automation ›
Socket Control Mode** to **Automation mode** (or `"automation": { "socketControlMode": "automation" }` in
`~/.config/cmux/cmux.json`). That lets other apps you run on this Mac control cmux too. Without it, the
deck shows what the agent asks (from the hooks' note) and you answer it in cmux; **open in cmux** brings
cmux forward without picking the tab.

With access, the deck reads the dialog off the agent's screen (the question and its options) and types
your answer into the terminal; **interrupt** presses Esc; **open in cmux** switches to the agent's
terminal and brings cmux forward. **hide** takes the agent off the deck until its state changes. The
daemon uses the socket methods `surface.read_text`, `surface.send_text`, `surface.send_key`,
`surface.focus` and `system.identify`. Codex sessions in cmux aren't mirrored yet. `config.json`:
`"cmux": false` turns it off.

## Claude sessions started elsewhere

Claude Code sessions you start by hand in any terminal (plain `claude`) can join the deck too. Tap a free cell (in the browser, a free spot's **Or add a Claude session**, or `agentctl live` / `agentctl add <session>`) to see them and add one; it lands in that cell.

The list comes from Claude Code itself (`claude agents --json`), so it covers every active session on the Mac: ones in your terminals and **background** sessions (`claude --bg`, and the ones the Claude desktop app runs). Older Claude Code versions fall back to scanning for `claude` processes in terminals. The deck asks again only when Claude Code's own session files change (a session starts, ends, is renamed, starts or ends a turn, or a background session needs you), at most every 10 seconds per account, and every 5 minutes while nothing changes, so it costs next to no CPU while your sessions sit idle. A new or changed session still shows within about 10 seconds.

Added sessions are **watched**: status (working, idle, hungry when a turn finishes while watched), activity, context, cost and subagents come from the session's transcript, and **open in terminal** jumps to its terminal tab. Claude Code reports when one is blocked on you, so the tile turns "needs you"; answer it in that session (the deck can't type into it). Focus on a background session opens it in a new iTerm tab with `claude attach`. **remove from deck** takes the session off the deck; the session itself keeps running. Added sessions come back whenever they run again.

To have every one join by itself, set **Put them on the deck** to **automatically** in Settings, Agents (`agentctl set sessions auto`): each Claude session the list shows joins the deck within a few seconds, including the ones the Claude desktop app starts from another session. A session you take off the deck stays off, also after a restart of the service, until you add it again. `pick` (the default) waits for you to add them.

Their **usage** (the weekly limits) reaches the deck only from sessions that run the deck's status line. Agents the deck starts always do. To have every Claude session report it, turn on **Report usage from every Claude session** in Settings, Agents: the deck adds its status line to each Claude account's own `settings.json` (a copy of the file as it was before the deck first changed it is kept next to it as `settings.json.agents-deck.bak`, and never replaced; a copy an older version left with the deck's status line in it doesn't count, and the next time the deck changes the file, the file as it is then takes its place). Your own status line still shows, run after the deck's. Turning it off puts the status line you had back, and the file as it was when you changed nothing else in it. A test deck (one with its own data folder, `AGENTSTERM_HOME`) only changes its own accounts' folders and its own `CLAUDE_CONFIG_DIR`, never `~/.claude`. A session already running may need to start again to pick it up.

## MCP: one agent runs the others

The deck is an MCP server, so one agent (Claude Code, for example) can orchestrate the others: list
them and what they ask, send an idle agent a task (`send_prompt`), queue one for a busy agent to get
when its turn ends (`send_prompt` with `mode: queue`; `list_queue`, `cancel_queued`), answer a
question, interrupt a turn, and start a new agent in a folder with a first prompt (`start_agent`). Make a token in Settings,
Agents, MCP (or `agentctl mcp token create <name>`), then add it over HTTP (`POST /mcp` on
`127.0.0.1`) or stdio (`agentctl mcp`). Prompts reach agents the deck started and agents in herdr,
cmux and Orca; sessions started by hand in another terminal stay read-only. Every call is checked
against the token's scope and audited under its name. [mcp.md](mcp.md) has the tools and the
security model.

## Telegram: messages to your agents

A Telegram bot can feed your agents: your private chat with it goes to one agent, and each group you link
goes to its own. Whatever you send or forward (text, photos, albums, files, video, voice, stickers) goes to
that chat's agent as one prompt, a few quiet seconds after the last message. The agent gets the text, who
wrote a forwarded message and when, and the absolute path of every file, next to the message it came
with. Set it up with `agentctl telegram` ([install.md](install.md#telegram)).

- **One account.** The bot listens only to the Telegram account that paired with it, in every chat. Anyone
  else gets no answer, and their messages are counted but never kept. Pairing (`/start <code>`) works only
  in your private chat with the bot.
- **You approve every new chat.** The right code never lets anyone in by itself: it uses up the code and the
  chat waits, with the name of whoever sent it, until you approve it on this computer (`agentctl telegram
  approve`). A group you `/link` waits the same way, because its other members could reach the agent too.
  While a chat waits, nothing it sends is kept, and the bot says so at most once every 10 minutes. Deny
  removes the chat (`agentctl telegram deny`); a denied private chat needs a new code to ask again. Approve
  and deny exist only on this computer: never on the network, never as an MCP tool. Chats from before
  this update count as approved.
- **Failed tries raise an alert.** A wrong, expired or missing code, or a `/start` or `/link` from an account
  that isn't paired, is a failed try. Each gets the same one line, "This bot is private.", at most once a day
  (nothing in a group), so nothing tells a stranger whether a code was close. Six failed tries within an hour
  of each other from one account or group open an alert: the waiting code is cancelled, and that sender is ignored, with
  no answer even to a right code, for 24 hours, 24 more for each try after, never past 7 days. More than 20
  failed tries in an hour from anyone open one alert for the whole bot. A denied chat's account (or a
  denied group) is ignored for 24 hours too. Alerts stay until you acknowledge them (`agentctl telegram
  ack`); the ignore lifts with time. A quiet sender is forgotten after 7 days.
- **Groups.** Make the bot an admin of the group, send `/link` there, and approve the group. Without admin rights the bot sees
  only commands, so `/link` says how to fix it, and the group can't get an agent until then. If someone
  else adds the bot to a group, it leaves. A group that becomes a supergroup stays linked.
- **One agent per chat.** `agentctl telegram link <agent>` picks the private chat's agent, and `--chat <title
  or id>` a group's (`agentctl telegram chats` lists them); every batch goes there, queued while the agent is
  busy. The bot answers each batch once, in the chat it came from, naming the agent by its title:
  `Night shift got your message and a photo.`, or `Night shift is busy. Your 2 messages are next in line.` while it
  waits. That same answer is edited when the turn starts, and the chat shows typing… while the agent
  works. A batch that couldn't go at first ends as `Delivered to Night shift · 2 messages`. `/status` in a
  chat says where it stands.
- **Nothing is lost.** Each message is saved in its chat's inbox (`telegram/<bridge>/inbox/<chat>/<date>/<batch>/`
  in the data folder) before Telegram is told it was read. If a chat has no agent, its agent has ended, or
  the bot was removed from the group, its batches are held there, in order, and the bot says so once per
  batch; one chat waiting never holds up another.
- **Files.** Saved in the batch's folder with their own names. Telegram doesn't let bots download files over
  20 MB: those, and any file that fails after three tries, are named in the prompt and the answer, so you
  can open them in Telegram.
- **Several bots.** Each bridge is one bot and one account; `--bridge <id>` picks one when there are
  several. One bot can't serve two bridges.

## An agent's results

When an agent is done, `agentctl result <agent>` shows what it left, on this computer or another
machine of the workspace: its branch, the files it changed, its last answer and the links in it (a
report, a page it published). `--diff` prints its changes, and `--get <path>` copies a file from its
folder to where you are. MCP clients get the same with `get_result`. The links also come with the agent
in `GET /v1/state` (`results`), other machines' agents included. To bring the work itself over, push the branch and pull it: see
[An agent's results](protocol.md#an-agents-results) for what is read, and what is refused.

## Restart an agent (its tools reload)

`agentctl restart <agent>` quits the agent's Claude and resumes **the same conversation** in the same
slot: same deck id, title, folder, account and hat, and the same context, history and memory. Its
connectors and MCP tools load again, for example after an MCP server added tools. `agentctl restart
--all-idle` does every idle Claude agent, one at a time.

**A restart keeps the conversation; it never starts a new one.** An agent with no session to resume
is refused before anything is touched. If the resume fails, the agent stays ended on its conversation
and `agentctl resume <agent>` can try again. Working agents and ones waiting on a question are skipped
unless you add `--force`; shells, Codex agents (not yet), ended agents (`agentctl resume` brings those
back) and sessions the deck didn't start are always skipped. `--dry-run` says what would happen. Each restart is in the audit log.

In the browser, the agent's page has **Restart** under **More**. On an idle agent one click restarts
it; on one that works or asks you something, it asks for a second click (the same as `--force`). The
line under the buttons says how it goes: restarting, then restarted, or why not. Agents can also
restart each other through MCP (`restart_agent`, `restart_idle_agents`).

## When the Mac is busy

The deck watches how busy the whole computer is (100% means every core busy). When the CPU stays
over your limit (80% by default) for a while (2 minutes by default), the deck calls the Mac busy. It
is calm again once the CPU has been under the limit minus 10 (70%) for a minute; the gap stops it
going back and forth.

While the Mac is busy:

- **It warns you.** The log says so, with who uses the CPU, when it gets busy and when it calms
  down. The bar at the top of the app starts with "92% CPU" in orange. Home shows a warning with how
  busy it is, for how long, your limit and where it comes from ("Your limit is 60% until 18:00, from
  the schedule."), what is held, and a Who uses it link to Using the most, in Settings, Agents, When
  the Mac is busy: the biggest users, agents, other programs and the deck itself, each with a bar.
  While a schedule is on, the CPU cell on Home says the limit ("limit 60%", or "70% till 18:00" for
  a limit you picked) instead of "calm".
- **It holds what can wait** (Hold queued prompts, on by default). Queued prompts wait, and the
  agent's queue marks each one Held. Prompts from an MCP client wait in the queue too, even for an
  idle agent. Starting agents is never held: `start_agent`, `agentctl new` and the deck's **+** start
  an agent at once, however busy the Mac is. What you type or press on the deck, a board or in the browser still goes
  in at once. **Send them now** on Home, or Send now over an agent's queue, lets the queued prompts
  go for this busy spell; the next one holds them again.
- **It slows down the heaviest agent** (Slow down the heaviest agent, on by default, macOS only).
  The agent using the most CPU (at least 5%) runs in the background: every process on its terminal
  moves to the efficiency cores and its disk use is throttled, the way `taskpolicy -b` does it. It
  keeps working, only slower, and so do the processes it starts later (the deck looks again every 30
  seconds). If the Mac stays busy for another window (2 minutes by default), the next heaviest agent
  is slowed too, 3 at most. In Using the most, an agent the deck slowed shows **Slowed**, and
  one you slowed shows **Slowed by you**, each with **Full speed**, which puts it back for the rest
  of this busy spell; any other agent shows **Slow it**, to slow it by hand. Agents you slow don't
  count toward the 3, and turning Slow down the heaviest agent off puts back only the deck's picks.
  It is all undone when the Mac is calm, when the agent ends and when the deck stops; after a
  crash, the deck undoes it when it starts again (it keeps the slowed processes in `slowed.json`).
  The deck never changes a nice value, never pauses or stops a process, and never touches other
  programs or its own processes.

  Only agents whose terminal the deck knows can be slowed: the ones it started, and Claude sessions
  started by hand in a terminal. Agents in the Codex app, Orca, herdr and cmux, and background Claude
  sessions, are not slowed for now.

Change it in Settings, Agents, When the Mac is busy: watch the CPU or not, the limit (60 to 95%), how
long (1, 2 or 5 minutes), whether to hold and whether to slow. It is stored in `config.json` as
`"cpuGuard"`. On Linux and Windows it warns and holds the same way, but slows nothing; where the deck
can't read the CPU, it says so and holds nothing.

**What an agent runs.** The load usually comes from what an agent starts (a build, the tests, a
simulator), not from the agent itself, so each agent in Using the most lists its biggest programs,
such as `xcodebuild 30%, swift-frontend 12%`. They are the programs on the agent's terminal; an app
the build opens on its own (the iOS Simulator) shows as a program of its own. The log line on
getting busy names them too.

**A schedule for the limit.** Turn on Follow a schedule to give parts of the week their own limit:
say 60% on weekdays from 09:00 to 18:00, when you work next to the agents, and the plain limit (80%)
the rest of the week. Blocks go in half hours, on the Mac's own clock, and a block that ends before
it starts runs past midnight; two blocks can't cover the same time. The deck looks every minute and
logs each change ("limit 60% from the schedule (Mon 09:00-18:00)"). A limit you pick by hand while
the schedule is on lasts until the schedule's next change, then the schedule takes over again;
Back to schedule ends it sooner.

From a terminal: `agentctl cpu` prints the limit and where it comes from, `agentctl cpu schedule`
the week, `agentctl cpu limit 70` picks a limit until the schedule's next change (`--for 3h` for a
set time; with no schedule, without `--for`, it is the plain limit), and `agentctl cpu limit
schedule` goes back to the schedule.

## Agent terminals

- **Focus.** iTerm's local API selects the agent's tab and pane, then iTerm's `StealFocus` escape brings the window forward, including a hidden hotkey window. `agentctl set term tmux` switches your last-used tab to the agent instead; `window` only raises its window.
- **Mouse.** tmux mouse mode is on, so the wheel scrolls the agent's history. A drag selection stays highlighted and goes to the clipboard; double-click selects a word, path or URL, triple-click a line; typing afterwards goes to the agent. A click on an http or https link opens it in the browser. A click on a file link shows the file in Finder and never opens it, so a script or an app in a repository can't start from a click. Other links do nothing. `agentctl set mouse native` hands the mouse to iTerm instead.
- **Tab names** follow the name Claude Code gives the session.
- **Header.** Each agent terminal has a band at the top: the agent's critter (Claude Code's logo, in quarter blocks) in its hat, its name, status and how long it has been in it, folder, branch, model and effort, the context bar, tokens, cost and turns, what it is doing or asking, and its subagents. `agentctl set header off` removes it.
- **After an iTerm crash** the agents keep running in tmux; `agentctl reopen` opens a tab for each one again.

## Restore after a tmux crash or reboot

If the tmux server dies under live agents (a crash, a reboot), they are marked **lost with tmux** and stay on the board, Claude agents too (Claude Code ends its session on the hang-up, a moment before the deck sees the server gone). `agentctl restore` (or **Restore all** on Home in the browser) brings them back: Claude agents resume their own conversation, other tools start fresh in their folder, each in its old spot. `agentctl set restore auto` does it as soon as the loss is noticed. `agentctl restore <name>` brings back just that one (any part of its name works), and asks before
restoring more than 5 at once. `resume` and `restore` are the same command: name an agent or a Claude
session and it comes back (restored, resumed or started) and opens; one still running just opens.

## Simulated agents

`agentctl sim start --root ~/dev --slots 12` fills the board with simulated agents that "work" on the real projects under `~/dev`: they read, edit, run commands, ask questions, hit errors and sometimes compact. They're read-only (they list file names and never open, change or run anything). `agentctl sim stop` removes them.

## Serial boards (Deck Link)

Small boards (ESP32 and the like) connect over USB serial with Deck Link, a protobuf protocol with the
same agents, statuses, prompts and actions as the web API ([protocol](link/protocol.md)). The same
frames also travel over Wi-Fi (TLS 1.3) and Bluetooth LE: three transports, one device, scope and
audit log. The
[firmware kit](../firmware/deck-link) does the protocol; its examples are a status LED, an OLED tile
with a button, and a rotary-encoder knob. Ready-made devices are in
[firmware/devices](../firmware/devices), and [devices.md](devices.md) tours them with screenshots: two
round Waveshare screens (2.8″ and 2.1″) with the spring carousel, the Waveshare 4″ square with the desk
panel's 4×4 grid, the Waveshare 1.8″ AMOLED and the LilyGO T4-S3 with scrolling tiles, and the
read-only Waveshare 1.47″ strip. The touch boards answer prompts with scope `act`, and their `idf5`
builds also work over Wi-Fi. They share [firmware/panel-core](../firmware/panel-core).

```sh
agentctl link ports                      # USB serial ports that look like boards
agentctl link add /dev/cu.usbmodem1101   # the daemon only ever opens registered ports
agentctl link                            # what's connected
```

A registered port keeps its board's USB identity (vendor, product and serial number; an ESP32 on its
own USB gives its MAC). macOS names a port after its place on the hub, so plugged in one hub level
further down, the same board comes back as `/dev/cu.usbmodem111401` instead of `…11401`, and Linux
numbers `ttyACM` ports in plug order. When a registered port's path is gone and exactly one
plugged-in port has its board's identity, the deck moves the registration there (in `config.json`
too) and connects; you don't register it again. Ports registered before this learn their identity the
next time the board is plugged in. A USB adapter with no serial number (some CH340 and CP210x boards)
stays registered by its path only.

A new board plugged into a registered port is approved at once with scope `act` (it can answer
prompts): the USB cable on your Mac counts as your consent, and the audit log says so. `admin` is given
by hand (`agentctl devices scope <name> admin`); `agentctl devices auto-approve usb off` makes new
boards wait for `agentctl devices approve <name>` instead. A revoked board stays revoked until you
approve it again, and nothing is ever approved over Wi-Fi.

**Wi-Fi.** The touch boards on their `idf5` firmware (the round ones, the 4″, the 1.8″ AMOLED
and the T4-S3) also work without the Mac's cable. Plugged in
and approved, a board pairs by itself: it gets its own certificate from the deck. Tell the deck your
network once, and every board plugged in after that gets it by itself:

```sh
agentctl link wifi --default --ssid "my network"     # asks for the password; kept in the Keychain
```

Or give one board a network of its own (the default then leaves it alone; `--use-default` undoes it):

```sh
agentctl link wifi waveshare-touch-lcd-21-3fa9c1 --ssid "my network"   # asks for the password
```

The password goes over the USB cable to the board; the Mac keeps only the default's, in the Keychain,
and never logs it. The board tries the network at once; `agentctl link wifi` (or, for the default,
`agentctl link`) tells you whether it worked. From then on, powered
anywhere without the Mac on its USB port, the board joins the network and connects to the deck over
TLS, as the same device: same name, scope and audit log. Plugged into the Mac again, it switches back
to USB. `agentctl link` shows how each board is connected; `agentctl link wifi <board> --forget` drops
the network, `agentctl devices revoke` cuts a board off on both. See
[link/protocol.md](link/protocol.md#pairing-and-wi-fi).

**Bluetooth.** The touch boards' `idf5` firmware also speaks Deck Link over Bluetooth LE, through a
small helper in the macOS app (`deck-ble`): for a board next to a laptop with no Wi-Fi and no cable,
or to set up a board without plugging it in. Only the macOS app has the helper so far; Linux and
Windows say Bluetooth isn't available. Firmware updates never go over Bluetooth: they need Wi-Fi or
the cable. Nothing is approved on sight: you add a board yourself,
and the computer pairs with it while you type the 6-digit code the board shows. Over that link it
pairs for Wi-Fi and takes the default network, as on USB. Each board has an uplink preference (`auto`:
USB, else Wi-Fi, else Bluetooth; `wifi`; `ble`), which the deck also sends to the board:

```sh
agentctl bluetooth scan                  # boards nearby, in setup or not
agentctl bluetooth add deck-1a2b3c       # type the code on the board into the window macOS opens
agentctl devices uplink <name> ble       # Bluetooth only; Wi-Fi stays off
```

See [protocol.md](protocol.md#devices-and-security) for the security rule and its known limits.

With auto-approval off, a new board waits for approval and starts with view-only access. The daemon lets go of a port while
another program has it open: at once for `agentctl flash` and the deck's own installs, which borrow
it; for other programs (a flasher, a serial monitor) when the board goes quiet, and at least every ten
minutes. `agentctl link sim` is a board without
hardware; `agentctl link check <port>` tests a board's firmware against a demo deck. To build a new
device, see [link/new-device.md](link/new-device.md).

## Magic trick

A party trick for two screens: knock on a small board and the agents on another screen fly onto it; knock
again and they fly back. It is off until you switch it on.

- **Set it up** in Settings, Boards, Magic trick: pick the **giver** (any screen: the wall panel, a board)
  and the **receiver** (a board with a motion sensor, like the 1.8 inch AMOLED), and the corners the tiles
  fly to and from on each. Then switch it on.
- **Do it:** on the receiver, pull the menu down from the top edge and switch **Magic trick** on. Its grid
  goes empty. Knock once on the board (on a table, or with a knuckle): the agents the giver shows fly off the
  giver to its corner and onto the receiver from its corner; their places on the giver stay empty. Use them
  on the receiver as usual: open them, scroll, shake one. Back on the receiver's grid, knock again: they fly
  back. The receiver then shows its empty grid, and knocks do nothing, until you switch Magic trick off in
  its menu.
- **What is taken:** the agents on the giver's screen when you knock: the open page on the wall panel, the
  tiles on screen on a board. At most 16.
- **Other screens** (the menu bar, the browser, other boards) are not part of it and show every agent all
  along.
- If the receiver goes quiet mid-trick (unplugged, restarted), the giver gets its agents back after 30 s.
  Switching the trick off in Settings gives them back at once.

## The agent map

Every agent on one canvas (the Map tab), with a line between each two agents that are linked
([Links between agents](protocol.md#links-between-agents)). A line follows where the tiles are, not
their ranks: it leaves an edge of one tile (at its middle when it is the only line there) and comes
into an edge of the other, usually the bottom of the tile higher on the map and the top of the lower
one (two tiles level with each other join side to side), by a short way that passes under no tile and
keeps a little air round every tile and project tag. A line onto a tile's top lands just left of its
project tag, never through it, and never on the right, where the status badge sits; it comes in at a
side only when no spot on the top works. Several lines on one edge leave side by side, evenly 12
apart, and fan out without crossing; the group may sit a lane or two off the middle of the edge so a
line can drop straight down, and now and then a lane is left empty instead of a jog. Lines never
share a run and cross as little as they can. A line goes round a project's block of tiles unless one
of its two agents is in it; then it comes in at an edge that faces out of the block, not between its
tiles, and into a tile's bottom only when its top and sides are out of reach. No line ends under a
tile's status badge, and its corners are always full, even curves. Drag a tile and its lines follow it.

- **Comets:** each message from one agent to another flies as a comet from the sender to the
  receiver: along their line when they are linked, else along a dashed route of their own. A
  message from a sender the deck couldn't name comes from a small "?" beside the receiver.
- **Where tiles go:** the first time, the agents are grouped by project, one cluster each, plus one
  for the agents with no project. After that a tile stays where it is: a new link or rank moves
  nothing. A new agent lands next to its project's tiles. When an agent's project changes, its tile
  moves next to the new project's, unless you dragged it there: a tile you dragged only moves when you
  drag it again (or Re-arrange all). Removing an agent takes its tile away.
- **Tidy up** puts every tile you didn't drag back in order; **Re-arrange all** moves every tile.
  Positions are kept on the workspace's shared feed, so every machine of a workspace shows the same
  tiles, and so are the links; a tile the map placed by itself never replaces one you dragged or
  laid out, on any machine. Zoom and centre are each machine's own ([The agent map](protocol.md#the-agent-map)).
- **The wall** (W, or the wall button) shows the map alone, full screen, for a screen on the wall,
  on a dark or light ground. It only watches: nothing is selected or moved there. Esc leaves it.
- **Linking agents on the map:** drag from a dot on a tile's edge to another tile, or Option-drag
  from one tile to another: the link is made as you let go. A tile's menu (right click) has Link
  with…, a list of the other agents: choose one to link, or a linked one (marked) to unlink. Click a
  line to select it: drag either end to another agent to move the link there, or delete it. Each
  change is saved at once with `/v1/links`, and both agents get a message saying who they are now
  linked with (or no longer linked with). The map never changes ranks.
- **Hover and legend:** hovering a tile shows who it is and what it is doing now. The help button
  (on the wall, the last of the top tools) opens a legend of the tiles, lines, comets and marks.
- **Boards** get the links and each agent's rank: they can't draw the map.

## The app in the browser

`http://127.0.0.1:7340/` on this computer (`agentctl web` opens it with a one-time login link), and the
tray app's Settings window, which shows the same app. It never listens on the network. A login lasts
until 7 days pass without use, 30 days at most, and belongs to the browser that opened the link;
`agentctl web --end-sessions` logs every browser out. A sidebar on the
left lists the pages in three groups, with counts for what waits for you; the button at its top folds it
to icons (the browser remembers which). Everything on it is also a command.

| page | what you can do | in a terminal |
|---|---|---|
| Home | the deck: a strip with how many agents need you, updates ready and boards waiting; the agents as tiles in pages of 16 (drag one onto another spot to move it); once you have projects, **All** or **By project** over the tiles: By project puts them under a header per project (its name, how many agents, and which of its folders they work in, with a count each), then **No project**, and a chip per project shows only its agents. There a tile moves only by dragging it onto another tile of the same project. This browser remembers the choice; All is the default; **Needs you** and **Ready for you** beside them. A tile opens the agent in an orange column beside the deck: its question with the answers (keys 1 to 9 answer it), or what it is doing and its last prompt, a box to send it a prompt (or queue one while it works, listed with **cancel**), its usage, context, tokens, cost and turns, **Open in terminal** and **Interrupt**. **Full page ↗** opens the agent's page: the same column wide, in two columns, with the four big numbers and **More** (**Restart**, **Continue on** another account, **Link Telegram here**, **Stop**), **Stop and send** beside **Queue**, and the deck in small and who else needs you beside it; a click on the critter picks the folder's hat. A free spot starts an agent in one of your projects, with a first prompt if you like. **Panel** shows the page as the wall panel draws it (Esc leaves) | `agentctl ls`, `agentctl new`, `agentctl move`, `agentctl restart` |
| Agents | which tools were found and how many agents each has; your projects; whether Claude sessions started elsewhere join the deck by themselves, and the ones running outside the deck (Add to deck); accounts, their colours and the one new agents start in; MCP tokens; what to do [when the Mac is busy](#when-the-mac-is-busy) | `agentctl live`, `agentctl set sessions`, `agentctl accounts`, `agentctl mcp token`, `agentctl cpu limit` |
| Boards | tabs: **Your boards** (what waits for your approval, then each board with its screen and how it is connected), **Add a board** (over USB, or Look for Bluetooth boards nearby and add one with the code on its screen), **Magic trick**, **USB ports** (forget a port, or say a port is a board). A board's own page: rename, how it is connected and its uplink, its Wi-Fi, Bluetooth, what it may do, its part in the magic trick, update its firmware or install a firmware file of your own, cut off, remove. A new ESP32 on USB appears under Waiting for you; Set it up asks whether it's yours, looks at it, lets you pick the board and installs the firmware with a progress bar | `agentctl devices`, `agentctl ports`, `agentctl flash --board`, `agentctl firmware add`, `agentctl bluetooth` |
| Network | whether paired devices may connect over the network, the Wi-Fi network boards get on USB or Bluetooth, each board's network, whether Bluetooth is on and allowed, pairing a phone or desk panel and the ones paired | `agentctl settings network`, `agentctl link wifi`, `agentctl pair` |
| General | start when you log in (the service; on Linux the tray app too, when it's installed; on macOS add the app in System Settings > Login Items), bring agents back after a restart, notifications and their sound, install the `agentctl` command | `agentctl settings`, `agentctl install` |
| Updates | the version you have, what's new, Install and restart; tell me, automatic or never check, Check now; boards with newer firmware | `agentctl update`, `agentctl devices update` |
| Troubleshoot | is the service running and for how long, restart it, a report to copy (versions, platform, board models; no names, folders or prompts), the last lines of the log, where its files are | `agentctl status`, `agentctl diagnostics` |
| About | version, how it was installed, links | `agentctl version` |

**Projects** are what you start agents in: a name and one or more folders (an app, its website and its
server can be one project; new agents start in the first folder, or pick another when you start one),
each with, if you like, the tool it runs
(Claude Code, Codex or a shell), the Claude account and a hat. Add, change and remove them in Agents,
Projects; folders your agents already work in are offered there too (**Keep it** as a project of their own, or **Add to…** an existing one). Agents in a project
wear its hat, since a hat belongs to the folder. Home starts an agent in a project from a free spot:
pick the project, the tool and account (the project's by default) and a first prompt. The prompt goes in once
the agent is ready; if it first asks you to trust the folder, the prompt waits in its queue (the agent
shows it as queued) and goes in once you answer. The prompt sits in the agent's queue while the agent
starts, so restarting the deck in that minute doesn't lose it. They are kept on the workspace's
shared feed, so every machine of a workspace has the same projects. A project can span machines: each
machine keeps its own folders for it (your laptop's checkout of the app, the server's), and the
name, tool, account, hat and tags are the same everywhere. A project with no folder on this machine
can't start an agent here, and says which machines have one. The first time a deck with the shared
feed starts, the projects, links and map it kept in its own files come onto the feed; the files stay
as they were. Two machines with a project of the same name end up with one project, holding both
machines' folders.

Every agent knows its project: an agent working in a project folder, or in a folder inside one such as
a worktree, is that project's, wherever you see it (the browser, the API, boards over Deck Link and
`list_agents` over MCP, which can also list one project's agents, as `list_sessions` can for sessions
started elsewhere). When folders of two projects hold
an agent's folder, the deeper one wins, so a project for `~/dev/app/ios` gets the agents there and a
project for `~/dev/app` the rest. A folder belongs to one project: saving a project with a folder
another one has already is refused, and says which. If an older `projects.json` lists a folder in
two projects, both are kept, the first in the list gets its agents, and saving either asks you to
take the folder out of one.

**Today** on a project (Agents, Projects) shows its day so far, since midnight: a line per folder with
the agents working in it now (a worktree inside the folder is named), their status, and how long the
folder's agents worked today, with a bar to compare the folders. Worked means running: on a turn, or
with subagents at work; waiting for you and idle don't count. The time comes from the status changes
the deck sees, so it starts when the deck does (an update or restart keeps it), and agents removed
today still count until the service stops. A folder nobody worked in today says so.

**New boards.** A port is listed from its USB id alone and never opened until you say it's yours.
Then the service asks the board: a board running agents deck says what it is; anything else is asked
through the ESP32's bootloader, and you pick from the boards that fit its chip and flash. If it
doesn't answer: hold BOOT, press RST, let go of BOOT, and try again. Picking the wrong board does no
harm: install again with the right one. Firmware built on this computer (`agentctl firmware add`)
is offered there too, also in a copy built from source, which won't install firmware downloaded from
a release. Without one, **Install a firmware file...** sets the board up from a full image on this
computer instead ([flashing.md](flashing.md#from-the-app-settings-boards)).

**Board updates** are never automatic. A board on USB is written by the flasher (it keeps its name,
pairing and Wi-Fi); a board on Wi-Fi downloads the update from the service over its encrypted link
and goes back to its old firmware if the new one doesn't reach the deck. Each board says which
firmware it runs and whether it is up to date, has an update, or runs something newer than the latest
release. **Install a firmware file...** installs a build of your own from this computer, over Wi-Fi
or USB ([flashing.md](flashing.md#from-the-app-settings-boards)).

**Firmware built on this computer.** `agentctl firmware add <folder>` keeps the release script's
files for a board (`agents-deck-<board>-<version>.bin`, `.app.bin`, `.manifest.json`) in the
service's `firmware-builds` folder, after the same checks as a picked file. A board that runs an
older version then says **0.2.0-dev.7 built on this computer** with an **Install** button: one click,
over its USB cable when it's plugged in (the full image), else over Wi-Fi (the app image). When a
release is newer still, and this copy can install releases, the line offers the release instead.
It works with or without a release key, every install checks the files again, and nothing of it
comes from the network ([flashing.md](flashing.md#firmware-built-on-this-computer)). `agentctl
firmware ls` lists the builds, `agentctl firmware rm` removes them.

**App updates.** The service looks for a new release two minutes after it starts and then daily.
"Tell me" downloads and checks it and waits for you; "automatic" also installs it; "never check"
doesn't look. A build without a release key lists versions but never installs anything from the
network.

The calls behind the page are the management API, `/admin/v1` ([protocol.md](protocol.md#management-api-adminv1)):
on this computer only, never on the network.

## Machines in the browser

Adding, removing and repairing machines, moving agents between them and choosing where new agents
start: [machines.md](machines.md).

In a workspace of more than one machine, the dashboard shows which machine each agent runs on:

- Every tile and Needs you row has the machine's letter, in its colour. The colours come from the
  service, so every machine, the browser and boards show the same one.
- Home has **By machine** next to All and By project: a section per machine.
- When a machine is out of reach, its agents' tiles turn grey and dashed and say so. One that asks you
  something stays in Needs you, with its machine's letter grey and "out of reach" after its question, so
  you never lose sight of it; an answer waits and goes out once the machine is back. A banner over Home says since when, how many were waiting on you and how
  many calls wait to go out. **Do nothing** hides it until the next time (Machines, When a machine is
  out of reach, Ask me). When the machine is back, a note says so and how many waiting calls went out.
- An agent on another machine says where it runs in its details. Its terminal is on that machine, so
  Open in terminal is off.
- Agents, Projects shows a project's folders on the other machines, by machine.

## Machines on the desk panel, the menu bar and boards

The desk panel, the menu bar app and the boards show the same, once the deck has another machine's
agents:

- Every tile has its machine's letter in the top-left corner, in the machine's colour.
- The machines' letters sit in the bottom-right corner of the panel and the 4" board, by name; a
  machine out of reach has a grey letter.
- When a machine is out of reach, its agents' tiles turn grey and dashed and say "out of reach". One
  that asks you something stays on the Needs you screen and in its count.
- An agent on another machine shows that machine on its card. Its terminal is on that machine, so the
  terminal button is off.
- The menu bar's status line says "home-1 out of reach" after "running" while it lasts; a click opens
  Machines.

The round boards and the 1.47" board don't show machines yet.

**Viewing** (at the top of the menu, once the workspace has another machine) shows another machine's
deck in this browser: its agents, tools, boards, settings and updates, read-only, after that machine's
view password. It asks every time and keeps the password nowhere. See
[machines.md](machines.md#let-other-machines-view-this-one).

**Machines** (in the menu under Hardware, where this machine can be in a workspace) lists the machines
with their version, agents, accounts and how fast they answer. **Invite a machine** makes a one-time code (a new one cancels the one before it)
and the line to run on the new machine. **Join a workspace** checks the other machine as you type its
address and code: Join turns on only once its fingerprint matches the code, so no one in the middle can
pose as it. This machine's row offers Join a workspace while the machine is on its own; once it is in a
workspace the row offers **Leave** instead (press it twice): the other machines are told and forget it.
A machine counts as in a workspace from the moment it is introduced to another, before the two are
linked. Leave goes once: while it is on its way the button says "Leaving…" and can't be pressed. When
the other machine can't be reached, the check says why from your side ("nothing answers at
attic.lan:7341: is agents deck running there, and is port 7341 open?"). Under a machine's row the page
shows what this machine saw about its CA: it came back with another CA, it was offered with two CAs, or
a record naming another CA was refused, each with the command that settles it.
Every other machine's row offers **Remove**, like `agentctl machines remove`. The first press says under
the row what happens: the machine is cut off at once, its agents leave this deck (they keep running
there), every other machine is told, and it can come back only with a new join code. A second press
within 10 seconds removes it. A machine out of reach can be removed too: it learns it was removed when
it is next seen. Remove goes once ("Removing…"); when it can't, the row says why (only an admin can, or
another machine removed it first).

## Settings

`agentctl get` lists them; `agentctl set <key> <value>` changes them.

| key | values |
|---|---|
| `term` | `iterm` (default), `tmux`, `window`: how focus shows an agent |
| `mouse` | `tmux` (default), `native`: who owns the mouse in agent terminals |
| `restore` | `ask` (default), `auto`: what happens to agents lost with tmux |
| `header` | `on` (default), `off`: the band at the top of agent terminals |
| `sessions` | `pick` (default), `auto`: Claude sessions started elsewhere join the deck when you add them, or by themselves |
| `web` | `local` (default), `lan`: also serve the dashboard on your local network |
| `hat` | `agentctl set hat <agent|folder> <shape> [colour]`, `none` or `auto`: the hat of a working folder (stored in `config.json` `"hats"`) |
