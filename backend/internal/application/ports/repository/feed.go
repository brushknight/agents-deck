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
	// transaction; with from.CheckStale, entries that are replica.Stale
	// against the horizon of collected tombstones are skipped (counted in
	// from.Skipped). It returns how many changed.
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
	// those with a Seq up to seen (every member has them), and moves the
	// horizon (the latest removal collected, and the Seq it had here) past
	// them. It returns how many went.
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
	// Reset drops every entry and everything known of other machines, and
	// names the copy anew: this machine starts with an empty feed.
	Reset() error
	// HorizonSeq is the Seq the newest collected tombstone had here (0:
	// none collected). A machine that has this copy up to it has every
	// collected tombstone.
	HorizonSeq() (int64, error)
	// Orphaned says whether this copy was shared with machines once: it
	// knows of other machines' copies (peers), or of retired ones.
	Orphaned() (bool, error)
	// Close closes the file.
	Close() error
}

// FeedSource is where a batch came from: the machine, the epoch of its
// feed, and the Seq there the batch brings this machine up to.
type FeedSource struct {
	Peer  string
	Epoch string
	Seq   int64
	// CheckStale has Merge skip stale entries: the sender may not have
	// every tombstone collected here.
	CheckStale bool
	// Skipped is set by Merge: how many entries were stale.
	Skipped int
}
