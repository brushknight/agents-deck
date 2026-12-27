//go:build !windows

package codex

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// scratchState makes a Codex state database in WAL mode under a scratch
// CODEX_HOME, holding the given thread ids, and closes it: as Codex leaves
// it when no Codex process has it open: no -wal or -shm file.
func scratchState(t *testing.T, ids ...string) (bin, db string) {
	t.Helper()
	bin = sqlite3()
	if bin == "" {
		t.Skip("no sqlite3")
	}
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	db = filepath.Join(home, "state_5.sqlite")
	sql := "pragma journal_mode=wal; create table threads (id text primary key, rollout_path text, cwd text, " +
		"title text, name text, git_branch text, model text, updated_at_ms integer, archived integer);"
	for _, id := range ids {
		sql += insertThread(id)
	}
	if out, err := exec.Command(bin, db, sql).CombinedOutput(); err != nil {
		t.Fatalf("make %s: %v %s", db, err, out)
	}
	// Some sqlite3 builds (macOS's) keep an empty -wal and the -shm after the
	// last close; Codex's own SQLite removes them, as on a clean shutdown.
	for _, f := range []string{db + "-wal", db + "-shm"} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
	return bin, db
}

func insertThread(id string) string {
	return fmt.Sprintf("insert into threads values ('%s', '/work/rollout-%s.jsonl', '/work/app', '', '', 'main', 'gpt-test', %d, 0);",
		id, id, time.Now().UnixMilli())
}

func ids(ts []Thread) string {
	var s []string
	for _, t := range ts {
		s = append(s, t.ID)
	}
	return strings.Join(s, ",")
}

// With no -wal file, a plain read-only open fails with exit status 14
// (SQLITE_CANTOPEN), which once emptied the board. RecentThreads reads the
// database anyway, and leaves no -wal or -shm behind.
func TestRecentThreadsWithoutAWalFile(t *testing.T) {
	bin, db := scratchState(t, "thread-one")
	err := exec.Command(bin, "-readonly", "-json", db, "select id from threads").Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 14 { // some SQLite builds open it fine
		t.Logf("a plain read-only open: %v (exit status 14 on macOS)", err)
	}
	ts, err := RecentThreads(time.Hour)
	if err != nil || ids(ts) != "thread-one" {
		t.Fatalf("RecentThreads: %q %v", ids(ts), err)
	}
	for _, f := range []string{db + "-wal", db + "-shm"} {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("the read made %s", f)
		}
	}
}

// While a writer has the database open, its newest rows may sit in the -wal
// file only. RecentThreads reads them the usual way then, not from the main
// file alone.
func TestRecentThreadsWhileCodexWrites(t *testing.T) {
	bin, db := scratchState(t, "thread-one")
	w := exec.Command(bin, db)
	in, err := w.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); w.Wait() })
	if _, err := io.WriteString(in, "pragma wal_autocheckpoint=0;\n"+insertThread("thread-two")+"\n"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		ts, err := RecentThreads(time.Hour)
		if err == nil && strings.Contains(ids(ts), "thread-two") {
			if ids(ts) != "thread-one,thread-two" && ids(ts) != "thread-two,thread-one" {
				t.Fatalf("threads %q", ids(ts))
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the writer's row never showed: %q %v", ids(ts), err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A writer that opens the database during an immutable read makes a -wal
// file, or changes the main file: that answer may be from before the write,
// so the read is done again the usual way. The stand-in sqlite3 does the
// writer's part on the immutable read and answers differently per open.
func TestReadThreadsAgainWhenAWriterOpensMidRead(t *testing.T) {
	for name, write := range map[string]string{
		"a -wal appears":   `: > "$3-wal"`,
		"the file changes": `printf more >> "$3"`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			db := filepath.Join(dir, "state_5.sqlite")
			if err := os.WriteFile(db, []byte("db"), 0o600); err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(dir, "sqlite3")
			script := "#!/bin/sh\ncase \"$3\" in\n" +
				"file:*immutable=1*) db=$(printf %s \"$3\" | sed -e 's|^file://||' -e 's|?.*||'); set -- x x \"$db\"; " + write + "; echo '[{\"id\":\"stale\"}]' ;;\n" +
				"*) echo '[{\"id\":\"fresh\"}]' ;;\nesac\n"
			if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			ts, err := readThreads(bin, db, time.Now().Add(-time.Hour))
			if err != nil || ids(ts) != "fresh" {
				t.Fatalf("threads %q %v, want fresh", ids(ts), err)
			}
		})
	}
}

// With a -wal file there, the database is read the usual way.
func TestReadThreadsWithAWalFile(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "state_5.sqlite")
	for _, f := range []string{db, db + "-wal"} {
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(dir, "sqlite3")
	script := "#!/bin/sh\ncase \"$3\" in\nfile:*) echo '[{\"id\":\"immutable\"}]' ;;\n*) echo '[{\"id\":\"usual\"}]' ;;\nesac\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	ts, err := readThreads(bin, db, time.Now().Add(-time.Hour))
	if err != nil || ids(ts) != "usual" {
		t.Fatalf("threads %q %v, want usual", ids(ts), err)
	}
}

// The immutable URI keeps the path whole, odd characters included.
func TestImmutableURI(t *testing.T) {
	got := immutable("/data/Codex Home/state_5.sqlite")
	if got != "file:///data/Codex%20Home/state_5.sqlite?mode=ro&immutable=1" {
		t.Fatalf("immutable: %s", got)
	}
}
