package diagnostics

import (
	"context"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/diagnosticsget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/logtail"
)

// fakeKey is made-up key material, built at run time so no file holds a
// key-shaped string.
func fakeKey(prefix string, n int) string {
	const pat = "Q7mZp2Xk9RtB4wNc6YhLd3Vf8GsJ1aUe5"
	var b strings.Builder
	b.WriteString(prefix)
	for i := 0; i < n; i++ {
		b.WriteByte(pat[(i*7+3)%len(pat)])
	}
	return b.String()
}

// secret is a made-up key in a line of the log: the material that must
// never come out, and the mark that must (none where the name redactor's
// quoting rule takes the mark away too).
type secret struct {
	name, line, material, mark string
}

func secrets() []secret {
	ant, oai, adk := fakeKey("sk-"+"ant-api03-", 40), fakeKey("sk-"+"proj-", 40), fakeKey("adk"+"_", 24)
	bearer, urlPass, jsonPass, yamlPass := fakeKey("", 20), fakeKey("", 12), fakeKey("", 14), fakeKey("", 16)
	body := fakeKey("", 64)
	return []secret{
		{"anthropic", "calling with " + ant + " now", ant, "[redacted:anthropic]"},
		{"openai", "key " + oai, oai, "[redacted:openai]"},
		{"agents deck token", "token " + adk + " paired", adk, "[redacted:agents-deck]"},
		{"bearer", "Authorization: Bearer " + bearer, bearer, "[redacted:bearer]"},
		{"url password", "git clone https://bot:" + urlPass + "@git.example.com/r.git", urlPass, "[redacted:password]"},
		{"json password", `body {"password":"` + jsonPass + `"}`, jsonPass, ""},
		{"password after its name", "config password: " + yamlPass + " set", yamlPass, "[redacted:secret]"},
		{"key block", "-----BEGIN RSA PRIVATE KEY-----\n" + body + "\n" + body[:40] + "\n-----END RSA PRIVATE KEY----- pasted", body[:40], "[redacted:private-key] pasted"},
	}
}

// Each kind of key, in the log and in the update error, never comes out;
// names in the same line are still left out.
func TestKeysLeftOut(t *testing.T) {
	for _, s := range secrets() {
		f := sample()
		f.facts.Update.Error = "check for AcmeGuest failed: " + s.line
		l := logOf("2026/11/10 10:42:07 agent payments-refactor: "+s.line, "2026/11/10 10:42:08 last line")
		d, err := NewService(f, l, now).Get(context.Background(), diagnosticsget.DiagnosticsGetQuery{})
		if err != nil {
			t.Fatal(err)
		}
		all := d.Report + strings.Join(d.Log, "\n")
		for _, leak := range []string{s.material, s.material[:12], "payments-refactor", "AcmeGuest"} {
			if strings.Contains(all, leak) {
				t.Errorf("%s: %q came out:\n%s", s.name, leak, d.Report)
			}
		}
		upd := d.Report[strings.Index(d.Report, "updates:"):]
		upd = upd[:strings.Index(upd, "\n")]
		if s.mark != "" && (!strings.Contains(d.Log[0], s.mark) || !strings.Contains(upd, s.mark)) {
			t.Errorf("%s: no %s:\n%q\n%q", s.name, s.mark, d.Log[0], upd)
		}
		if !strings.Contains(d.Log[0], "agent <name>: ") || d.Log[len(d.Log)-1] != "2026/11/10 10:42:08 last line" {
			t.Errorf("%s: %q", s.name, d.Log)
		}
	}
}

// A key block with no END line takes the rest of the log with it: nothing
// after its BEGIN comes out.
func TestKeyBlockWithoutEnd(t *testing.T) {
	body := fakeKey("", 64)
	l := logOf("before", "-----BEGIN OPENSSH PRIVATE KEY-----", body, body[:20])
	got, _ := NewService(sample(), l, now).Tail(context.Background(), logtail.LogTailQuery{})
	if len(got) != 2 || got[0] != "before" || got[1] != "[redacted:private-key]" {
		t.Errorf("%q", got)
	}
}

// At the 64 KiB window: a key on the cut first line goes with that line; a
// key block whose BEGIN is before the window is left out up to its END (its
// mark joins the cut first line, which goes); a key just after the cut is
// left out like any other.
func TestKeysAtTheWindow(t *testing.T) {
	ant := fakeKey("sk-"+"ant-api03-", 40)
	body := fakeKey("", 64)
	var b strings.Builder
	b.WriteString(strings.Repeat("old line\n", 1000))
	// a key line that the window cuts through: its start is outside.
	b.WriteString("key " + ant + " end\n")
	head := b.Len()
	b.WriteString("-----BEGIN RSA PRIVATE KEY-----\n")
	for range 1200 { // 1200 lines of 65 bytes: the BEGIN line falls outside the window
		b.WriteString(body + "\n")
	}
	b.WriteString("-----END RSA PRIVATE KEY-----\n")
	b.WriteString("after the block " + ant + "\n")
	b.WriteString("last line\n")
	log := b.String()
	if len(log)-head < logWindow {
		t.Fatalf("the block must start outside the window")
	}
	got, _ := NewService(sample(), &fakeLog{b: []byte(log)}, now).Tail(context.Background(), logtail.LogTailQuery{})
	want := []string{"after the block [redacted:anthropic]", "last line"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got %q", got)
	}

	// The window cuts through a key: its tail is on the first line, which
	// goes; the next line's key is left out.
	cut := "x " + ant + "\n"
	rest := "next " + ant + "\nlast line\n"
	pad := strings.Repeat("p", logWindow-len(rest)-len(cut)+10) // the window starts 10 bytes into the cut line
	log = pad + cut + rest
	got, _ = NewService(sample(), &fakeLog{b: []byte(log)}, now).Tail(context.Background(), logtail.LogTailQuery{})
	if strings.Join(got, "\n") != "next [redacted:anthropic]\nlast line" {
		t.Errorf("cut key: %q", got)
	}
	for _, l := range got {
		if strings.Contains(l, ant[20:]) {
			t.Errorf("key material: %q", l)
		}
	}
}

// A name that holds a key is still left out whole: the log has its key out
// before the names go, so the name is known as it reads then too.
func TestNameHoldingAKey(t *testing.T) {
	pass := fakeKey("", 10)
	title := "deploy billing password: " + pass + " for acmecorp"
	f := sample()
	f.names = append(f.names, title, fakeKey("adk"+"_", 24))
	// a name that is only a key: its mark stays a mark, not <name>
	l := logOf("agent "+title+" waiting", "token "+fakeKey("adk"+"_", 24))
	got, _ := NewService(f, l, now).Tail(context.Background(), logtail.LogTailQuery{})
	if len(got) != 2 || got[0] != "agent <name> waiting" || got[1] != "token [redacted:agents-deck]" {
		t.Errorf("%q", got)
	}
}
