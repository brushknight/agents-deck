package redact

import (
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

// cutRef is the plain cut Clip must match: s cut to n runes, "…" last.
func cutRef(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// shapes are made-up secrets of every kind String knows, each with the part
// that must never show (the value, for the kinds that keep a name).
func shapes() []struct{ name, text, secret string } {
	jwt := fake("ey"+"J", 20) + "." + fake("ey"+"J", 30) + "." + fake("", 24)
	pw := fake("", 14)
	bearer := fake("", 24)
	named := fake("", 22)
	pem := "-----BEGIN " + "PRIVATE KEY-----\n" + fake("", 60) + "\n" + fake("", 60) + "\n-----END " + "PRIVATE KEY-----"
	return []struct{ name, text, secret string }{
		{"anthropic", fake("sk-"+"ant-api03-", 60), fake("sk-"+"ant-api03-", 60)},
		{"openai", fake("sk-"+"proj-", 40), fake("sk-"+"proj-", 40)},
		{"github", fake("gh"+"p_", 36), fake("gh"+"p_", 36)},
		{"github fine-grained", fake("github"+"_pat_", 60), fake("github"+"_pat_", 60)},
		{"slack", fake("xo"+"xb-", 30), fake("xo"+"xb-", 30)},
		{"aws", "AK" + "IA" + strings.ToUpper(fake("", 16)), "AK" + "IA" + strings.ToUpper(fake("", 16))},
		{"google", fake("AI"+"za", 35), fake("AI"+"za", 35)},
		{"stripe", fake("sk"+"_live_", 24), fake("sk"+"_live_", 24)},
		{"paddle", fake("pdl"+"_live_", 30), fake("pdl"+"_live_", 30)},
		{"agents deck", fake("ad"+"k_", 32), fake("ad"+"k_", 32)},
		{"jwt", jwt, jwt},
		{"bearer", "Bearer " + bearer, bearer},
		{"url password", "https://bot:" + pw + "@git.example.com/r.git", pw},
		{"name equals", "API_KEY=" + named, named},
		{"random token", fake("", 40), fake("", 40)},
		{"private key", pem, pem[len("-----BEGIN PRIVATE KEY-----\n"):]},
	}
}

var marks = regexp.MustCompile(`\[redacted:[a-z-]*\]?`)

// fill is n runes of filler, ending in a space so a key after it starts a
// word.
func fill(unit string, n int) string {
	if n <= 0 {
		return ""
	}
	u := []rune(unit)
	r := make([]rune, n)
	for i := range r {
		r[i] = u[i%len(u)]
	}
	r[n-1] = ' '
	return string(r)
}

// leaks reports a piece of the secret, 6 characters or more, shown in out
// outside a mark (a cut one too: "[redacted:gith…").
func leaks(out, secret string) string {
	out = marks.ReplaceAllString(out, " ")
	for i := 0; i+6 <= len(secret); i++ {
		if p := secret[i : i+6]; strings.Contains(out, p) {
			return p
		}
	}
	return ""
}

// Clip gives the text cutting String(s) gives, for every key shape at every
// place across the cut, at several widths, with multi-byte text around it,
// and shows no piece of any key. Its window is checked the same way: a key
// across the window's first end, and text redacted so much that the window
// has to grow.
func TestClipRedactsBeforeTheCut(t *testing.T) {
	fillers := []string{"é ", "日本 語 ", "🔑 x ", "a\nb ", "word "}
	check := func(t *testing.T, name, s, secret string, n int) {
		t.Helper()
		got := Clip(s, n)
		if want := cutRef(String(s), n); got != want {
			t.Fatalf("%s, %d: Clip gives\n%q\nnot\n%q", name, n, got, want)
		}
		if p := leaks(got, secret); p != "" {
			t.Fatalf("%s, %d: %q shows in %q", name, n, p, got)
		}
		if !utf8.ValidString(got) || String(got) != got {
			t.Fatalf("%s, %d: not clean: %q", name, n, got)
		}
	}
	for _, sh := range shapes() {
		k := utf8.RuneCountInString(sh.text)
		for _, n := range []int{20, 120, 1000} {
			at := func(o int) string {
				unit := fillers[o%len(fillers)]
				return fill(unit, o) + sh.text + " after " + fill(unit, n+margin+50)
			}
			for o := max(1, n-k-2); o <= n+2; o++ { // across the cut
				check(t, sh.name, at(o), sh.secret, n)
			}
			for o := n + margin - k - 2; o <= n+margin+2; o++ { // across the window's end
				check(t, sh.name+" (window)", at(o), sh.secret, n)
			}
		}
	}

	// A long key before the cut redacts to a short mark, which pulls the
	// text across the window's end into what the cut keeps. Swept over the
	// key's length, so the pull is anywhere from short of the margin to past it.
	sh := shapes()[0]
	for _, n := range []int{20, 120} {
		w := n + margin
		for l := margin - 40; l <= margin+10; l++ {
			pre := fake("sk-"+"ant-api03-", l) + " "
			for o := max(len(pre)+1, w-40); o <= w+2; o++ {
				check(t, "pulled in", pre+fill("é ", o-len(pre))+sh.text+" after "+fill("word ", 2000), sh.secret, n)
			}
		}
	}

	// Keys up to the cut and past it, redacted to short marks: the first
	// window's redacted text is shorter than the cut, so it grows.
	var keys []string
	for i := 0; i < 60; i++ {
		keys = append(keys, fake("sk-"+"ant-api03-", 90))
	}
	s := strings.Join(keys, " ")
	check(t, "many keys", s+" and then "+fill("word ", 3000), fake("sk-"+"ant-api03-", 90), 1000)
}

// Clip cuts to exactly n runes, "…" last, and leaves shorter text as it is.
func TestClipLength(t *testing.T) {
	long := strings.Repeat("日本 word ", 500)
	for _, n := range []int{1, 2, 20, 80, 1000} {
		got := Clip(long, n)
		if c := utf8.RuneCountInString(got); c != n || !strings.HasSuffix(got, "…") {
			t.Errorf("Clip(long, %d) is %d runes: %q", n, c, got[max(0, len(got)-20):])
		}
		if got != cutRef(long, n) {
			t.Errorf("Clip(long, %d) is not the cut text", n)
		}
	}
	for _, s := range []string{"", "short", strings.Repeat("x", 80)} {
		if got := Clip(s, 80); got != s {
			t.Errorf("Clip(%q, 80) = %q", s, got)
		}
	}
}

// Only the head the cut keeps is redacted: a megabyte pasted in is not
// scanned whole.
func TestClipWindow(t *testing.T) {
	s := strings.Repeat("word ", 200000)
	head, more := window(s, 1000+margin)
	if !more || len(head) > 1000+margin+5 {
		t.Errorf("window is %d bytes of %d", len(head), len(s))
	}
	if head, more := window("short text", 100); more || head != "short text" {
		t.Errorf("short text: %q %v", head, more)
	}
}
