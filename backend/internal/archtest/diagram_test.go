package archtest

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// The checked-in docs/architecture/layers.md is what the code gives, byte
// for byte, as the API parity test holds protocol.md to the routes.
func TestDiagramUpToDate(t *testing.T) {
	path, want, err := DiagramFile("../..")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run: %s", err, DiagramCommand)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s is out of date with the code (or was edited by hand); run: %s", DiagramPath, DiagramCommand)
	}
}

// The diagram stays readable: few enough boxes, and every group in the
// table still holds a package, so the table does not rot.
func TestDiagramGroups(t *testing.T) {
	pkgs, err := load("../..")
	if err != nil {
		t.Fatal(err)
	}
	boxes := map[string]bool{}
	for _, p := range pkgs {
		if withinAny(p.path, skipped) {
			continue
		}
		boxes[groupOf(p.path)] = true
	}
	if len(boxes) > 60 {
		t.Errorf("the diagram has %d boxes; put packages into groups in diagram.go (at most 60)", len(boxes))
	}
	for _, g := range groups {
		if !boxes[g.name] {
			t.Errorf("group %q in diagram.go holds no package: remove it or fix its folders", g.name)
		}
	}
}

// The layer view's dotted arrows come from the rules themselves.
func TestDiagramAllowed(t *testing.T) {
	tests := []struct {
		from, to string
		want     bool
	}{
		{viewApp, viewDomain, true},
		{viewDomain, viewApp, false},
		{viewApp, viewAdapters, false},
		{viewAdapters, viewApp, true},
		{viewAdapters, viewTransports, false},
		{viewTransports, viewTransports, false}, // another transport
		{viewTransports, viewAdapters, true},
		{viewAdapters, viewRoot, false},
		{viewRoot, viewTransports, true},
	}
	for _, tt := range tests {
		if got := allowed(tt.from, tt.to); got != tt.want {
			t.Errorf("allowed(%s, %s) = %v, want %v", tt.from, tt.to, got, tt.want)
		}
	}
}

// A package outside the groups gets a box named after its folder, and the
// page says where to regenerate it from.
func TestDiagramFallbackBox(t *testing.T) {
	if g := groupOf("internal/infrastructure/newthing/sub"); g != "infrastructure/newthing" {
		t.Errorf("groupOf = %q", g)
	}
	if g := groupOf("cmd/newtool"); g != "cmd/newtool" {
		t.Errorf("groupOf = %q", g)
	}
	out, err := Diagram("../..")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), DiagramCommand) {
		t.Error("the page does not say how to regenerate it")
	}
}
