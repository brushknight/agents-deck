package feeddb_test

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/feeddb"
)

// A feed made by a newer version of the deck is refused, said in words,
// and left as it is: an older build never writes into a layout it can't
// read, so going back to the newer one loses nothing.
func TestOpenRefusesANewerLayout(t *testing.T) {
	path := filepath.Join(t.TempDir(), feeddb.File)
	db, err := feeddb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	must(t, db.Close())
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`UPDATE meta SET v = '999' WHERE k = 'schema'`); err != nil {
		t.Fatal(err)
	}
	var epoch string
	if err := raw.QueryRow(`SELECT v FROM meta WHERE k = 'epoch'`).Scan(&epoch); err != nil {
		t.Fatal(err)
	}
	must(t, raw.Close())
	before, _ := os.ReadFile(path)
	if _, err := feeddb.Open(path); err == nil || !strings.Contains(err.Error(), "newer version") {
		t.Fatalf("open: %v", err)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Error("the newer feed was written to")
	}
	raw, _ = sql.Open("sqlite", path)
	defer raw.Close()
	var v, e string
	_ = raw.QueryRow(`SELECT v FROM meta WHERE k = 'schema'`).Scan(&v)
	_ = raw.QueryRow(`SELECT v FROM meta WHERE k = 'epoch'`).Scan(&e)
	if v != "999" || e != epoch {
		t.Errorf("layout %s, epoch %s (was %s)", v, e, epoch)
	}
}

// A damaged feed file (not a database at all) is refused and kept as it
// is, never replaced by an empty feed: what it holds may still be saved by
// hand, and the other machines' copies stay the ones to fetch from.
func TestOpenRefusesADamagedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), feeddb.File)
	junk := bytes.Repeat([]byte("not a database, made up for the test "), 200)
	if err := os.WriteFile(path, junk, 0o600); err != nil {
		t.Fatal(err)
	}
	if db, err := feeddb.Open(path); err == nil {
		db.Close()
		t.Fatal("a damaged file opened")
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(after, junk) {
		t.Error("the damaged file was written over")
	}
}
