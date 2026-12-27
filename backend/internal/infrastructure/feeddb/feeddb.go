// Package feeddb keeps the workspace's shared feed (services/feed) in a
// SQLite file, feed.db in the data folder, through modernc.org/sqlite: pure
// Go, so the deck still builds with CGO_ENABLED=0 for every platform.
//
// SQLite and not JSON files (decided 26 Dec): every change to the feed is
// a read, a merge and a write that must land together with the number it
// gets and, for a batch from another machine, with what this machine now
// has of that machine's copy. A transaction gives that; and the feed only
// grows with the workspace, so a whole-file rewrite per change would not
// stay cheap.
//
// Tables:
//
//	meta(k, v)       epoch, seq (the last change's number), schema, sealed
//	entries(...)     one row per entry (replica.Entry) with its seals (JSON),
//	                 seq indexed
//	peers(name, ...) per other machine: what it confirmed (acked), and what
//	                 this machine has of its copy (recv_epoch, recv_seq)
//	retired(epoch)   copies of machines that were forgotten: never taken in again
//
// Writes are synchronous=FULL (and F_FULLFSYNC on macOS): a commit is on
// disk when it returns, so a crash never takes back a change another
// machine was already told about. A file that went back in time anyway (a
// backup put back) is found by the other machines' answers and gets a new
// epoch (services/feed).
package feeddb

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	_ "modernc.org/sqlite" // the database/sql driver "sqlite"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
)

// File is the feed's file name in the data folder.
const File = "feed.db"

// schema is the layout's version, kept in meta. A file with a newer one is
// refused rather than half read.
const schema = 1

// DB is the feed's file. It implements repository.FeedRepository.
type DB struct {
	db *sql.DB

	mu    sync.Mutex
	epoch string
}

var _ repository.FeedRepository = (*DB)(nil)

const create = `
CREATE TABLE IF NOT EXISTS meta (k TEXT PRIMARY KEY, v TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS entries (
	kind        TEXT    NOT NULL,
	coll        TEXT    NOT NULL,
	key         TEXT    NOT NULL,
	elem        TEXT    NOT NULL DEFAULT '',
	tag_wall    INTEGER NOT NULL DEFAULT 0,  -- an add's tag (its stamp); 0 for registers
	tag_logical INTEGER NOT NULL DEFAULT 0,
	tag_node    TEXT    NOT NULL DEFAULT '',
	wall        INTEGER NOT NULL,
	logical     INTEGER NOT NULL,
	node        TEXT    NOT NULL,
	value       TEXT,
	deleted     INTEGER NOT NULL DEFAULT 0,
	rm_wall     INTEGER NOT NULL DEFAULT 0,
	rm_logical  INTEGER NOT NULL DEFAULT 0,
	rm_node     TEXT    NOT NULL DEFAULT '',
	seq         INTEGER NOT NULL,
	seal        TEXT,
	rm_seal     TEXT,
	local       INTEGER NOT NULL DEFAULT 0, -- the write was made here (Merge without a source)
	rm_local    INTEGER NOT NULL DEFAULT 0, -- the removal of an add was made here
	adopted     INTEGER NOT NULL DEFAULT 0, -- kept from before origins, sealed here as anyone's to write (Adopt)
	PRIMARY KEY (kind, coll, key, elem, tag_wall, tag_logical, tag_node)
);
CREATE INDEX IF NOT EXISTS entries_seq ON entries (seq);
CREATE TABLE IF NOT EXISTS peers (
	name       TEXT PRIMARY KEY,
	acked      INTEGER NOT NULL DEFAULT 0,
	recv_epoch TEXT    NOT NULL DEFAULT '',
	recv_seq   INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS retired (epoch TEXT PRIMARY KEY);
`

