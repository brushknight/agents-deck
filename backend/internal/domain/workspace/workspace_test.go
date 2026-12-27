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
	// Not linked: a record with another CA is refused too, older or later,
	// even the member's own: a record never changes a name's CA.
	for _, in := range []Member{rec("attic", "bb", "garage", 5), rec("attic", "bb", "garage", 20), rec("attic", "bb", "attic", 30)} {
		if ch, err := Merge(list, in, ""); ch || !errors.Is(err, ErrOtherCA) {
			t.Fatalf("other CA, written by %s at %v: %v %v", in.AddedBy, in.Added, ch, err)
		}
	}
	if list["attic"].CAFingerprint != "aa" {
		t.Fatalf("the CA changed: %v", list["attic"])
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

func removal(name, fp, by string, wall int64) Member {
	return Member{Name: name, CAFingerprint: fp, Removed: true, AddedBy: by,
		Added: clock.Timestamp{Wall: wall, Node: by}, Sig: []byte{1}}
}

// A removal wins over older records, pinned or not; an older copy can't
// bring the machine back, nor can its own record, newer or not; a newer
// record by another machine (a fresh join) can.
func TestRemovalWins(t *testing.T) {
	list := map[string]Member{}
	_, _ = Merge(list, rec("garage", "gg", "attic", 10), "gg")
	if ch, err := Merge(list, removal("garage", "gg", "studio", 20), "gg"); !ch || err != nil {
		t.Fatalf("removal: %v %v", ch, err)
	}
	if ch, _ := Merge(list, rec("garage", "gg", "attic", 15), ""); ch {
		t.Fatal("an older copy brought a removed machine back")
	}
	if ch, _ := Merge(list, rec("garage", "gg", "garage", 30), ""); ch {
		t.Fatal("a removed machine's own record undid its removal")
	}
	if ch, _ := Merge(list, removal("garage", "gg", "attic", 5), ""); ch {
		t.Fatal("an older removal replaced a newer one")
	}
	if len(Live(list)) != 0 || len(Sorted(list)) != 1 {
		t.Fatalf("live %v, all %v", Live(list), Sorted(list))
	}
	again := rec("garage", "g2", "attic", 40)
	again.Fresh = true
	if ch, err := Merge(list, again, ""); !ch || err != nil || list["garage"].Removed {
		t.Fatalf("a fresh join: %v %v", ch, err)
	}
	// A newer removal wins over a member's own record too.
	_, _ = Merge(list, rec("garage", "g2", "garage", 41), "")
	if ch, _ := Merge(list, removal("garage", "g2", "studio", 50), "g2"); !ch {
		t.Fatal("a newer removal lost to the member's own record")
	}
}

func TestRemovalCheckedAndPruned(t *testing.T) {
	bad := removal("garage", "gg", "studio", 10)
	bad.CA = "pem"
	if Check(bad) == nil {
		t.Fatal("a removal with a CA certificate passed")
	}
	list := map[string]Member{}
	for i := range MaxRemoved + 3 {
		_, _ = Merge(list, removal(string(rune('a'+i%26))+string(rune('a'+i/26)), "ff", "studio", int64(100+i)), "")
	}
	if len(list) != MaxRemoved {
		t.Fatalf("%d removals kept, want %d", len(list), MaxRemoved)
	}
	if _, ok := list["aa"]; ok {
		t.Fatal("the oldest removal wasn't the one to go")
	}
	_, _ = Merge(list, rec("studio", "ss", "studio", 1), "")
	if !Prune(list, clock.Timestamp{Wall: 1000}) || len(list) != 1 {
		t.Fatalf("pruned to %v", Sorted(list))
	}
	if _, err := Merge(map[string]Member{}, removal("garage", "gg", "studio", 10), ""); err != nil {
		t.Fatal(err)
	}
}

// A record written after the removal by a machine that saw it (its clock
// is past the removal) doesn't undo it, unless it comes from a fresh join
// with a code. A removal older than every kept one, with the list of
// removals full, is the one dropped.
func TestOnlyAFreshJoinUndoesARemoval(t *testing.T) {
	list := map[string]Member{}
	_, _ = Merge(list, removal("garage", "gg", "attic", 20), "")
	late := rec("garage", "gg", "studio", 30) // studio introduces garage after its token join finished
	if ch, _ := Merge(list, late, ""); ch || !list["garage"].Removed {
		t.Fatal("a later record from a token join undid the removal")
	}
	fresh := late
	fresh.Fresh = true
	if ch, _ := Merge(list, fresh, ""); !ch || list["garage"].Removed {
		t.Fatal("a fresh join with a code didn't undo the removal")
	}
	old := rec("garage", "gg", "studio", 10)
	old.Fresh = true
	list2 := map[string]Member{"garage": removal("garage", "gg", "attic", 20)}
	if ch, _ := Merge(list2, old, ""); ch {
		t.Fatal("a fresh join from before the removal undid it")
	}

	full := map[string]Member{}
	for i := range MaxRemoved {
		_, _ = Merge(full, removal(string(rune('a'+i%26))+string(rune('a'+i/26)), "ff", "studio", int64(100+i)), "")
	}
	if ch, _ := Merge(full, removal("garage", "gg", "studio", 50), ""); ch {
		t.Fatal("a removal older than every kept one evicted a newer one")
	}
	if _, ok := full["aa"]; !ok || len(full) != MaxRemoved {
		t.Fatalf("kept %d, oldest still there: %v", len(full), ok)
	}
}

// garage, removed at 100 by studio, joins again with a code from attic at
// 200 (a fresh record, which undoes the removal). Its own record, written
// with its clock behind (50), doesn't replace the fresh one, on any member
// whichever comes first, so a member that was away and still sends the
// removal at 100 can't remove garage again.
func TestStaleRemovalCantBeatAFreshJoinThroughASkewedOwnRecord(t *testing.T) {
	r1 := removal("garage", "gg", "studio", 100)
	fresh := rec("garage", "gg", "attic", 200)
	fresh.Fresh = true
	own := rec("garage", "gg", "garage", 50)

	list := map[string]Member{}
	_, _ = Merge(list, r1, "")
	if ch, _ := Merge(list, fresh, ""); !ch {
		t.Fatal("fresh join didn't undo the removal")
	}
	if ch, _ := Merge(list, own, ""); ch {
		t.Fatal("an own record dated before the fresh join replaced it")
	}
	if ch, _ := Merge(list, r1, ""); ch {
		t.Errorf("the stale removal (100) removed garage again after its fresh join (200): %+v", list["garage"])
	}

	// The other order (the own record first) ends the same.
	other := map[string]Member{}
	_, _ = Merge(other, own, "")
	if ch, _ := Merge(other, fresh, ""); !ch || other["garage"].AddedBy != "attic" {
		t.Fatalf("the newer fresh record didn't replace the older own one: %+v", other["garage"])
	}
	if Digest(list) != Digest(other) {
		t.Fatal("the two orders ended with different lists")
	}
	// An own record newer than the fresh one still wins, as before.
	newer := rec("garage", "gg", "garage", 300)
	if ch, _ := Merge(list, newer, ""); !ch || list["garage"].AddedBy != "garage" {
		t.Fatal("a newer own record didn't replace the fresh one")
	}
	if ch, _ := Merge(list, fresh, ""); ch {
		t.Fatal("the older fresh record replaced the newer own one")
	}
}
