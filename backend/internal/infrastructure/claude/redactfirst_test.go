package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/redact"
)

// testKey is a made-up key of a shape the redaction knows. keyStart is a
// piece of it that must never be shown, in any case.
var (
	testKey  = "sk-" + "ant-api03-" + "Zq9xW2mPLk7Rt4Vb" + "8Nc1Hd6Fg3Js5Ka0" + "Qw2Ee9Rr7Tt4Yy1U" + "u8Ii6Oo3Pp5Aa0Ss2Dd"
	keyStart = "sk-" + "ant-api03-zq9x" // any piece of it shown
)

// cutInKey is text that a cut at n runes cuts inside testKey.
func cutInKey(n int) string { return strings.Repeat("x ", (n-20)/2) + testKey + " done" }

// noKey fails when s, once redacted as the store keeps it, still shows part
// of the key.
func noKey(t *testing.T, where, s string) {
	t.Helper()
	if s = redact.String(s); strings.Contains(strings.ToLower(s), keyStart) {
		t.Errorf("%s shows part of the key: %q", where, s[max(0, len(s)-60):])
	}
}

func input(k, v string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{k: v})
	return b
}

// Agent text is redacted before it is cut or lower cased: a key cut at the
// limit, or lower cased, is too short or too plain for the redaction to
// know, and part of it would go to every screen.
func TestRedactedBeforeTheCut(t *testing.T) {
	noKey(t, "clip", clip(cutInKey(160), 160))
	noKey(t, "ClipText", ClipText(cutInKey(200), 200))
	for _, c := range []struct {
		tool, key string
		n         int
	}{{"Bash", "command", 160}, {"Grep", "pattern", 120}, {"WebFetch", "url", 160}, {"WebSearch", "query", 120}, {"Task", "description", 120}} {
		noKey(t, "ToolDetail "+c.tool, ToolDetail(c.tool, input(c.key, cutInKey(c.n)), ""))
	}
	e := &sessions.Entry{}
	noKey(t, "permission detail", PromptFor(e, "Bash", input("command", cutInKey(2000))).Detail)
	noKey(t, "API error", apiErrorText(json.RawMessage(`[{"type":"text","text":"API Error: `+cutInKey(120)+`"}]`)))

	// A question read off the screen: its title is lower cased.
	screen := "────────────────\n " + cutInKey(200) + "\n ❯ 1. Yes\n   2. No\n"
	p := ScreenPrompt(&sessions.Entry{}, "", screen, "cmux")
	noKey(t, "screen question", p.Title)
	// A random-looking token is known by its mixed case: lower cased first, it
	// would pass as a word.
	p = ScreenPrompt(&sessions.Entry{}, "", "────────────────\n Use "+"Zq9xW2mPLk7Rt4Vb"+"8Nc1Hd6Fg3Js5Ka0"+" for it?\n ❯ 1. Yes\n   2. No\n", "cmux")
	if strings.Contains(redact.String(p.Title), "zq9xw2mp") {
		t.Errorf("screen question lower cased before redaction: %q", p.Title)
	}
	_, detail := ScreenQuestion("────────────────\n " + cutInKey(2000) + "\n which one?\n ❯ 1. Yes\n   2. No\n")
	noKey(t, "screen question detail", detail)

	// The prompt a hook reports.
	e = &sessions.Entry{A: model.Agent{Status: model.Idle}}
	Apply(e, Event{Name: "UserPromptSubmit", Prompt: cutInKey(model.LastPromptMax)})
	noKey(t, "hook prompt", e.A.LastPrompt)

	// The prompt a watched session's transcript records.
	path := filepath.Join(t.TempDir(), "s.jsonl")
	line, _ := json.Marshal(map[string]string{"type": "last-prompt", "lastPrompt": cutInKey(model.LastPromptMax), "sessionId": "s"})
	if err := os.WriteFile(path, append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	e = &sessions.Entry{Transcript: path, LiveTTY: "/dev/ttys009"}
	tailOf(e)
	if e.A.LastPrompt == "" {
		t.Fatal("watched session: no prompt read")
	}
	noKey(t, "watched session prompt", e.A.LastPrompt)

	// The reply that ended a turn: a Markdown answer, cut at its limit.
	e = &sessions.Entry{}
	e.Answer = "**Done.** " + cutInKey(model.LastAnswerMax-len("Done. "))
	if !CommitAnswer(e) {
		t.Fatal("no answer committed")
	}
	noKey(t, "last answer", e.A.LastAnswer)
}

// clip cuts to exactly n runes, "…" last.
func TestClipLength(t *testing.T) {
	got := clip(strings.Repeat("日本 word ", 100), 120)
	if c := len([]rune(got)); c != 120 || !strings.HasSuffix(got, "…") {
		t.Errorf("clip is %d runes: %q", c, got)
	}
	if got := ClipText("  short  ", 120); got != "short" {
		t.Errorf("ClipText = %q", got)
	}
}

// A watched session's prompt sent from Telegram names its files, as the store
// keeps it: read again, it is no change.
func TestWatchedTelegramPromptNamesFiles(t *testing.T) {
	home := filepath.Join(t.TempDir(), "sam example")
	t.Setenv("AGENTSTERM_HOME", home)
	file := filepath.Join(home, "telegram", "default", "inbox", "2026-11-26", "145800-12", "01-photo.jpg")
	prompt := model.TelegramPrefix + "look at this\n image: " + file
	path := filepath.Join(t.TempDir(), "s.jsonl")
	line, _ := json.Marshal(map[string]string{"type": "last-prompt", "lastPrompt": prompt, "sessionId": "s"})
	line = append(line, '\n')
	if err := os.WriteFile(path, line, 0o600); err != nil {
		t.Fatal(err)
	}
	e := &sessions.Entry{Transcript: path, LiveTTY: "/dev/ttys009"}
	tailOf(e)
	if want := model.TelegramPrefix + "look at this image: 01-photo.jpg"; e.A.LastPrompt != want {
		t.Fatalf("prompt %q, want %q", e.A.LastPrompt, want)
	}
	// As the store keeps it.
	e.A.LastPrompt = redact.String(model.PromptFileNames(filepath.Join(home, "telegram"), e.A.LastPrompt))
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.Write(line)
	f.Close()
	if tailOf(e) {
		t.Errorf("the same prompt read again is a change: %q", e.A.LastPrompt)
	}
}
