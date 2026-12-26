package workspace

import (
	"errors"
	"testing"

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
