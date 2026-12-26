package workspace

import (
	"errors"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
)

func rec(name, fp, by string, wall int64) Member {
	return Member{Name: name, CAFingerprint: fp, CA: "pem", AddedBy: by,
		Added: clock.Timestamp{Wall: wall, Node: by}, Sig: []byte{1}}
}

func TestMergeAddsAndKeepsTheLaterRecord(t *testing.T) {
	list := map[string]Member{}
	if ch, err := Merge(list, rec("attic", "aa", "studio", 10), ""); !ch || err != nil {
		t.Fatalf("new member: %v %v", ch, err)
	}
	if ch, _ := Merge(list, rec("attic", "aa", "garage", 5), ""); ch {
		t.Fatal("an older record replaced a newer one")
	}
	if ch, _ := Merge(list, rec("attic", "aa", "garage", 20), ""); !ch || list["attic"].AddedBy != "garage" {
		t.Fatal("a later record didn't replace the older one")
	}
	if ch, _ := Merge(list, list["attic"], ""); ch {
		t.Fatal("the same record changed the list")
	}
}

func TestMergeOtherCA(t *testing.T) {
	list := map[string]Member{}
	_, _ = Merge(list, rec("attic", "aa", "studio", 10), "aa")
	// Linked here with CA aa: no record can name another one.
	if _, err := Merge(list, rec("attic", "bb", "garage", 20), "aa"); !errors.Is(err, ErrOtherCA) {
		t.Fatalf("pinned: %v", err)
	}
	// Not linked: an older record with another CA loses, a later one wins.
	if _, err := Merge(list, rec("attic", "bb", "garage", 5), ""); !errors.Is(err, ErrOtherCA) {
		t.Fatalf("older, other CA: %v", err)
	}
	if ch, err := Merge(list, rec("attic", "bb", "garage", 20), ""); !ch || err != nil {
		t.Fatalf("later, other CA: %v %v", ch, err)
	}
}

func TestMergeRefusesIncompleteAndFull(t *testing.T) {
	list := map[string]Member{}
	bad := rec("attic", "aa", "studio", 10)
	bad.Sig = nil
	if _, err := Merge(list, bad, ""); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("unsigned: %v", err)
	}
	for i := range MaxMembers {
		list[string(rune('a'+i%26))+string(rune('a'+i/26))] = rec("x", "aa", "s", 1)
	}
	if _, err := Merge(list, rec("attic", "aa", "studio", 10), ""); !errors.Is(err, ErrFull) {
		t.Fatalf("full: %v", err)
	}
}

func TestDigestFollowsTheRecords(t *testing.T) {
	a := map[string]Member{"attic": rec("attic", "aa", "studio", 10), "studio": rec("studio", "ss", "studio", 1)}
	b := map[string]Member{"studio": rec("studio", "ss", "studio", 1), "attic": rec("attic", "aa", "studio", 10)}
	if Digest(a) != Digest(b) {
		t.Fatal("same records, different digests")
	}
	b["attic"] = rec("attic", "aa", "studio", 11)
	if Digest(a) == Digest(b) {
		t.Fatal("different records, same digest")
	}
}

func TestTheMembersOwnRecordWins(t *testing.T) {
	list := map[string]Member{}
	_, _ = Merge(list, rec("attic", "aa", "attic", 5), "")
	if ch, _ := Merge(list, rec("attic", "aa", "studio", 50), ""); ch {
		t.Fatal("a later record by another machine replaced the member's own")
	}
	list = map[string]Member{}
	_, _ = Merge(list, rec("attic", "aa", "studio", 50), "")
	if ch, _ := Merge(list, rec("attic", "aa", "attic", 5), ""); !ch || !list["attic"].Self() {
		t.Fatal("the member's own record didn't replace another machine's")
	}
}

func TestTooNewAndEvict(t *testing.T) {
	now := time.UnixMilli(1_000_000_000)
	if TooNew(rec("attic", "aa", "attic", now.Add(time.Minute).UnixMilli()), now) {
		t.Fatal("a minute ahead refused")
	}
	if !TooNew(rec("attic", "aa", "attic", now.Add(time.Hour).UnixMilli()), now) {
		t.Fatal("an hour ahead taken")
	}
	list := map[string]Member{"a": rec("a", "aa", "x", 1), "b": rec("b", "bb", "x", 2), "c": rec("c", "cc", "x", 3)}
	if !Evict(list, func(n string) bool { return n == "a" }) || len(list) != 2 || list["b"].Name != "" {
		t.Fatalf("evicted the wrong one: %v", list)
	}
	if Evict(map[string]Member{"a": rec("a", "aa", "x", 1)}, func(string) bool { return true }) {
		t.Fatal("evicted a kept record")
	}
}
