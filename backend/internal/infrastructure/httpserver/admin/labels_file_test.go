package admin

import (
	"os"
	"testing"
)

// A device-names.json holding null is no names, not a panic.
func TestLabelsFromANullFile(t *testing.T) {
	r := newRig(t)
	if err := os.WriteFile(r.a.labelsPath(), []byte("null\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := r.a.Labels(); got == nil || len(got) != 0 {
		t.Fatalf("labels %v", got)
	}
	if err := r.a.setLabel("t4s3-panel-01", "Kitchen panel"); err != nil {
		t.Fatal(err)
	}
	if got := r.a.Labels(); got["t4s3-panel-01"] != "Kitchen panel" {
		t.Fatalf("labels %v", got)
	}
}