// Open opens the feed at path, making it (0600, a new epoch) when there is
// none.
func Open(path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// Made by hand first so it is 0600: SQLite gives its journal files the
	// database file's mode.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	dsn := "file:" + uriPath(path) +
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=fullfsync(1)&_pragma=checkpoint_fullfsync(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // one writer, and no "database is locked" between this process's own calls
	d := &DB{db: db}
	if err := d.init(); err != nil {
		db.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return d, nil
}

// uriPath is path as the path of a file: URI: percent-escaped, so a "?",
// "#" or "%" in a folder name stays part of the path (SQLite decodes it).
func uriPath(path string) string {
	return (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath()
}

func (d *DB) init() error {
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(create); err != nil {
		return err
	}
	v, ok, err := getMeta(tx, "schema")
	if err != nil {
		return err
	}
	if ok {
		if n, _ := strconv.Atoi(v); n > schema {
			return fmt.Errorf("made by a newer version of the deck (layout %s, this one reads %d)", v, schema)
		}
	}
	epoch, ok, err := getMeta(tx, "epoch")
	if err != nil {
		return err
	}
	if !ok {
		epoch = newEpoch()
		for k, v := range map[string]string{"epoch": epoch, "seq": "0", "schema": strconv.Itoa(schema)} {
			if err := setMeta(tx, k, v); err != nil {
				return err
			}
		}
	}
	d.epoch = epoch
	if err := sealColumns(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// sealColumns adds the seal and origin columns to a file made before
// entries were sealed, and drops the seals an older build may have left
// stale.
//
// local and rm_local say a row's write (or an add's removal) was made on
// this machine: only those are ever sealed with this machine's key
// (feed.UseSeals). Rows from before the columns have neither, whatever
// machine their stamp names: an entry another machine forged in this
// machine's name before the upgrade stays unsealed.
//
// An older build reads and writes this file as it is (the layout version
// stays 1): it doesn't know the seal columns, so an entry it changes keeps
// the seal of the version it replaced, which no longer fits. Every change
// gets the next seq, and this build keeps in meta "sealed" the last seq it
// wrote: a row past it was changed by an older build since, and its seals
// go. The machine that wrote it seals it again (feed.UseSeals), and the
// others send their sealed copies again (Resend).
func sealColumns(tx *sql.Tx) error {
	for _, c := range []struct{ name, def string }{
		{"seal", "TEXT"}, {"rm_seal", "TEXT"},
		{"local", "INTEGER NOT NULL DEFAULT 0"}, {"rm_local", "INTEGER NOT NULL DEFAULT 0"},
		{"adopted", "INTEGER NOT NULL DEFAULT 0"},
	} {
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM pragma_table_info('entries') WHERE name = ?`, c.name).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err := tx.Exec(`ALTER TABLE entries ADD COLUMN ` + c.name + ` ` + c.def); err != nil {
				return err
			}
		}
	}
	seq, err := seqOf(tx)
	if err != nil {
		return err
	}
	sealed, ok, err := getMeta(tx, "sealed")
	if err != nil {
		return err
	}
	if ok {
		upto, _ := strconv.ParseInt(sealed, 10, 64)
		if seq > upto {
			// An older build doesn't keep the origin either: a row it
			// changed may hold another machine's write.
			if _, err := tx.Exec(`UPDATE entries SET local = 0, rm_local = 0, adopted = 0 WHERE seq > ?`, upto); err != nil {
				return err
			}
			r, err := tx.Exec(`UPDATE entries SET seal = NULL, rm_seal = NULL WHERE seq > ? AND (seal IS NOT NULL OR rm_seal IS NOT NULL)`, upto)
			if err != nil {
				return err
			}
			if n, _ := r.RowsAffected(); n > 0 {
				if _, err := tx.Exec(`UPDATE peers SET acked = 0, recv_seq = 0`); err != nil {
					return err
				}
			}
		}
	}
	return setMeta(tx, "sealed", strconv.FormatInt(seq, 10))
}

type querier interface {
	QueryRow(query string, args ...any) *sql.Row
	Exec(query string, args ...any) (sql.Result, error)
}

func getMeta(q querier, k string) (string, bool, error) {
	var v string
	err := q.QueryRow(`SELECT v FROM meta WHERE k = ?`, k).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return v, err == nil, err
}

func setMeta(q querier, k, v string) error {
	_, err := q.Exec(`INSERT INTO meta (k, v) VALUES (?, ?) ON CONFLICT (k) DO UPDATE SET v = excluded.v`, k, v)
	return err
}

func seqOf(q querier) (int64, error) { return metaInt(q, "seq") }

func metaInt(q querier, k string) (int64, error) {
	v, _, err := getMeta(q, k)
	if err != nil {
		return 0, err
	}
	n, _ := strconv.ParseInt(v, 10, 64)
	return n, nil
}

// Close closes the file.
func (d *DB) Close() error { return d.db.Close() }

// Epoch names this copy.
func (d *DB) Epoch() string { d.mu.Lock(); defer d.mu.Unlock(); return d.epoch }

func newEpoch() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// NewEpoch names this copy anew and starts every other machine over.
func (d *DB) NewEpoch() error {
	return d.renew(`UPDATE peers SET acked = 0`)
}

// Reset drops every entry and everything known of other machines, names
// the copy anew and keeps the entries given (as written here), in one
// transaction. The change numbers go on from where they were.
func (d *DB) Reset(keep []replica.Entry) error {
	return d.renew(`DELETE FROM entries; DELETE FROM peers; DELETE FROM retired`, keep)
}

// renew runs stmt, merges keep (as written here) and sets a new epoch, in
// one transaction.
func (d *DB) renew(stmt string, keep ...[]replica.Entry) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(stmt); err != nil {
		return err
	}
	for _, es := range keep {
		if _, err := mergeTx(tx, es, nil); err != nil {
			return err
		}
	}
	epoch := newEpoch()
	if err := setMeta(tx, "epoch", epoch); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	d.epoch = epoch
	return nil
}

// Seq is the last change's number.
func (d *DB) Seq() (int64, error) { return seqOf(d.db) }

// Latest is the latest timestamp of any entry, stamp or removal.
func (d *DB) Latest() (clock.Timestamp, error) {
	var best clock.Timestamp
	for _, q := range []string{
		`SELECT wall, logical, node FROM entries ORDER BY wall DESC, logical DESC, node DESC LIMIT 1`,
		`SELECT rm_wall, rm_logical, rm_node FROM entries ORDER BY rm_wall DESC, rm_logical DESC, rm_node DESC LIMIT 1`,
	} {
		var t clock.Timestamp
		err := d.db.QueryRow(q).Scan(&t.Wall, &t.Logical, &t.Node)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return clock.Timestamp{}, err
		}
		if best.Before(t) {
			best = t
		}
	}
	return best, nil
}

const columns = `kind, coll, key, elem, wall, logical, node, value, deleted, rm_wall, rm_logical, rm_node, seq, seal, rm_seal, local, rm_local, adopted`

// origin is where a row's write and removal were made (local, rm_local),
// and whether this machine adopted a write kept from before origins
// (adopted: not made here for sure, so never counted as its own).
type origin struct{ wrote, removed, adopted bool }

type scanner interface{ Scan(dest ...any) error }

func scan(r scanner) (replica.Entry, int64, error) {
	e, seq, _, err := scanOrigin(r)
	return e, seq, err
}

func scanOrigin(r scanner) (replica.Entry, int64, origin, error) {
	var e replica.Entry
	var value, seal, rmSeal sql.NullString
	var seq int64
	var o origin
	err := r.Scan(&e.Kind, &e.Collection, &e.Key, &e.Elem, &e.Stamp.Wall, &e.Stamp.Logical, &e.Stamp.Node,
		&value, &e.Deleted, &e.Removed.Wall, &e.Removed.Logical, &e.Removed.Node, &seq, &seal, &rmSeal, &o.wrote, &o.removed, &o.adopted)
	if value.Valid {
		e.Value = []byte(value.String)
	}
	e.Seal, e.RmSeal = unsealCol(seal), unsealCol(rmSeal)
	return e, seq, o, err
}

// sealCol is a seal as kept in its column (JSON; NULL: none).
func sealCol(s *replica.Seal) any {
	if s == nil {
		return nil
	}
	b, _ := json.Marshal(s)
	return string(b)
}

// unsealCol reads a seal column back; one that doesn't parse is none.
func unsealCol(v sql.NullString) *replica.Seal {
	if !v.Valid {
		return nil
	}
	var s replica.Seal
	if json.Unmarshal([]byte(v.String), &s) != nil {
		return nil
	}
	return &s
}

func (d *DB) list(query string, args ...any) ([]replica.Entry, error) {
	rows, err := d.db.Query(`SELECT `+columns+` FROM entries `+query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []replica.Entry
	for rows.Next() {
		e, _, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Register is the register at (collection, key).
func (d *DB) Register(collection, key string) (replica.Entry, bool, error) {
	e, _, err := scan(d.db.QueryRow(`SELECT `+columns+` FROM entries WHERE kind = ? AND coll = ? AND key = ? AND elem = '' AND tag_wall = 0 AND tag_logical = 0 AND tag_node = ''`,
		replica.Register, collection, key))
	if errors.Is(err, sql.ErrNoRows) {
		return replica.Entry{}, false, nil
	}
	return e, err == nil, err
}

// Registers is every register of a collection, by key.
func (d *DB) Registers(collection string) ([]replica.Entry, error) {
	return d.list(`WHERE kind = ? AND coll = ? ORDER BY key`, replica.Register, collection)
}

// Adds is every add of one set, oldest first.
func (d *DB) Adds(collection, key string) ([]replica.Entry, error) {
	return d.list(`WHERE kind = ? AND coll = ? AND key = ? ORDER BY tag_wall, tag_logical, tag_node`, replica.SetAdd, collection, key)
}

// Merge takes entries in, in one transaction.
func (d *DB) Merge(entries []replica.Entry, from *repository.FeedSource) (int, error) {
	tx, err := d.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	changed, err := mergeTx(tx, entries, from)
	if err != nil {
		return 0, err
	}
	return changed, tx.Commit()
}

// mergeTx is Merge within tx, not committed.
func mergeTx(tx *sql.Tx, entries []replica.Entry, from *repository.FeedSource) (int, error) {
	seq, err := seqOf(tx)
	if err != nil {
		return 0, err
	}
	changed := 0
	for _, in := range entries {
		id := in.ID()
		t := id.Tag
		have, _, was, err := scanOrigin(tx.QueryRow(`SELECT `+columns+` FROM entries WHERE kind = ? AND coll = ? AND key = ? AND elem = ? AND tag_wall = ? AND tag_logical = ? AND tag_node = ?`,
			id.Kind, id.Collection, id.Key, id.Elem, t.Wall, t.Logical, t.Node))
		var prev *replica.Entry
		switch {
		case err == nil:
			prev = &have
		case !errors.Is(err, sql.ErrNoRows):
			return 0, err
		}
		out, ok := replica.Merge(prev, in)
		if !ok {
			// The sender holds another value than the one kept here, which
			// wins: send it this one again (and the others, at once). A
			// copy merged under older rules (replica.Rules) may hold a
			// winner it would otherwise never hear of again.
			if from != nil && prev != nil && in.Kind == replica.Register && !sameRegister(*prev, in) {
				seq++
				changed++
				if _, err := tx.Exec(`UPDATE entries SET seq = ? WHERE kind = ? AND coll = ? AND key = ? AND elem = ? AND tag_wall = ? AND tag_logical = ? AND tag_node = ?`,
					seq, id.Kind, id.Collection, id.Key, id.Elem, t.Wall, t.Logical, t.Node); err != nil {
					return 0, err
				}
			}
			continue
		}
		seq++
		changed++
		o := originOf(prev, was, out, from == nil)
		var value any
		if len(out.Value) > 0 {
			value = string(out.Value)
		}
		_, err = tx.Exec(`INSERT INTO entries (kind, coll, key, elem, tag_wall, tag_logical, tag_node, wall, logical, node, value, deleted, rm_wall, rm_logical, rm_node, seq, seal, rm_seal, local, rm_local, adopted)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (kind, coll, key, elem, tag_wall, tag_logical, tag_node) DO UPDATE SET
				wall = excluded.wall, logical = excluded.logical, node = excluded.node, value = excluded.value,
				deleted = excluded.deleted, rm_wall = excluded.rm_wall, rm_logical = excluded.rm_logical,
				rm_node = excluded.rm_node, seq = excluded.seq, seal = excluded.seal, rm_seal = excluded.rm_seal,
				local = excluded.local, rm_local = excluded.rm_local, adopted = excluded.adopted`,
			id.Kind, id.Collection, id.Key, id.Elem, t.Wall, t.Logical, t.Node,
			out.Stamp.Wall, out.Stamp.Logical, out.Stamp.Node, value, out.Deleted,
			out.Removed.Wall, out.Removed.Logical, out.Removed.Node, seq, sealCol(out.Seal), sealCol(out.RmSeal), o.wrote, o.removed, o.adopted)
		if err != nil {
			return 0, err
		}
	}
	if changed > 0 {
		for _, k := range []string{"seq", "sealed"} { // sealed: sealColumns
			if err := setMeta(tx, k, strconv.FormatInt(seq, 10)); err != nil {
				return 0, err
			}
		}
	}
	if from != nil {
		_, err := tx.Exec(`INSERT INTO peers (name, recv_epoch, recv_seq) VALUES (?, ?, ?)
			ON CONFLICT (name) DO UPDATE SET recv_epoch = excluded.recv_epoch, recv_seq = excluded.recv_seq`,
			from.Peer, from.Epoch, from.Seq)
		if err != nil {
			return 0, err
		}
	}
	return changed, nil
}

// originOf is where the row's write and removal were made once out is
// kept: a write (or a removal) that changed with this merge was made here
// when here is true (no source), elsewhere otherwise; one that didn't
// change keeps its origin.
func originOf(prev *replica.Entry, was origin, out replica.Entry, here bool) origin {
	if prev == nil {
		return origin{wrote: here, removed: here && out.Deleted && out.Kind == replica.SetAdd}
	}
	o := was
	if out.Stamp != prev.Stamp {
		o.wrote, o.adopted = here, false
	}
	if out.Removed != prev.Removed {
		o.removed = here
	}
	return o
}

// sameRegister: two writes of one register are the same write, both
// sealed or both not (a copy without the seal gets the sealed one again).
func sameRegister(a, b replica.Entry) bool {
	return a.Stamp == b.Stamp && a.Deleted == b.Deleted && string(a.Value) == string(b.Value) &&
		(a.Seal != nil) == (b.Seal != nil)
}

// Own is the rows whose write, or removal, was made here in node's name,
// and those adopted in its name (Adopt).
func (d *DB) Own(node string) ([]repository.OwnEntry, error) {
	rows, err := d.db.Query(`SELECT `+columns+` FROM entries WHERE ((local = 1 OR adopted = 1) AND node = ?) OR (rm_local = 1 AND rm_node = ?) ORDER BY seq`, node, node)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []repository.OwnEntry
	for rows.Next() {
		e, _, o, err := scanOrigin(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, repository.OwnEntry{Entry: e, Wrote: o.wrote && e.Stamp.Node == node,
			Adopted: o.adopted && !o.wrote && e.Stamp.Node == node, Removed: o.removed && e.Removed.Node == node})
	}
	return out, rows.Err()
}

// Legacy is the rows that name node and were kept before rows had an
// origin (neither made here nor known to come from elsewhere), unsealed:
// the live ones, the tombstones of registers, and the adds node removed
// itself (removals kept in node's name, which the other machines drop
// unsealed). An add another machine removed is left out. An add whose
// element node has added again since, sealed, is left out too: it was
// written again already.
func (d *DB) Legacy(node string) ([]replica.Entry, error) {
	return d.list(`WHERE node = ? AND local = 0 AND adopted = 0 AND seal IS NULL
		AND (deleted = 0 OR kind = 'register' OR (kind = 'add' AND rm_node = node AND rm_seal IS NULL))
		AND NOT (kind = 'add' AND EXISTS (SELECT 1 FROM entries o WHERE o.kind = 'add' AND o.coll = entries.coll
			AND o.key = entries.key AND o.elem = entries.elem AND o.node = entries.node AND o.seal IS NOT NULL AND o.deleted = 0))
		ORDER BY seq`, node)
}

// Reseal keeps new seals on rows, each the next seq: the row with the
// entry's identity, stamp and removal gets its Seal and RmSeal.
func (d *DB) Reseal(es []replica.Entry) (int, error) { return d.reseal(es, false) }

// Adopt is Reseal for rows kept with no origin, marked adopted (not
// local: this machine didn't make them for sure). They are sealed again
// after a CA change, like those made here.
func (d *DB) Adopt(es []replica.Entry) (int, error) { return d.reseal(es, true) }

func (d *DB) reseal(es []replica.Entry, adopt bool) (int, error) {
	tx, err := d.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	seq, err := seqOf(tx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range es {
		id, t := e.ID(), e.ID().Tag
		seq++
		// Adopting takes only a row kept with no origin and no seal (nor a
		// removal's seal): never one made here, adopted already, or sealed
		// by another machine.
		only := ""
		if adopt {
			only = ` AND seal IS NULL AND local = 0 AND adopted = 0 AND (deleted = 0 OR kind <> 'add' OR rm_seal IS NULL)`
		}
		r, err := tx.Exec(`UPDATE entries SET seal = ?, rm_seal = ?, seq = ?, adopted = (adopted OR ?) WHERE kind = ? AND coll = ? AND key = ? AND elem = ? AND tag_wall = ? AND tag_logical = ? AND tag_node = ?
			AND wall = ? AND logical = ? AND node = ? AND rm_wall = ? AND rm_logical = ? AND rm_node = ?`+only,
			sealCol(e.Seal), sealCol(e.RmSeal), seq, adopt, id.Kind, id.Collection, id.Key, id.Elem, t.Wall, t.Logical, t.Node,
			e.Stamp.Wall, e.Stamp.Logical, e.Stamp.Node, e.Removed.Wall, e.Removed.Logical, e.Removed.Node)
		if err != nil {
			return 0, err
		}
		if k, _ := r.RowsAffected(); k == 0 {
			seq--
			continue
		}
		n++
	}
	if n > 0 {
		for _, k := range []string{"seq", "sealed"} {
			if err := setMeta(tx, k, strconv.FormatInt(seq, 10)); err != nil {
				return 0, err
			}
		}
	}
	return n, tx.Commit()
}

// Refetch: every other machine sends everything again.
func (d *DB) Refetch() error {
	_, err := d.db.Exec(`UPDATE peers SET recv_seq = 0`)
	return err
}

// Rules is the merge rules this file was last opened with (0: none kept).
func (d *DB) Rules() (int, error) {
	v, ok, err := getMeta(d.db, "rules")
	if err != nil || !ok {
		return 0, err
	}
	n, _ := strconv.Atoi(v)
	return n, nil
}

// SetRules keeps the merge rules this file is opened with.
func (d *DB) SetRules(n int) error { return setMeta(d.db, "rules", strconv.Itoa(n)) }

// Resend: every machine is sent everything again, and sends everything
// again (what this machine has of its copy goes to nothing, its epoch
// kept).
func (d *DB) Resend() error {
	_, err := d.db.Exec(`UPDATE peers SET acked = 0, recv_seq = 0`)
	return err
}

// Since is the entries changed after seq after, in order, at most limit.
// One transaction, so upto never claims a change the entries miss.
func (d *DB) Since(after int64, limit int) ([]replica.Entry, []int64, int64, error) {
	tx, err := d.db.Begin()
	if err != nil {
		return nil, nil, after, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT `+columns+` FROM entries WHERE seq > ? ORDER BY seq LIMIT ?`, after, limit)
	if err != nil {
		return nil, nil, after, err
	}
	var out []replica.Entry
	var seqs []int64
	upto := after
	for rows.Next() {
		e, seq, err := scan(rows)
		if err != nil {
			rows.Close()
			return nil, nil, after, err
		}
		out = append(out, e)
		seqs = append(seqs, seq)
		upto = seq
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, nil, after, err
	}
	if len(out) < limit {
		// The whole rest: up to the last change, even when the last
		// numbers were tombstones collected since.
		if upto, err = seqOf(tx); err != nil {
			return nil, nil, after, err
		}
	}
	return out, seqs, upto, nil
}

// Received is what this machine has of peer's copy.
func (d *DB) Received(peer string) (string, int64, error) {
	var epoch string
	var seq int64
	err := d.db.QueryRow(`SELECT recv_epoch, recv_seq FROM peers WHERE name = ?`, peer).Scan(&epoch, &seq)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, nil
	}
	return epoch, seq, err
}

// Acked is what each other machine confirmed.
func (d *DB) Acked() (map[string]int64, error) {
	rows, err := d.db.Query(`SELECT name, acked FROM peers`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var name string
		var seq int64
		if err := rows.Scan(&name, &seq); err != nil {
			return nil, err
		}
		out[name] = seq
	}
	return out, rows.Err()
}

// SetAcked records what peer confirmed.
func (d *DB) SetAcked(peer string, seq int64) error {
	_, err := d.db.Exec(`INSERT INTO peers (name, acked) VALUES (?, ?) ON CONFLICT (name) DO UPDATE SET acked = excluded.acked`, peer, seq)
	return err
}

// Collect drops the tombstones up to seen that drop says may go.
func (d *DB) Collect(seen int64, drop func(e replica.Entry) bool) (int, error) {
	tx, err := d.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT rowid, `+columns+` FROM entries WHERE deleted = 1 AND seq <= ?`, seen)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var rowid int64
		var e replica.Entry
		var value, seal, rmSeal sql.NullString
		var seq int64
		var o origin
		if err := rows.Scan(&rowid, &e.Kind, &e.Collection, &e.Key, &e.Elem, &e.Stamp.Wall, &e.Stamp.Logical, &e.Stamp.Node,
			&value, &e.Deleted, &e.Removed.Wall, &e.Removed.Logical, &e.Removed.Node, &seq, &seal, &rmSeal, &o.wrote, &o.removed, &o.adopted); err != nil {
			rows.Close()
			return 0, err
		}
		if drop(e) {
			ids = append(ids, rowid)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	for _, id := range ids {
		if _, err := tx.Exec(`DELETE FROM entries WHERE rowid = ?`, id); err != nil {
			return 0, err
		}
	}
	return len(ids), tx.Commit()
}

// Forget drops what is known of peer.
// The epoch of its copy is retired.
func (d *DB) Forget(peer string) error {
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT OR IGNORE INTO retired (epoch) SELECT recv_epoch FROM peers WHERE name = ? AND recv_epoch != ''`, peer); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM peers WHERE name = ?`, peer); err != nil {
		return err
	}
	return tx.Commit()
}

// Retired says whether epoch belongs to a machine that was forgotten.
func (d *DB) Retired(epoch string) (bool, error) {
	var n int
	err := d.db.QueryRow(`SELECT count(*) FROM retired WHERE epoch = ?`, epoch).Scan(&n)
	return n > 0, err
}
