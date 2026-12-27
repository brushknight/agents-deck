package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Leave on a machine linked with no other, with an introduction under way:
// the introduction is cancelled, nothing else, and the answer names it.
func TestLeaveOnItsOwnCancelsTheIntroductions(t *testing.T) {
	d := newDeck(t, "studio")
	intros := `{"issued":[],"pending":[{"name":"loft","ca":"","addresses":["192.0.2.8:7341"],"token":"t0","expires":"` +
		time.Now().Add(time.Hour).UTC().Format(time.RFC3339) + `","by":"attic"}]}`
	if err := os.WriteFile(filepath.Join(filepath.Dir(d.s.Node.Path), "introductions.json"), []byte(intros), 0o600); err != nil {
		t.Fatal(err)
	}
	if j, _ := d.s.Node.Introductions(); len(j) != 1 {
		t.Fatalf("the introduction isn't under way: %v", j)
	}
	h := d.s.UnixHandler(nil)
	w := post(t, h, "/local/machines/leave", ``)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"cancelled":["loft"],"left":null}` {
		t.Fatalf("leave: %d %s", w.Code, w.Body)
	}
	if j, e := d.s.Node.Introductions(); len(j)+len(e) != 0 {
		t.Fatalf("still under way: %v %v", j, e)
	}
}
