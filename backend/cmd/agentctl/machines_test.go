package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

// Decks seen on the LAN are listed under the machines, as decks to invite:
// name, the start of the CA fingerprint (as a join code carries it), where.
func TestPrintSeen(t *testing.T) {
	var b bytes.Buffer
	printSeen(&b, nil)
	if b.Len() != 0 {
		t.Fatalf("printed %q with nothing seen", b.String())
	}
	printSeen(&b, []node.SeenDeck{{Name: "renderer", CA: "sha256:3D:1F:9A:0C:55:E2:B7:A1:00:11", Addresses: []string{"192.0.2.7:7341"}, At: time.Now()}})
	out := b.String()
	for _, want := range []string{"seen on this network, not in this workspace", "renderer", "3D1F9A0C55E2B7A1", "192.0.2.7:7341"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}
