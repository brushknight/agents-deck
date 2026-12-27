package repository

import (
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
)

// FeedRepository keeps the workspace's shared feed (services/feed): its
// entries, numbered in the order they changed here, and what this machine
// knows of each other machine's copy. One per workspace, in one file.
//
// The adapter is feeddb.DB (SQLite).
type FeedRepository interface {
	// Epoch names this copy of the feed: random, made when the file was
	// made, kept with it. A machine whose file was lost starts a new one,
	// and the others send it everything again.
	Epoch() string
	// Seq is the number of the last change kept (0: none). It only grows,
	// tombstones collected or not.
	Seq() (int64, error)
	// Latest is the latest timestamp of any entry kept (zero: none).
	Latest() (clock.Timestamp, error)
	// Register is the register entry at (collection, key), live or a
	// tombstone.
	Register(collection, key string) (replica.Entry, bool, error)
	// Registers is every register entry of a collection, tombstones
	// included, by key.
	Registers(collection string) ([]replica.Entry, error)
	// Adds is every add of one set, deleted ones included, oldest first.
	Adds(collection, key string) ([]replica.Entry, error)
	// Merge takes entries in, each merged with the one kept under its ID
	// (replica.Merge), in one transaction: each one that changed gets the
	// next Seq. With from (entries from another machine), what this machine
	// has of that machine's feed is set (Received) in the same
	// transaction, and a register kept here that wins over the one from
	// there, and isn't the same, gets the next Seq too: that machine holds
	// another value, so it is sent this one again. It returns how many
	// changed or were set to go again.
	Merge(entries []replica.Entry, from *FeedSource) (changed int, err error)
	// Since is the entries changed after seq after, in the order they
	// changed, at most limit, with the Seq of each; upto is the Seq of the
	// last change kept when they are the whole rest, else of the last one.
	Since(after int64, limit int) (entries []replica.Entry, seqs []int64, upto int64, err error)
	// Received is what this machine has of another machine's feed: its
	// epoch and the Seq there it has everything up to ("", 0: nothing).
	Received(peer string) (epoch string, seq int64, err error)
	// Acked is, for each other machine, the Seq of this feed it confirmed
	// it has everything up to.
	Acked() (map[string]int64, error)
	// SetAcked records what peer confirmed.
	SetAcked(peer string, seq int64) error
	// Collect drops the tombstones for which drop returns true, among
	// those with a Seq up to seen (every member has them). It returns how
	// many went.
	Collect(seen int64, drop func(e replica.Entry) bool) (int, error)
	// Forget drops what is known of a machine that left: its Received and
	// Acked. The epoch of its copy this machine had is kept as retired: a
	// batch from it is never taken in again (Retired).
	Forget(peer string) error
	// Retired says whether epoch is the copy of a machine that was
	// forgotten.
	Retired(epoch string) (bool, error)
	// NewEpoch names this copy anew, keeping its entries, and sets every
	// other machine's Acked to 0: they are all sent everything again. For
	// a file that went back in time (restored, or its last commits lost),
	// whose numbers the others may have confirmed already.
	NewEpoch() error
	// Rules is the merge rules (replica.Rules) this file was last opened
	// with (0: from before they were kept); SetRules keeps them.
	Rules() (int, error)
	SetRules(n int) error
	// Resend sets every other machine's Acked to 0 and what this machine
	// has of each one's copy (Received) to nothing in that copy: each is
	// sent everything again and sends everything again. Epochs are kept.
	Resend() error
	// Own is the entries whose write (Wrote) or add's removal (Removed)
	// was made on this machine in node's name: the only ones it seals.
	Own(node string) ([]OwnEntry, error)
	// Legacy is the entries that name node, unsealed, kept from before
	// entries had an origin: maybe written here, maybe forged in node's
	// name by another machine. The live ones, the tombstones of
	// registers, and the adds node removed itself; an add another
	// machine removed isn't one, nor an add of an element node has added
	// again since, sealed.
	Legacy(node string) ([]replica.Entry, error)
	// Reseal keeps the seals of entries already kept (same identity,
	// stamp and removal), each with the next Seq, so they go out again.
	// It returns how many it changed.
	Reseal(entries []replica.Entry) (int, error)
	// Adopt is Reseal for entries kept with no origin (Legacy), marked
	// adopted: Own has them as Adopted, apart from what it made.
	Adopt(entries []replica.Entry) (int, error)
	// Refetch sets what this machine has of each other machine's copy
	// (Received) to nothing in that copy: each sends everything again.
	// Acked and epochs are kept.
	Refetch() error
	// Reset drops every entry and everything known of other machines,
	// names the copy anew, and keeps the entries given (merged as written
	// here), in one transaction: this machine starts with a feed that
	// holds only those, and a stop part way leaves the copy as it was.
	Reset(keep []replica.Entry) error
	// Close closes the file.
	Close() error
}

// OwnEntry is an entry with what of it this machine made (Own).
type OwnEntry struct {
	Entry   replica.Entry
	Wrote   bool // its stamp's write
	Adopted bool // its stamp's write, kept from before origins and adopted (Adopt): not made here for sure
	Removed bool // an add's removal
}

// FeedSource is where a batch came from: the machine, the epoch of its
// feed, and the Seq there the batch brings this machine up to.
type FeedSource struct {
	Peer  string
	Epoch string
	Seq   int64
}
