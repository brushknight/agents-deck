# The shared feed

The shared feed holds the state that any machine of a workspace may change, and keeps it the same on
every machine. The wire format and the security are in [protocol.md](../protocol.md#machines-multi-node)
("The shared feed"); this page is for code that puts state on it.

## Where it lives

| layer | package | what |
|---|---|---|
| domain | `domain/clock` | the HLC that stamps every entry |
| domain | `domain/replica` | an entry, the merge rules, the limits, when a tombstone may go, what a seal signs (`seal.go`) |
| application | `ports/repository` (`FeedRepository`) | what the feed needs from storage |
| application | `services/feed` | the API below, and the exchange between machines |
| application | `services/records` | the records on it: projects, links, the map, workspace settings |
| infrastructure | `feeddb` | the SQLite file, `feed.db` in the data folder |
| infrastructure | `pki` (`feedseal.go`) | this machine's feed key, sealing its writes, checking others' seals |
| infrastructure | `httpserver/node` (`feed.go`) | `POST /node/v1/feed` over the link, collection of tombstones, the CAs seals are checked against |

## The API

Everything is addressed by a collection (what the state is about: `project`, `link`, `setting`) and a
key. Names are at most 256 bytes; a value is any JSON up to 64 KiB.

| call | what it does |
|---|---|
| `Put(coll, key, value)` | sets a register; the later write wins everywhere |
| `Delete(coll, key)` | removes a register; a write made after it, anywhere, brings it back, an older one doesn't |
| `Get(coll, key, &out)`, `List(coll)` | reads registers (deleted ones are not there) |
| `Add(coll, key, elem)` | puts an element in a set; wins over a remove made elsewhere at the same time |
| `Remove(coll, key, elem)` | takes an element out of a set, as far as this machine has seen it |
| `Members(coll, key)` | the elements of a set, each once, in the order they were first added |
| `MembersBy(coll, key)` | `Members`, with the machines whose adds keep each element in (only where the add is sealed, or made here) |
| `ListStamped(coll)` | `List`, with each register's stamp and `Proven`: its stamp names the machine that wrote it (sealed, or written here) |
| `Do(ops...)` | several of the changes above (`PutOp`, `DeleteOp`, `AddOp`, `RemoveOp`) in one transaction, each stamped after the one before |
| `UseSeals(sealer, verifier)` | this machine seals what it writes and checks what it takes in (the node manager calls it) |
| `OnLegacy(fn)` | a hook told, at each `UseSeals` while there are any, the live entries and register tombstones in this machine's name not on `replica.AnyWriter`'s list, and the adds it removed itself whatever their key, kept from before the feed knew where entries were made: it writes again what it can tell is its own, and seals as they are (`Adopt`) the folder removals that are (`records.RebuildOwn`). Entries on `replica.AnyWriter`'s list, this machine's tombstones of such registers included, are sealed as they are and marked adopted; a removed add never is (a tag or link removed unsealed may still show on other machines) |
| `OnChange(fn)` | adds a listener, told which collections changed, here or from another machine (none after `Reset`: everything); it must not wait or write |
| `Reset(why)` | empties the feed and starts a new copy; see below |
| `ResetEpoch(epoch, why)` | `Reset(why)`, only if the copy is still `epoch`; says whether it did |
| `OnBeforeReset(fn)` | adds a hook told why the feed is about to be emptied (`func(why feed.ResetReason)`), while writes wait: it reads what to carry |
| `OnReset(fn)` | adds a hook told why the feed was emptied (`func(why feed.ResetReason)`), while readers wait: it writes back what it carries |

Who wrote an entry is its stamp's machine (`Stamp.Node`). The feed seals every entry with its
writer's key and checks every seal it takes in (protocol.md, "Seals on the shared feed"), so a
record only one machine may write can trust the stamp: read it through `MembersBy` or
`ListStamped(...).Proven`, never from an unsealed entry. A merge rule that ranks by writer
(`replica.RankBy`) must look at `Entry.Seal != nil` too: every machine has to rank a write the same,
and a sealed entry is one every machine checked.

Pick the shape per field, not per record. A project's name and colour are two registers
(`project`, `<id>/name` and `<id>/colour`), so renaming on one machine and recolouring on another both
survive. Its folders are a set (`project`, `<id>/folders`, elements `<machine>:<path>`), so two
machines adding a folder each keep both.

## Leaving and joining

A machine that joins a workspace keeps its feed, and it merges into the workspace's: any machine may
be the one that joins, so its state is wanted. Joining is not a reset, and every batch is taken in
as it comes, whatever tombstones either side has collected: two machines that both collected some
just merge, and last writer wins settles the rest. There is no gate on "the sender doesn't have my
copy yet": two such machines would each wait for the other's push for ever.

A value deleted in a workspace doesn't come back after its tombstone is dropped, for three reasons:

- a machine's feed starts empty when it leaves the workspace or is removed from it (below);
- a copy from before a machine left is refused with `410` (`feed.ErrRetired`), and the machine that
  gets it starts its feed empty;
- members hold every tombstone back while any of them hasn't confirmed it (`Collect`).

The one case left is a machine removed while out of reach that then joins a different workspace
with its old feed. It still lists its old members, and the code join refuses it ("run agentctl
machines leave first"), so the feed doesn't check for it.

A machine's feed starts empty when the machine itself leaves a workspace:
`node.Manager.ResetFeed(why, detail)` calls `Reset(why)`, and every `OnReset` hook gets the reason:

| reason | when |
|---|---|
| `feed.ResetLeft` | `Leave`: this machine left the workspace |
| `feed.ResetRemoved` | another machine removed this one (`POST /node/v1/leave` with `"why": "removed"`) |
| `feed.ResetStale` | a push answered `410`: a member forgot this copy (this machine was removed while out of reach, and came back) |

A hook that wants to keep this machine's own records (state only this machine wrote) may carry them
into the new copy after `ResetLeft` or `ResetRemoved`, never after `ResetStale`: a stale copy may hold
values the workspace deleted since.

`Reset(why)` runs in this order:

1. every `OnBeforeReset` hook, while writes to the feed wait (a write here, or a batch from another
   machine). It reads (`Get`, `List`, `Members`) the feed exactly as it is emptied, and keeps what it
   will carry. It must not change the feed: a write, a batch, `Collect` or `Forget` from it returns
   `feed.ErrInResetHook`.
2. the feed is emptied, with readers waiting too.
3. writes go on again; every `OnReset` hook runs, readers still waiting, and writes back what it
   carries (`Put`, `Add`). It must not read the feed: `Get`, `List` and `Members` from it return
   `feed.ErrInResetHook` (they would wait for themselves). Its writes don't tell `OnChange`, so a
   listener that reads doesn't wait on the readers held here.
4. readers go on: none ever sees the feed empty between steps 2 and 3. `OnChange` is told once with
   no collections, which covers the hooks' writes. It is told even when emptying failed.

One `Reset` runs at a time: two at once (two members answer `410` together, or `Leave` races a
`410`) take turns. Lock order: the reset lock, then the write lock, then the reader gate; writes and
reads never take the reset lock.

Neither hook may call `Reset` (`feed.ErrInResetHook`). The checks only refuse calls made from the
goroutine running `Reset`; other goroutines wait as usual.

A `410` resets the feed with `ResetEpoch`, for the copy the refused batch was from: a second `410`
for that copy, after the feed already started over, changes nothing, so writes made since stay.

A `410` from any one member resets this machine's whole feed. The other members then send it their
copies again, but its writes not yet delivered to any machine are lost. A later change can ask each
member, in the hello, whether it retired this copy, and act only when all of them have.

Code that adds another way for this machine to leave (the membership work) calls `ResetFeed` from
that path too, with one of these reasons. Another machine leaving is different: that is
`Feed.Forget(name)` (through `node`'s `forget`), which stops it holding tombstones back and refuses
its old copy if it ever sends it again.

What else is on the feed goes with the reset, except what an `OnBeforeReset` hook keeps and its
`OnReset` partner writes back. The records keep this machine's own part that way after a leave or a
removal, never after a stale copy (see "The records" below).

## What to keep in mind

- A machine out of reach writes on: its changes merge when it comes back. Code reading the feed must
  expect a value to change under it at any time (`OnChange`).
- Last writer wins by HLC, not by wall clock: with clocks more than a few seconds apart, the machine
  whose clock is ahead wins a near tie. The doctor warns over 30 seconds.
- A tombstone is kept until every machine has confirmed it and for 30 days, so a delete costs a row
  for that long. Don't use a register per event; the feed is for state.
- The feed is the same on every machine. State that belongs to one machine (its boards, its ports,
  its secrets) stays out of it.

## The records

`services/records` keeps the deck's shared records on the feed. The services that use them keep their
own types: the project book gets a `repository.ProjectRepository`, the links and the map keep their
domain books (`links.Book`, `agentmap.Positions`), whose saves go to the feed. `Watch` listens to
`OnChange` and reloads what changed (the books tell their screen topics, the project list rebuilds
the project index), so a change made on another machine redraws the screens here.

| collection | key | shape | rule |
|---|---|---|---|
| `project` | `<id>/name`, `/tool`, `/account` | string | register per field |
| `project` | `<id>/hat` | `{"shape", "color"}` or null | register |
| `project` | `<id>/made` | Unix milliseconds | register; the list's order |
| `project` | `<id>/folders` | set of `<machine>:<folder>` | add wins |
| `project` | `<id>/tags` | set of tags | add wins |
| `project` | `alias/<old id>` | the id it became | register |
| `link` | `pairs` | set of `<id>@<machine> <id>@<machine>`, the smaller first | add wins |
| `map` | `spot/<id>@<machine>` | `{"x", "y", "hand", "laid", "project"}` | register per tile, ranked (below) |
| `setting` | `onAway` | `"ask"` or `"nothing"` | register |
| `setting` | `startOn` | a machine's name: where new agents of a project start | register |
| `setting` | `startByTag/<tag>` | a machine's name: where agents of projects with the tag start | register, one per tag |

Which placement rules a machine trusts is never on the feed: it is in `placement-trust.json` in its data
folder (each rule's stamp and the hash of its value when this machine wrote or confirmed it), since a
rule from another machine, sealed and proven as it is, moves starts here only with this machine's own
consent. A machine leaving
the workspace removes no rule from the feed; a rule naming a machine this machine doesn't know never
matches here, and only a person removes a rule, naming it as shown (`agentctl machines start-on --drop
<rule>`).

- **Map tiles rank before they are timed.** A spot placed by hand (`hand`) or laid out by Tidy up
  (`laid`), and a removed one, rank 2 (only the agent's own machine removes a spot: `save` and Tidy
  up leave other machines' agents' spots, and a renamed machine removes its old name's); a spot the map placed by itself ranks 1 when the agent's own
  machine wrote it, 0 when another machine did (or an earlier build brought it in from that
  machine's `positions.json`). The higher rank wins, then the later write (`replica.RankBy`,
  `records.spotRank`). So a placement the map made by itself never replaces one you made, from any
  machine and whenever it was made, and a drag anywhere replaces any tile. The rank comes from the
  write alone, so every machine ranks it the same and the copies still end up the same. Where the map
  opens (zoom and centre) is each machine's own, in `map-view.json`; an earlier build kept it on the
  feed as `view`, which a start takes as this machine's when it has none and removes.
- **Copies merged under other rules.** Copies merged under different rules can each keep another
  winner, both confirmed, and never send it again. Three things undo that: `feeddb.Merge` gives a
  register that beats an incoming one, and isn't the same, a new Seq, so the sender gets it again;
  `feed.New` on a file kept under older `replica.Rules` resets every machine's Acked and Received
  (each side sends its whole copy again, once); and the link calls `Feed.Resend` when a machine's
  hello shows another version (a restart on the same version doesn't). A map an earlier build
  damaged (another machine's later placements over hand spots, everywhere) is put back from
  `positions.json` once (`RestoreHand`, `handRepaired`).
- **Projects.** A project is there while its name is. Its folders are kept with the machine they
  are on: the list here shows this machine's as `folders` and the others' as `elsewhere`, and an
  edit here changes only this machine's. A folder belongs to one project on its machine. Two
  machines can make a project with the same name while apart: `Settle` makes them one, the same
  way on every machine (the one made first stays, then the lower id; the other's id becomes an
  alias whose folders and tags count as the project's, and an agent set to it is in the project).
- **What another machine wrote.** Agents start in a project's folders, so a folder counts only when
  the machine it is on added it (`Feed.MembersBy`: the `Node` of the add's stamp): another machine
  can't give this one a folder. This machine's own count only while each is a full path to a folder
  on this computer. At most 20 folders of each machine and 20 valid tags count (two machines adding
  tags at once can add up to more); the rest stays on the feed, unseen, so an edit never fails on
  what someone else added. The stamp is proven: every entry is sealed by the machine that wrote it,
  and one that doesn't check is left out.
- **The machine's name** is in every folder, link and tile. It is kept in `machine.json` in the data
  folder from the first start with a feed, so a host name that changes by itself (the network
  renaming `studio` to `studio-2`) doesn't leave them on a machine that is gone. `machineName` in
  `config.json` renames it on purpose: at the next start, before anything else writes, `Rename`
  moves this machine's own records to the new name in one `Do` (each folder it added as
  `<old>:<folder>` is added again as `<new>:<folder>` and the old one removed; links and tiles of
  `<id>@<old>` become `<id>@<new>`), and only then is the new name kept. `machine.json` says the
  rename began before the move (`renaming`, with the names it moves from in `from`), so if the move
  worked but the new name wasn't kept, the next start moves from all of them, whatever name it asks
  for. If the move fails, the next start tries again. Once it worked, only the new name is kept: an
  old name may be another machine's later, and a later rename mustn't take its records. Records other machines added under the old name stay as they are. The other
  machines see the move as soon as the feed reaches them; until they know the machine by its new
  name, its links and tiles wait on the feed, as for any machine not met yet.
- **Agent ids.** A machine shows its own agents as `k3f9a2` and another machine's as `k3f9a2@s`,
  a tag that depends on the machines it knows. The feed keeps `k3f9a2@<machine name>`, the same
  everywhere (`IDs`). A link or a tile of an agent on a machine this one doesn't know yet stays on
  the feed and shows once it does.
- **Ranks** stay on each agent, written by its machine and sent with the agent index, not here.
- **Migration.** On the first start with a feed, `projects.json`, `links.json`, `positions.json` and
  `config.json`'s `onAway` come onto it (`Migrate`), adding only what isn't there: a project with
  the name of one already there joins it (its id becomes an alias). `feed-import.json` in the data
  folder says it was done; the files are left as they were, as a backup, and are no longer written.
  A file that can't be read stops the import, and the next start tries again. Without
  `positions.json`, the older `map-views.json` comes in. A tile the map placed by itself (an import
  tried again after the map placed the agents) gives way to the file's. A project kept without an id
  gets one from its name, the same on every try and every machine. A broken `projects.json` is set
  aside, named in the log and in `feed-import.json` (`setAside`); to bring it in, fix it, put it back
  and remove `feed-import.json`.
- **Across a reset** for leaving or being removed (`ResetLeft`, `ResetRemoved`): the projects with a
  folder on this machine, with those folders, name, tool, account, hat, tags and aliases, and the
  links and spots between this machine's own agents are read from the feed before it is emptied
  (`Watch.keep`, an `OnBeforeReset` hook) and written back once it is (`Watch.putBack`, `OnReset`),
  as they were: the same ids and the same place in the list. A project edit that read the feed
  before the reset and writes during it would be undone by what is put back, so `Projects.Edit`
  notices a reset begun or ended since its read and does the edit again on the list as it is then,
  for the projects it changed only. In a workspace joined later, a project with the name of one there joins
  it. Other machines' folders, links and tiles of other machines' agents and workspace
  settings stay with the workspace left. Nothing is carried across a stale copy (`ResetStale`: a
  `410`): it may hold what the others deleted since; the
  workspace's records come back from them instead.
- **Where the feed isn't.** A demo deck, or one whose `feed.db` can't be opened before the records
  ever went onto it, keeps these in its own files as before. Once they went onto it
  (`feed-import.json` is there), a `feed.db` that can't be opened doesn't send the deck back to the
  old files: it shows them as they were and refuses every change to projects, links and the map,
  with `feedProblem` in `GET /admin/v1/system` and a warning in `agentctl doctor`. The same goes for
  a version from before the feed run on the same data folder: it reads and writes the old files,
  which the feed no longer reads, so its changes don't show once the newer version runs again.
