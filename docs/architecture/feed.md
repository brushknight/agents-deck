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
| `OnChange(fn)` | told which collections changed, here or from another machine (none after `Reset`: everything) |
| `Reset(why)` | empties the feed and starts a new copy; see below |
| `ResetEpoch(epoch, why)` | `Reset(why)`, only if the copy is still `epoch`; says whether it did |
| `OnBeforeReset(fn)` | adds a hook told why the feed is about to be emptied (`func(why feed.ResetReason)`), while writes wait: it reads what to carry |
| `OnReset(fn)` | adds a hook told why the feed was emptied (`func(why feed.ResetReason)`), while readers wait: it writes back what it carries |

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
machines leave first", in the membership PR, #353), so this branch doesn't check for it.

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

## What to keep in mind

- A machine out of reach writes on: its changes merge when it comes back. Code reading the feed must
  expect a value to change under it at any time (`OnChange`).
- Last writer wins by HLC, not by wall clock: with clocks more than a few seconds apart, the machine
  whose clock is ahead wins a near tie. The doctor warns over 30 seconds.
- A tombstone is kept until every machine has confirmed it and for 30 days, so a delete costs a row
  for that long. Don't use a register per event; the feed is for state.
- The feed is the same on every machine. State that belongs to one machine (its boards, its ports,
  its secrets) stays out of it.
