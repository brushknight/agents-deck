package pets

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"testing"
)

// A level setting outside the limits is not used, and the log says so once
// per change of config.json, not on every read.
func TestOutOfRangeLevelIsLoggedOnce(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	flags := log.Flags()
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(os.Stderr); log.SetFlags(flags) })

	cfg := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(cfg, []byte(`{"pets":{"firstLevel":300}}`), 0o600)
	get := Settings(cfg)
	for range 3 {
		if c := get(); c.FirstLevel != 50_000 {
			t.Fatalf("firstLevel %d, want the default", c.FirstLevel)
		}
	}
	want := "config.json: pets.firstLevel 300 is ignored: it must be 1000 to 100000000 tokens, so the default 50000 is used\n"
	if buf.String() != want {
		t.Errorf("log:\n%q\nwant:\n%q", buf.String(), want)
	}
	buf.Reset()
	os.WriteFile(cfg, []byte(`{"pets":{"firstLevel":20000}}`), 0o600)
	if c := get(); c.FirstLevel != 20_000 || buf.Len() != 0 {
		t.Errorf("a good setting: %d, log %q", c.FirstLevel, buf.String())
	}
}
