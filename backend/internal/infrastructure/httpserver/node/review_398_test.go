package node

import (
	"context"
	"net"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// The window after the re-check: applyRemovals checks the removal is still
// current, then tells garage (a network call, up to tellTimeout), then
// forgets it. A fresh record for garage that comes in by a path that
// doesn't take m.removing (ServeMembers from attic, or ServeIntroduce,
// which also issues garage's token) during the tell is dropped by the
// forget (dropMember, forgetIntros) all the same.
func TestReview398FreshRecordDuringTellIsDropped(t *testing.T) {
	member, attic, joiner := testManager(t, "studio"), testManager(t, "attic"), testManager(t, "garage")
	linkAs(t, member, attic, access.Admin)
	linkAs(t, member, joiner, access.Admin) // still linked with the old garage
	removal, err := attic.removal("garage", pki.Fingerprint(joiner.CA.Cert.Raw))
	if err != nil {
		t.Fatal(err)
	}
	if ch, err := member.takeMember(removal); !ch || err != nil {
		t.Fatalf("removal not taken: %v %v", ch, err)
	}
	fresh, err := attic.record("garage", string(joiner.CA.PEM), nil, true)
	if err != nil {
		t.Fatal(err)
	}
	// garage's address: accepts and holds the connection; on the first
	// accept (the tell, after the re-check) the fresh record comes in, as
	// attic's member push would, then the connection closes.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for first := true; ; first = false {
			c, err := l.Accept()
			if err != nil {
				return
			}
			if first {
				if ch, err := member.takeMember(fresh); !ch || err != nil {
					t.Errorf("fresh record not taken: %v %v", ch, err)
				}
				if r, ok := member.listed("garage"); !ok || r.Removed {
					t.Errorf("setup: the fresh record isn't the current one: %v %+v", ok, r)
				}
			}
			c.Close()
		}
	}()
	if err := member.SetAddress("garage", l.Addr().String()); err != nil {
		t.Fatal(err)
	}
	// linkAs's placeholder certificate ("x") makes Client fail, and the
	// tell would return before it dials: no certificate, so it dials.
	x, _ := member.Get("garage")
	x.Cert = ""
	if err := member.put(x); err != nil {
		t.Fatal(err)
	}
	member.applyRemovals(context.Background())
	if _, ok := member.Get("garage"); !ok {
		t.Error("studio forgot garage, though its fresh record (same CA) came in before the forget")
	}
	if r, ok := member.listed("garage"); !ok || r.Removed {
		t.Errorf("the fresh record that came in during the tell was dropped by the forget (listed %v, %+v)", ok, r)
	}
}
