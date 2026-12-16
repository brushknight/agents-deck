package model

import (
	"path/filepath"
	"strings"
	"testing"
)

// madeUpHome is a data folder with spaces, as the deck's own on a Mac.
func madeUpHome(t *testing.T) string {
	home := filepath.Join(t.TempDir(), "sam example", "agents deck")
	t.Setenv("AGENTSTERM_HOME", home)
	return home
}

func TestPromptFileNames(t *testing.T) {
	home := madeUpHome(t)
	in := func(bridge, name string) string {
		return filepath.Join(home, "telegram", bridge, "inbox", "2026-11-26", "145800-12", name)
	}
	p := strings.Join(strings.Fields("[Telegram] 3 messages from Robin Vale, 2 images, 1 file "+
		"1. 26 Nov 2026 14:58: see https://example.com/a/b/c.png and the logs "+
		"   image: "+in("default", "01-photo.jpg")+" "+
		"2. forwarded from Sam Example, 26 Nov 2026 14:50: "+
		"   image: "+in("design", "02-photo-2.png")+" "+
		"   file: "+in("default", "03-payments-1105.log")+" "+
		"   video too big for the Bot API (40 MB): long_clip.mov, open it in Telegram "+
		"The messages are long: all of them are in "+in("default", "messages.md")), " ")
	got := PromptFileNames(filepath.Join(home, "telegram"), p)
	for _, bad := range []string{home, "sam example", "inbox", "/telegram/"} {
		if strings.Contains(got, bad) {
			t.Fatalf("%q is still in what the deck shows:\n%s", bad, got)
		}
	}
	for _, want := range []string{"image: 01-photo.jpg", "image: 02-photo-2.png", "file: 03-payments-1105.log",
		"are in messages.md", "https://example.com/a/b/c.png", "long_clip.mov, open it in Telegram"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
	// Any other prompt is left alone, paths and all.
	other := "fix " + in("default", "y.go")
	if PromptFileNames(filepath.Join(home, "telegram"), other) != other {
		t.Fatal("a prompt not from the bridge changed")
	}
}

// The user's own words stay, even with an earlier ": /" on the same line.
func TestPromptFileNamesKeepsTheText(t *testing.T) {
	home := madeUpHome(t)
	file := filepath.Join(home, "telegram", "default", "inbox", "2026-11-26", "145800-12", "01-photo.jpg")
	p := "[Telegram] 1. 26 Nov 2026 14:58: check the config: /etc/made-up.conf and the screenshot image: " + file
	want := "[Telegram] 1. 26 Nov 2026 14:58: check the config: /etc/made-up.conf and the screenshot image: 01-photo.jpg"
	if got := PromptFileNames(filepath.Join(home, "telegram"), p); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

// Each chat has its folder in the inbox: a private chat by the user's id, a
// group by its negative id.
func TestPromptFileNamesPerChat(t *testing.T) {
	home := madeUpHome(t)
	for _, chat := range []string{"1001", "-1001234567890"} {
		file := filepath.Join(home, "telegram", "default", "inbox", chat, "2026-11-26", "145800-12", "01-photo.jpg")
		if got := PromptFileNames(filepath.Join(home, "telegram"), "[Telegram] see image: "+file); got != "[Telegram] see image: 01-photo.jpg" {
			t.Errorf("chat %s: %q", chat, got)
		}
	}
}
