# The shared feed

The shared feed holds the state that any machine of a workspace may change, and keeps it the same on
every machine. The wire format and the security are in [protocol.md](../protocol.md#machines-multi-node)
("The shared feed"); this page is for code that puts state on it.

## Where it lives

| layer | package | what |
|---|---|---|
| domain | `domain/clock` | the HLC that stamps every entry |
| domain | `domain/replica` | an entry, the merge rules, the limits, when a tombstone may go |
| application | `ports/repository` (`FeedRepository`) | what the feed needs from storage |
| application | `services/feed` | the API below, and the exchange between machines |
| application | `services/records` | the records on it: projects, links, the map, workspace settings |
| infrastructure | `feeddb` | the SQLite file, `feed.db` in the data folder |
| infrastructure | `httpserver/node` (`feed.go`) | `POST /node/v1/feed` over the link, collection of tombstones |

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
| `Do(ops...)` | several of the changes above (`PutOp`, `DeleteOp`, `AddOp`, `RemoveOp`) in one transaction, each stamped after the one before |
| `OnChange(fn)` | adds a listener, told which collections changed, here or from another machine (none after `Reset`: everything); it must not wait or write |
| `Reset()` | empties the feed and starts a new copy; see below |
| `OnReset(fn)` | adds a hook: `fn` reads before a reset, the function it returns writes after it |

Pick the shape per field, not per record. A project's name and colour are two registers
(`project`, `<id>/name` and `<id>/colour`), so renaming on one machine and recolouring on another both
survive. Its folders are a set (`project`, `<id>/folders`, elements `<machine>:<path>`), so two
machines adding a folder each keep both.

## Leaving and joining

A machine's feed starts empty when the machine itself leaves a workspace:
`node.Manager.ResetFeed(why)` calls `Reset`. Today `Leave`, being told "removed" over
`POST /node/v1/leave`, and a push answered `410` (removed while out of reach) call it. Code that adds
another way for this machine to leave (the membership work) calls `ResetFeed` from that path too.
Another machine leaving is different: that is `Feed.Forget(name)` (through `node`'s `forget`), which
stops it holding tombstones back and refuses its old copy if it ever sends it again.

What else is on the feed goes with the reset, except what a hook added with `OnReset` puts back:
it reads the feed before the reset and writes after it. The records keep this machine's own part
that way (see "The records" below).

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
| `map` | `spot/<id>@<machine>` | `{"x", "y", "hand", "project"}` | register per tile |
| `map` | `view` | `{"zoom", "center"}` | register |
| `setting` | `onAway` | `"ask"` or `"nothing"` | register |

- **Projects.** A project is there while its name is. Its folders are kept with the machine they
  are on: the list here shows this machine's as `folders` and the others' as `elsewhere`, and an
  edit here changes only this machine's. A folder belongs to one project on its machine. Two
  machines can make a project with the same name while apart: `Settle` makes them one, the same
  way on every machine (the one made first stays, then the lower id; the other's id becomes an
  alias whose folders and tags count as the project's, and an agent set to it is in the project).
- **Agent ids.** A machine shows its own agents as `k3f9a2` and another machine's as `k3f9a2@s`,
  a tag that depends on the machines it knows. The feed keeps `k3f9a2@<machine name>`, the same
  everywhere (`IDs`). A link or a tile of an agent on a machine this one doesn't know yet stays on
  the feed and shows once it does.
- **Ranks** stay on each agent, written by its machine and sent with the agent index, not here.
- **Migration.** On the first start with a feed, `projects.json`, `links.json`, `positions.json` and
  `config.json`'s `onAway` come onto it (`Migrate`), adding only what isn't there: a project with
  the name of one already there joins it (its id becomes an alias). `feed-import.json` in the data
  folder says it was done; the files are left as they were, as a backup, and are no longer written.
  A file that can't be read stops the import, and the next start tries again.
- **Across a reset** (joining, leaving, removed): the projects with a folder on this machine, with
  those folders, name, tool, account, hat and tags, and the links and spots between this machine's
  own agents are read before and written again after (`Watch` hooks `OnReset`). In a workspace
  joined, a project with the name of one there joins it. Other machines' folders, links and tiles
  of other machines' agents, the view and workspace settings stay with the workspace left.
- **Where the feed isn't.** A demo deck, or one whose `feed.db` can't be opened, keeps these in its
  own files as before.
